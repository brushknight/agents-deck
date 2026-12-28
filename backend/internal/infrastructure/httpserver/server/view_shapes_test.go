package server

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

var marshaler = reflect.TypeOf((*json.Marshaler)(nil)).Elem()

// shapeOf writes the shape of t as viewpass writes shapes: every JSON
// field of a struct, name{...} for an object, name[...] for a list of
// objects, a bare name for a plain value, name* for a list or a map of
// plain values. odd collects what a shape can't describe (a field of any
// type, a map or list of something that isn't plain, a type that writes
// its own JSON and isn't a time).
func shapeOf(t reflect.Type, path string, odd *[]string) string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	var names []string
	fields := map[string]string{}
	var walk func(t reflect.Type)
	walk = func(t reflect.Type) {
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
				walk(ft)
				continue
			}
			if tag == "" {
				tag = f.Name
			}
			names = append(names, tag)
			fields[tag] = fieldShape(ft, path+"."+tag, odd)
		}
	}
	walk(t)
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, n := range names {
		parts = append(parts, n+fields[n])
	}
	return strings.Join(parts, " ")
}

func fieldShape(ft reflect.Type, path string, odd *[]string) string {
	if ft.Implements(marshaler) || reflect.PointerTo(ft).Implements(marshaler) {
		if ft != reflect.TypeOf(time.Time{}) {
			*odd = append(*odd, path+" writes its own JSON ("+ft.String()+")")
		}
		return "" // a time writes itself as one text
	}
	switch ft.Kind() {
	case reflect.Struct:
		return "{" + shapeOf(ft, path, odd) + "}"
	case reflect.Slice, reflect.Array:
		et := ft.Elem()
		for et.Kind() == reflect.Pointer {
			et = et.Elem()
		}
		switch et.Kind() {
		case reflect.Struct:
			if et.Implements(marshaler) || reflect.PointerTo(et).Implements(marshaler) {
				return ""
			}
			return "[" + shapeOf(et, path, odd) + "]"
		case reflect.Interface, reflect.Map:
			*odd = append(*odd, path+" ("+ft.String()+")")
		case reflect.Uint8:
			return "" // bytes are written as one text
		}
		return "*"
	case reflect.Map:
		et := ft.Elem()
		for et.Kind() == reflect.Pointer {
			et = et.Elem()
		}
		switch et.Kind() {
		case reflect.Struct, reflect.Interface, reflect.Map, reflect.Slice:
			*odd = append(*odd, path+" ("+ft.String()+")")
		}
		return "*"
	case reflect.Interface:
		*odd = append(*odd, path+" ("+ft.String()+")")
	}
	return ""
}

// The four reads of the web API were let through whole ("*"). Now each
// has its fields listed like the others, and this test keeps the list in
// step with the types: a field added to model.State, agentmap.Map,
// machines.State or the accounts list fails here until someone decides
// whether a view may have it. That is the same rule as for the management
// pages: a new field stays on the machine until it is added.
func TestTheWebReadsListEveryField(t *testing.T) {
	type machinesAnswer struct {
		Machines []machines.State `json:"machines"`
	}
	type accountsAnswer struct {
		Accounts []httpapi.AccountInfo `json:"accounts"`
	}
	for what, v := range map[string]any{
		"state":    model.State{},
		"map":      agentmap.Map{},
		"machines": machinesAnswer{},
		"accounts": accountsAnswer{},
	} {
		var odd []string
		want := shapeOf(reflect.TypeOf(v), what, &odd)
		if len(odd) != 0 {
			t.Errorf("%s has fields a shape can't list, so they would pass whole: %s", what, strings.Join(odd, ", "))
		}
		if got := viewpass.Shape(what); got != want {
			t.Errorf("the shape of %q in domain/viewpass/reads.go doesn't list the fields of its type.\nlisted: %s\n  type: %s", what, got, want)
		}
	}
}
