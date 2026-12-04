// © 2025 Sharon Aicler (saichler@gmail.com)
//
// Layer 8 Ecosystem is licensed under the Apache License, Version 2.0.
// You may obtain a copy of the License at:
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.


package tests

import (
	"strings"
	"testing"

	"github.com/saichler/l8common/go/common"
	"github.com/saichler/l8reflect/go/reflect/introspecting"
	"github.com/saichler/l8types/go/ifs"
	"github.com/saichler/l8types/go/testtypes"
	"github.com/saichler/l8types/go/types/l8reflect"
	"github.com/saichler/l8utils/go/utils/logger"
	"github.com/saichler/l8utils/go/utils/registry"
	"github.com/saichler/l8utils/go/utils/resources"
)

func newResources() ifs.IResources {
	res := resources.NewResources(logger.NewLoggerDirectImpl(&logger.FmtLogMethod{}))
	res.Set(registry.NewRegistry())
	res.Set(introspecting.NewIntrospect(res.Registry()))
	return res
}

func primaryKey(t *testing.T, res ifs.IResources, typeName string) string {
	t.Helper()
	node, ok := res.Introspector().NodeByTypeName(typeName)
	if !ok {
		t.Fatalf("no node for %s", typeName)
	}
	fields, err := res.Introspector().Decorators().Fields(node, l8reflect.L8DecoratorType_Primary)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(fields, ",")
}

func TestNewOrmSLAWithoutKey(t *testing.T) {
	sla := common.NewOrmSLA("Decorated", 1, "", nil, &testtypes.TestDecorated{}, &testtypes.TestDecoratedList{})
	if len(sla.PrimaryKeys()) != 0 {
		t.Fatalf("expected no SLA key, got %v", sla.PrimaryKeys())
	}
	sla = common.NewOrmSLA("Decorated", 1, "DecoratedId", nil, &testtypes.TestDecorated{}, &testtypes.TestDecoratedList{})
	if strings.Join(sla.PrimaryKeys(), ",") != "DecoratedId" {
		t.Fatalf("expected the SLA key DecoratedId, got %v", sla.PrimaryKeys())
	}
}

func TestRegisterTypeKeepsModelKey(t *testing.T) {
	res := newResources()
	common.RegisterType(res, &testtypes.TestDecorated{}, &testtypes.TestDecoratedList{}, "")
	if key := primaryKey(t, res, "TestDecorated"); key != "DecoratedId,Region" {
		t.Fatalf("expected the model's key DecoratedId,Region, got %s", key)
	}
	// A model without a key takes the given one, as before.
	common.RegisterType(res, &testtypes.TestProto{}, &testtypes.TestProtoList{}, "MyString")
	if key := primaryKey(t, res, "TestProto"); key != "MyString" {
		t.Fatalf("expected MyString, got %s", key)
	}
}

func TestRegisterTypeOtherKeyPanics(t *testing.T) {
	res := newResources()
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("expected RegisterType with another key to panic")
		}
		if !strings.Contains(r.(string), "in the model, but [Name] in the code") {
			t.Fatalf("unexpected panic: %v", r)
		}
	}()
	common.RegisterType(res, &testtypes.TestDecorated{}, &testtypes.TestDecoratedList{}, "Name")
}
