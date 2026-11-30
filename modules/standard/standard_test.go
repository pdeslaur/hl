package standard

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"
	"cuelang.org/go/cue/load"

	"github.com/pdeslaur/hl/modules"
)

// definitions loads every CUE definition under modules that names a
// module, keyed by that module id.
func definitions(t *testing.T) map[string]cue.Value {
	t.Helper()
	var dirs []string
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		if cueFiles, _ := filepath.Glob(filepath.Join(path, "*.cue")); len(cueFiles) > 0 {
			dirs = append(dirs, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := cuecontext.New()
	defs := map[string]cue.Value{}
	for _, dir := range dirs {
		insts := load.Instances([]string{"."}, &load.Config{Dir: dir})
		if err := insts[0].Err; err != nil {
			t.Fatalf("%s: %v", dir, err)
		}
		v := ctx.BuildInstance(insts[0])
		if err := v.Err(); err != nil {
			t.Fatalf("%s: %v", dir, err)
		}
		it, err := v.Fields(cue.Definitions(true))
		if err != nil {
			t.Fatal(err)
		}
		for it.Next() {
			id, err := it.Value().LookupPath(cue.ParsePath("module")).String()
			if err != nil {
				continue // not a module definition
			}
			if _, dup := defs[id]; dup {
				t.Errorf("module %q is defined twice in CUE", id)
			}
			defs[id] = it.Value()
		}
	}
	return defs
}

func TestEveryModuleHasADefinition(t *testing.T) {
	defs := definitions(t)
	for _, id := range modules.Modules() {
		if _, ok := defs[id]; !ok {
			t.Errorf("module %q has no CUE definition with module: %q", id, id)
		}
	}
	for id := range defs {
		if _, ok := modules.NewModule(id); !ok {
			t.Errorf("CUE defines module %q, which is not in the registry", id)
		}
	}
}

// TestOptionsMatch checks each module's Go struct against its CUE definition
// in both directions. Decoding catches a CUE option Go doesn't know only once
// an instance sets it, and never catches a Go field CUE lacks: that field
// would silently stay empty.
func TestOptionsMatch(t *testing.T) {
	defs := definitions(t)
	for _, id := range modules.Modules() {
		def, ok := defs[id]
		if !ok {
			continue
		}
		t.Run(id, func(t *testing.T) {
			m, _ := modules.NewModule(id)
			typ := reflect.TypeOf(m).Elem()
			// The root is always a struct: compared field by field even when it
			// decodes itself, as a service does to find its facets.
			for _, problem := range compareStruct("", def, typ, map[string]bool{"module": true}) {
				t.Error(problem)
			}
		})
	}
}

// TestFacetOptionsMatch checks each facet's Go struct against its field of
// hl.#Service, as TestOptionsMatch does modules', and each of a concept's
// implementations against its key there.
func TestFacetOptionsMatch(t *testing.T) {
	insts := load.Instances([]string{"."}, &load.Config{Dir: "../.."})
	if err := insts[0].Err; err != nil {
		t.Fatal(err)
	}
	v := cuecontext.New().BuildInstance(insts[0])
	if err := v.Err(); err != nil {
		t.Fatal(err)
	}
	it, err := v.LookupPath(cue.ParsePath("#Service")).Fields(cue.Optional(true))
	if err != nil {
		t.Fatal(err)
	}
	fields := map[string]cue.Value{}
	for it.Next() {
		fields[it.Selector().Unquoted()] = it.Value()
	}
	for _, name := range modules.Facets() {
		t.Run(name, func(t *testing.T) {
			def, ok := fields[name]
			if !ok {
				t.Fatalf("hl.#Service has no field %s", name)
			}
			f, _ := modules.NewFacet(name)
			impls := map[string]bool{}
			for _, key := range modules.Implementations(name) {
				impls[key] = true
			}
			// An extension's field may be a map, as credentials is.
			typ := reflect.TypeOf(f).Elem()
			problems := compare("", def, typ, impls)
			if typ.Kind() == reflect.Struct {
				problems = compareStruct("", def, typ, impls)
			}
			for _, problem := range problems {
				t.Error(problem)
			}
			for key := range impls {
				v, ok := implementation(def, key)
				if !ok {
					t.Errorf("hl.#Service.%s has no key %s for its implementation", name, key)
					continue
				}
				impl, _ := modules.NewImplementation(name, key)
				for _, problem := range compareStruct("."+key, v, reflect.TypeOf(impl).Elem(), nil) {
					t.Error(problem)
				}
			}
		})
	}
}

// compare returns the differences between a CUE value and a Go type.
func compare(path string, v cue.Value, typ reflect.Type, skip map[string]bool) []string {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	kind := v.IncompleteKind()
	// A type with its own decoding (e.g. an object kept in key order, or a
	// string or a list of them) is checked by decoding the spec, not here: a
	// CUE struct fits it, or a value of its own kind.
	if reflect.PointerTo(typ).Implements(reflect.TypeFor[json.Unmarshaler]()) {
		if kind&cue.StructKind == 0 && !(typ.Kind() == reflect.Slice && kind&cue.ListKind != 0) {
			return []string{fmt.Sprintf("%s: Go %s decodes an object, CUE %s", label(path), typ, kind)}
		}
		return nil
	}
	// encoding/json decodes []byte from base64, as CUE exports bytes.
	if typ.Kind() == reflect.Slice && typ.Elem().Kind() == reflect.Uint8 {
		if kind&cue.BytesKind == 0 {
			return []string{fmt.Sprintf("%s: Go %s, CUE %s", label(path), typ, kind)}
		}
		return nil
	}
	want := map[reflect.Kind]cue.Kind{
		reflect.String: cue.StringKind,
		reflect.Bool:   cue.BoolKind,
		reflect.Int:    cue.IntKind,
		reflect.Slice:  cue.ListKind,
		reflect.Struct: cue.StructKind,
		reflect.Map:    cue.StructKind,
	}[typ.Kind()]
	if want == 0 || kind&want == 0 {
		return []string{fmt.Sprintf("%s: Go %s, CUE %s", label(path), typ, kind)}
	}

	switch typ.Kind() {
	case reflect.Slice:
		return compare(path+"[]", element(v, cue.AnyIndex), typ.Elem(), nil)
	case reflect.Map:
		return compare(path+"[*]", element(v, cue.AnyString), typ.Elem(), nil)
	case reflect.Struct:
		return compareStruct(path, v, typ, skip)
	}
	return nil
}

func compareStruct(path string, v cue.Value, typ reflect.Type, skip map[string]bool) []string {
	goFields := map[string]reflect.Type{}
	for f := range typ.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" || !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		goFields[name] = f.Type
	}

	// A disjunction of structs, e.g. a secret's op or its parts, decodes into
	// one Go struct holding the fields of every disjunct. It may be unified
	// with a struct of other fields, as #Auth embeds its client's
	// authentication among its options, or of hidden fields, as secrets are
	// with their _key, which aren't options.
	cueFields := map[string]cue.Value{}
	for _, d := range disjuncts(v) {
		// A disjunct that isn't a struct, as backup: false is, has no options:
		// the Go type decodes it itself.
		if d.IncompleteKind()&cue.StructKind == 0 {
			continue
		}
		it, err := d.Fields(cue.Optional(true))
		if err != nil {
			return []string{fmt.Sprintf("%s: %v", label(path), err)}
		}
		for it.Next() {
			// A field that is _|_ excludes another disjunct's, as #Network's
			// kinds do: it isn't an option.
			if it.Value().IncompleteKind() == cue.BottomKind {
				continue
			}
			cueFields[it.Selector().Unquoted()] = it.Value()
		}
	}

	var problems []string
	for name, ft := range goFields {
		cv, ok := cueFields[name]
		if !ok {
			problems = append(problems, fmt.Sprintf("%s: in Go, not in CUE", path+"."+name))
			continue
		}
		problems = append(problems, compare(path+"."+name, cv, ft, nil)...)
	}
	for name := range cueFields {
		if _, ok := goFields[name]; !ok && !skip[name] {
			problems = append(problems, fmt.Sprintf("%s: in CUE, not in Go", path+"."+name))
		}
	}
	sort.Strings(problems)
	return problems
}

func label(path string) string {
	if path == "" {
		return "options"
	}
	return path
}

// The comparison itself must catch drift in both directions.
func TestCompareFindsDrift(t *testing.T) {
	v := cuecontext.New().CompileString(`{
		module: "x"
		name:   string
		port?:  int
		extra:  string
		nested: {a: string}
		items: [string]: {b: string}
		keyed: [=~"^k"]: int
	}`)
	type opts struct {
		Name    string             `json:"name"`
		Port    string             `json:"port"`
		Missing bool               `json:"missing"`
		Nested  struct{ B string } `json:"nested"`
		Items   map[string]struct {
			C string `json:"c"`
		} `json:"items"`
		Keyed map[string]string `json:"keyed"`
	}
	got := compare("", v, reflect.TypeFor[opts](), map[string]bool{"module": true})
	want := []string{
		".extra: in CUE, not in Go",
		".items[*].b: in CUE, not in Go",
		".items[*].c: in Go, not in CUE",
		".keyed[*]: Go string, CUE int",
		".missing: in Go, not in CUE",
		".nested.B: in Go, not in CUE",
		".nested.a: in CUE, not in Go",
		".port: Go string, CUE int",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("compare:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// element returns the type of v's elements. In a disjunction with a default,
// such as *[] | [...string], the default may have no elements, so each branch
// is tried. A struct whose keys must match a regular expression has no value
// for any string, so its pattern constraint is used.
func element(v cue.Value, sel cue.Selector) cue.Value {
	if e := v.LookupPath(cue.MakePath(sel)); e.Exists() && e.Err() == nil {
		return e
	}
	_, branches := v.Expr()
	for _, b := range branches {
		if e := b.LookupPath(cue.MakePath(sel)); e.Exists() && e.Err() == nil {
			return e
		}
	}
	if it, err := v.Fields(cue.Patterns(true)); err == nil {
		for it.Next() {
			if it.Selector().ConstraintType()&cue.PatternConstraint != 0 {
				return it.Value()
			}
		}
	}
	return v.LookupPath(cue.MakePath(sel))
}

// disjuncts returns the structs v may be: itself, or each disjunct of a
// disjunction, of a disjunction within one, as #PodmanSecret holds
// #Secret's, or of a disjunction unified with other fields.
func disjuncts(v cue.Value) []cue.Value {
	switch op, args := cue.Dereference(v).Expr(); op {
	case cue.OrOp:
		var ds []cue.Value
		for _, a := range args {
			ds = append(ds, disjuncts(a)...)
		}
		return ds
	case cue.AndOp:
		// An extension declares a field it reads, such as mtls, as _: it
		// holds no options of its own.
		var ds []cue.Value
		for _, a := range args {
			if a.IncompleteKind() == cue.TopKind {
				continue
			}
			ds = append(ds, disjuncts(a)...)
		}
		return ds
	}
	return []cue.Value{v}
}

// implementation returns the value of a concept's key naming an
// implementation, in whichever disjunct has it.
func implementation(def cue.Value, key string) (cue.Value, bool) {
	for _, d := range disjuncts(def) {
		if d.IncompleteKind()&cue.StructKind == 0 {
			continue
		}
		if v := d.LookupPath(cue.MakePath(cue.Str(key).Optional())); v.Exists() {
			return v, true
		}
	}
	return cue.Value{}, false
}
