/*
© 2025 Sharon Aicler (saichler@gmail.com)

Layer 8 Ecosystem is licensed under the Apache License, Version 2.0.
You may obtain a copy of the License at:

	http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/
package common

import (
	"fmt"
	_ "github.com/lib/pq"
	"github.com/saichler/l8orm/go/orm/persist"
	"github.com/saichler/l8orm/go/orm/plugins/postgres"
	"github.com/saichler/l8srlz/go/serialize/object"
	"github.com/saichler/l8types/go/ifs"
	"github.com/saichler/l8types/go/types/l8api"
	"github.com/saichler/l8types/go/types/l8reflect"
	"github.com/saichler/l8types/go/types/l8web"
	"github.com/saichler/l8utils/go/utils/web"
	"google.golang.org/protobuf/proto"
	"reflect"
)

// NewOrmSLA builds the SLA for an ORM-backed service with the house defaults:
// transactional, replicated 3 ways, service group "L8SG", not a voter.
//
// The SLA *is* the configuration. Anything the service needs beyond the
// defaults is set on it directly by the caller — SetVoter, SetUniqueKeys,
// SetNonUniqueKeys, SetReplication, ... — so a setter added to the SLA later
// is immediately usable everywhere, instead of silently unavailable until
// this package grows a matching field.
func NewOrmSLA(serviceName string, serviceArea byte, primaryKey string, callback ifs.IServiceCallback,
	serviceItem proto.Message, serviceItemList proto.Message) *ifs.ServiceLevelAgreement {

	sla := ifs.NewServiceLevelAgreement(&persist.OrmService{}, serviceName, serviceArea, true, callback)
	sla.SetServiceItem(serviceItem)
	sla.SetServiceItemList(serviceItemList)
	// "" leaves the key to the model (its .proto declares it).
	if primaryKey != "" {
		sla.SetPrimaryKeys(primaryKey)
	}
	sla.SetTransactional(true)
	sla.SetReplication(true)
	sla.SetReplicationCount(3)
	sla.SetServiceGroup("L8SG")
	return sla
}

// ActivateService does what the SLA cannot describe on its own: it opens the
// service's database, attaches the Postgres plugin, registers the standard
// REST surface and activates the service, with the ORM's in-memory cache on.
func ActivateService(sla *ifs.ServiceLevelAgreement, creds, dbname string, vnic ifs.IVNic) {
	activateService(sla, creds, dbname, dbname, vnic, true)
}

// ActivateServiceNoCache is ActivateService with the ORM's in-memory cache
// off: every read and write goes to the database, and the ORM does not send
// its change notifications (it sends them only with the cache on). For
// services that are pure persistence, whose data is cached by their owner.
func ActivateServiceNoCache(sla *ifs.ServiceLevelAgreement, creds, dbname string, vnic ifs.IVNic) {
	activateService(sla, creds, dbname, dbname, vnic, false)
}

// ActivateServiceNoCacheDb is ActivateServiceNoCache with the login and the
// database named separately: the credentials are found by login, and the
// service opens the database dbname. For services with one database per
// replica that all use the same login.
func ActivateServiceNoCacheDb(sla *ifs.ServiceLevelAgreement, creds, login, dbname string, vnic ifs.IVNic) {
	activateService(sla, creds, login, dbname, vnic, false)
}

// activateService finds the credentials by login and opens the database dbname.
func activateService(sla *ifs.ServiceLevelAgreement, creds, login, dbname string, vnic ifs.IVNic, enableCache bool) {
	// Register the primary key with the INTROSPECTOR as well as the SLA.
	//
	// Everything that resolves a type's identity through the introspector
	// needs a Primary decorator, e.g. NewValidation derives its auto-id setter
	// from it, so POST generates an id. The key is declared in the model's
	// .proto, or given by the SLA; when both give it they must agree. A
	// service with no primary key from either does not start.
	registerPrimaryKey(sla, vnic)

	_, user, pass, port, err := vnic.Resources().Security().Credential(creds, login, vnic.Resources())
	if err != nil {
		panic("Did not find credentials " + creds + " or login " + login + ":" + err.Error())
	}
	db := OpenDBConection(dbname, user, pass, port)
	sla.SetArgs(postgres.NewPostgres(db, vnic.Resources()), enableCache)

	// The SLA holds these as interface{}; the REST surface needs the protos.
	serviceItem, ok := sla.ServiceItem().(proto.Message)
	if !ok {
		panic(fmt.Sprintf("service %s (area %d): service item is not a proto.Message", sla.ServiceName(), sla.ServiceArea()))
	}
	serviceItemList, ok := sla.ServiceItemList().(proto.Message)
	if !ok {
		panic(fmt.Sprintf("service %s (area %d): service item list is not a proto.Message", sla.ServiceName(), sla.ServiceArea()))
	}

	ws := web.New(sla.ServiceName(), sla.ServiceArea(), 0)
	ws.AddEndpoint(serviceItem, ifs.POST, &l8web.L8Empty{})
	ws.AddEndpoint(serviceItemList, ifs.POST, &l8web.L8Empty{})
	ws.AddEndpoint(serviceItem, ifs.PUT, &l8web.L8Empty{})
	ws.AddEndpoint(serviceItem, ifs.PATCH, &l8web.L8Empty{})
	ws.AddEndpoint(&l8api.L8Query{}, ifs.DELETE, &l8web.L8Empty{})
	ws.AddEndpoint(&l8api.L8Query{}, ifs.GET, serviceItemList)
	sla.SetWebService(ws)

	vnic.Resources().Services().Activate(sla, vnic)
}

// registerPrimaryKey gives the service item the SLA's primary key, and panics
// when the model and the SLA disagree, or neither has a primary key.
func registerPrimaryKey(sla *ifs.ServiceLevelAgreement, vnic ifs.IVNic) {
	decorators := vnic.Resources().Introspector().Decorators()
	if err := decorators.AddPrimaryKeyDecorator(sla.ServiceItem(), sla.PrimaryKeys()...); err != nil {
		panic(fmt.Sprintf("service %s (area %d): could not register primary key %v: %s",
			sla.ServiceName(), sla.ServiceArea(), sla.PrimaryKeys(), err.Error()))
	}
	node, _, err := decorators.NodeFor(sla.ServiceItem())
	if err != nil {
		panic(fmt.Sprintf("service %s (area %d): %s", sla.ServiceName(), sla.ServiceArea(), err.Error()))
	}
	fields, err := decorators.Fields(node, l8reflect.L8DecoratorType_Primary)
	if err != nil || len(fields) == 0 || fields[0] == "" {
		panic(fmt.Sprintf("service %s (area %d): PrimaryKey is required, in the model or the SLA",
			sla.ServiceName(), sla.ServiceArea()))
	}
}

// ServiceHandler returns the service handler for the given service.
func ServiceHandler(serviceName string, serviceArea byte, vnic ifs.IVNic) (ifs.IServiceHandler, bool) {
	return vnic.Resources().Services().ServiceHandler(serviceName, serviceArea)
}

// GetEntity retrieves a single entity by its filter, trying local first then remote.
// Returns the entity as interface{} — caller must type-assert.
func GetEntity(serviceName string, serviceArea byte, filter interface{}, vnic ifs.IVNic) (interface{}, error) {
	handler, ok := ServiceHandler(serviceName, serviceArea, vnic)
	if ok {
		resp := handler.Get(object.New(nil, filter), vnic)
		if resp.Error() != nil {
			return nil, resp.Error()
		}
		return resp.Element(), nil
	}
	resp := vnic.Request("", serviceName, serviceArea, ifs.GET, filter, 30)
	if resp.Error() != nil {
		return nil, resp.Error()
	}
	return resp.Element(), nil
}

// isFilterEmpty returns true if the filter struct has all zero-value fields.
func isFilterEmpty(filter interface{}) bool {
	v := reflect.ValueOf(filter)
	if v.Kind() == reflect.Ptr {
		v = v.Elem()
	}
	return v.IsZero()
}

// filterTypeName returns the protobuf type name of the filter struct.
func filterTypeName(filter interface{}) string {
	v := reflect.ValueOf(filter)
	if v.Kind() == reflect.Ptr {
		v = v.Elem()
	}
	return v.Type().Name()
}

// GetEntities retrieves all entities matching a filter.
// When the filter is empty (all zero values), it uses an L8Query to fetch all entities.
// Returns []interface{} — caller must type-assert each element.
func GetEntities(serviceName string, serviceArea byte, filter interface{}, vnic ifs.IVNic) ([]interface{}, error) {
	if isFilterEmpty(filter) {
		return getAllEntities(serviceName, serviceArea, filter, vnic)
	}
	handler, ok := ServiceHandler(serviceName, serviceArea, vnic)
	if ok {
		resp := handler.Get(object.New(nil, filter), vnic)
		if resp.Error() != nil {
			return nil, resp.Error()
		}
		return filterNilElements(resp.Elements()), nil
	}
	resp := vnic.Request("", serviceName, serviceArea, ifs.GET, filter, 30)
	if resp.Error() != nil {
		return nil, resp.Error()
	}
	return filterNilElements(resp.Elements()), nil
}

// getAllEntities fetches all entities using an L8Query when the filter is empty.
func getAllEntities(serviceName string, serviceArea byte, filter interface{}, vnic ifs.IVNic) ([]interface{}, error) {
	typeName := filterTypeName(filter)
	query := fmt.Sprintf("select * from %s", typeName)
	handler, ok := ServiceHandler(serviceName, serviceArea, vnic)
	if ok {
		elems, err := object.NewQuery(query, vnic.Resources())
		if err != nil {
			return nil, err
		}
		resp := handler.Get(elems, vnic)
		if resp.Error() != nil {
			return nil, resp.Error()
		}
		return filterNilElements(resp.Elements()), nil
	}
	resp := vnic.Request("", serviceName, serviceArea, ifs.GET, query, 30)
	if resp.Error() != nil {
		return nil, resp.Error()
	}
	return filterNilElements(resp.Elements()), nil
}

// filterNilElements removes nil entries from a slice returned by resp.Elements().
func filterNilElements(elems []interface{}) []interface{} {
	if elems == nil {
		return nil
	}
	result := make([]interface{}, 0, len(elems))
	for _, e := range elems {
		if e != nil {
			result = append(result, e)
		}
	}
	return result
}

// PutEntity updates an entity via its service handler.
func PutEntity(serviceName string, serviceArea byte, entity interface{}, vnic ifs.IVNic) error {
	handler, ok := ServiceHandler(serviceName, serviceArea, vnic)
	if ok {
		resp := handler.Put(object.New(nil, entity), vnic)
		if resp.Error() != nil {
			return resp.Error()
		}
		return nil
	}
	resp := vnic.Request("", serviceName, serviceArea, ifs.PUT, entity, 30)
	if resp.Error() != nil {
		return resp.Error()
	}
	return nil
}

// PostEntity creates a new entity via its service handler.
// Returns the created entity as interface{}.
func PostEntity(serviceName string, serviceArea byte, entity interface{}, vnic ifs.IVNic) (interface{}, error) {
	handler, ok := ServiceHandler(serviceName, serviceArea, vnic)
	if ok {
		resp := handler.Post(object.New(nil, entity), vnic)
		if resp.Error() != nil {
			return nil, resp.Error()
		}
		if resp.Element() != nil {
			return resp.Element(), nil
		}
		return entity, nil
	}
	resp := vnic.Request("", serviceName, serviceArea, ifs.POST, entity, 30)
	if resp.Error() != nil {
		return nil, resp.Error()
	}
	if resp.Element() != nil {
		return resp.Element(), nil
	}
	return entity, nil
}

// GetEntitiesByQuery retrieves multiple entities using an L8Query string.
// Use this when you need a WHERE clause (e.g., "select * from Alarm where State=1").
// For simple all-or-filter retrieval, use GetEntities instead.
// Returns []interface{} without nil entries (an empty result is an empty
// slice) — caller must type-assert each element.
func GetEntitiesByQuery(serviceName string, serviceArea byte, query string, vnic ifs.IVNic) ([]interface{}, error) {
	handler, ok := ServiceHandler(serviceName, serviceArea, vnic)
	if ok {
		elems, err := object.NewQuery(query, vnic.Resources())
		if err != nil {
			return nil, err
		}
		resp := handler.Get(elems, vnic)
		if resp.Error() != nil {
			return nil, resp.Error()
		}
		return filterNilElements(resp.Elements()), nil
	}
	q := &l8api.L8Query{Text: query}
	resp := vnic.Request("", serviceName, serviceArea, ifs.GET, q, 30)
	if resp.Error() != nil {
		return nil, resp.Error()
	}
	return filterNilElements(resp.Elements()), nil
}

// EntityExists checks if any entity matching the filter already exists.
func EntityExists(serviceName string, serviceArea byte, filter interface{}, vnic ifs.IVNic) (bool, error) {
	existing, err := GetEntities(serviceName, serviceArea, filter, vnic)
	if err != nil {
		return false, err
	}
	return len(existing) > 0, nil
}
