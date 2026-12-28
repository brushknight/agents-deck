package admin

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	devicesvc "github.com/brushknight/agents-deck/backend/internal/application/services/device"
	diagsvc "github.com/brushknight/agents-deck/backend/internal/application/services/diagnostics"
	projectsvc "github.com/brushknight/agents-deck/backend/internal/application/services/project"
	settingssvc "github.com/brushknight/agents-deck/backend/internal/application/services/settings"
	updatesvc "github.com/brushknight/agents-deck/backend/internal/application/services/update"
	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/boarddesk"
)

var jsonMarshaler = reflect.TypeOf((*json.Marshaler)(nil)).Elem()

// kindsOf lists the JSON fields of t by path, each with what its Go type
// writes: "plain" (a text, a number, a yes/no, a time), "object", "list"
// (of objects) or "open" (a list or a map of anything else).
func kindsOf(t reflect.Type, path string, out map[string]string) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return
	}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := strings.Split(f.Tag.Get("json"), ",")[0]
		if tag == "-" || !f.IsExported() {
			continue
		}
		ft := f.Type
		for ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		if f.Anonymous && tag == "" && ft.Kind() == reflect.Struct {
			kindsOf(ft, path, out)
			continue
		}
		if tag == "" {
			tag = f.Name
		}
		p := tag
		if path != "" {
			p = path + "." + tag
		}
		own := ft.Implements(jsonMarshaler) || reflect.PointerTo(ft).Implements(jsonMarshaler)
		switch {
		case own && ft == reflect.TypeOf(time.Time{}):
			out[p] = "plain"
		case own:
			out[p] = "open"
		case ft.Kind() == reflect.Struct:
			out[p] = "object"
			kindsOf(ft, p, out)
		case ft.Kind() == reflect.Slice || ft.Kind() == reflect.Array:
			et := ft.Elem()
			for et.Kind() == reflect.Pointer {
				et = et.Elem()
			}
			switch {
			case et.Kind() == reflect.Uint8:
				out[p] = "plain"
			case et.Kind() == reflect.Struct && !et.Implements(jsonMarshaler):
				out[p] = "list"
				kindsOf(et, p, out)
			default:
				out[p] = "open"
			}
		case ft.Kind() == reflect.Map, ft.Kind() == reflect.Interface:
			out[p] = "open"
		default:
			out[p] = "plain"
		}
	}
}

// From the recheck of the security review (R-5). In a view's shape a bare
// name takes a plain value and drops an object or a list, on the machine
// viewed and on the viewing one. So each field a shape names must be
// written the way its Go type writes it, or a real field would be dropped:
// plain as a bare name, a list of texts as name*, an object as name{...},
// a list of objects as name[...]. This test holds the shapes of the
// management pages against the types those pages answer with.
func TestViewShapesMatchTheTypesOfThePages(t *testing.T) {
	type devicesPage struct {
		Devices []boarddesk.DeviceRow `json:"devices"`
	}
	type portsPage struct {
		Ports []boarddesk.PortRow `json:"ports"`
	}
	type agentsPageOf struct {
		Tools    []Tool       `json:"tools"`
		Accounts []AccountRow `json:"accounts"`
		Colors   []string     `json:"colors"`
	}
	for what, v := range map[string]any{
		"system":   diagsvc.System{},
		"settings": settingssvc.Settings{},
		"update":   updatesvc.View{},
		"projects": projectsvc.Listed{},
		"mcp":      devicesvc.MCPInfo{},
		"devices":  devicesPage{},
		"ports":    portsPage{},
		"agents":   agentsPageOf{},
	} {
		types := map[string]string{}
		kindsOf(reflect.TypeOf(v), "", types)
		shape := viewpass.Kinds(what)
		if len(shape) == 0 {
			t.Errorf("%s has no shape", what)
		}
		var bad []string
		for path, kind := range shape {
			is, known := types[path]
			if !known {
				continue // written by hand in the page's answer (a map), or of a later version
			}
			if is != kind {
				bad = append(bad, path+" is "+is+" in its type and "+kind+" in the shape")
			}
		}
		sort.Strings(bad)
		for _, b := range bad {
			t.Errorf("%s: %s (domain/viewpass/reads.go)", what, b)
		}
	}
}
