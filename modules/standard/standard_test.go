package standard

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"
	"cuelang.org/go/cue/load"

	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/moduletest"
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
			for _, problem := range compareStruct("", []cue.Value{def}, typ, map[string]bool{"module": true}) {
				t.Error(problem)
			}
		})
	}
}

// TestFacetOptionsMatch checks each facet's Go struct against its field of
// hl.#Service, as TestOptionsMatch does modules', and each of a concept's
// implementations against its key there.
func TestFacetOptionsMatch(t *testing.T) {
	it, err := moduletest.Definition(t, "../..", "#Service").Fields(cue.Optional(true))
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
			problems := compare("", []cue.Value{def}, typ, impls)
			if typ.Kind() == reflect.Struct {
				problems = compareStruct("", []cue.Value{def}, typ, impls)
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
				for _, problem := range compareStruct("."+key, []cue.Value{v}, reflect.TypeOf(impl).Elem(), nil) {
					t.Error(problem)
				}
			}
		})
	}
}

// compare returns the differences between a CUE value and a Go type. The value
// may be declared several times, by the disjuncts and conjuncts of the struct
// holding it: each declaration in vs must fit the type, and together they hold
// its fields.
func compare(path string, vs []cue.Value, typ reflect.Type, skip map[string]bool) []string {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	// A declaration that accepts anything, as a default's *_key | _ does, says
	// nothing next to one with a type.
	typed := slices.DeleteFunc(slices.Clone(vs), func(v cue.Value) bool {
		return v.IncompleteKind() == cue.TopKind
	})
	if len(typed) > 0 {
		vs = typed
	}

	var problems []string
	// A type with its own decoding (e.g. an object kept in key order, or a
	// string or a list of them) is checked by decoding the spec, not here: a
	// CUE struct fits it, or a value of its own kind.
	if reflect.PointerTo(typ).Implements(reflect.TypeFor[json.Unmarshaler]()) {
		for _, v := range vs {
			kind := v.IncompleteKind()
			if kind&cue.StructKind == 0 && !(typ.Kind() == reflect.Slice && kind&cue.ListKind != 0) {
				problems = append(problems, fmt.Sprintf("%s: Go %s decodes an object, CUE %s", label(path), typ, kind))
			}
		}
		return problems
	}
	want := map[reflect.Kind]cue.Kind{
		reflect.String: cue.StringKind,
		reflect.Bool:   cue.BoolKind,
		reflect.Int:    cue.IntKind,
		reflect.Slice:  cue.ListKind,
		reflect.Struct: cue.StructKind,
		reflect.Map:    cue.StructKind,
	}[typ.Kind()]
	// encoding/json decodes []byte from base64, as CUE exports bytes.
	isBytes := typ.Kind() == reflect.Slice && typ.Elem().Kind() == reflect.Uint8
	if isBytes {
		want = cue.BytesKind
	}
	var fit []cue.Value
	for _, v := range vs {
		if kind := v.IncompleteKind(); kind&want == 0 {
			problems = append(problems, fmt.Sprintf("%s: Go %s, CUE %s", label(path), typ, kind))
			continue
		}
		fit = append(fit, v)
	}
	if len(fit) == 0 || isBytes {
		return problems
	}

	switch typ.Kind() {
	case reflect.Slice:
		return append(problems, compare(path+"[]", elements(fit, cue.AnyIndex), typ.Elem(), nil)...)
	case reflect.Map:
		return append(problems, compare(path+"[*]", elements(fit, cue.AnyString), typ.Elem(), nil)...)
	case reflect.Struct:
		return append(problems, compareStruct(path, fit, typ, skip)...)
	}
	return problems
}

// compareStruct compares the fields of every declaration in vs, together, with
// a Go struct's.
func compareStruct(path string, vs []cue.Value, typ reflect.Type, skip map[string]bool) []string {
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
	cueFields := map[string][]cue.Value{}
	for _, v := range vs {
		for _, d := range disjuncts(v) {
			// A disjunct that isn't a struct, as backup: false is, has no
			// options: the Go type decodes it itself.
			if d.IncompleteKind()&cue.StructKind == 0 {
				continue
			}
			it, err := d.Fields(cue.Optional(true))
			if err != nil {
				return []string{fmt.Sprintf("%s: %v", label(path), err)}
			}
			for it.Next() {
				// A field that is _|_ excludes another disjunct's, as
				// #Network's kinds do: it isn't an option.
				if it.Value().IncompleteKind() == cue.BottomKind {
					continue
				}
				name := it.Selector().Unquoted()
				cueFields[name] = append(cueFields[name], it.Value())
			}
		}
	}

	var problems []string
	for name, ft := range goFields {
		cvs, ok := cueFields[name]
		if !ok {
			problems = append(problems, fmt.Sprintf("%s: in Go, not in CUE", path+"."+name))
			continue
		}
		problems = append(problems, compare(path+"."+name, cvs, ft, nil)...)
	}
	for name := range cueFields {
		if _, ok := goFields[name]; !ok && !skip[name] {
			problems = append(problems, fmt.Sprintf("%s: in CUE, not in Go", path+"."+name))
		}
	}
	// Two declarations of an option can have the same problem.
	slices.Sort(problems)
	return slices.Compact(problems)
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
	got := compare("", []cue.Value{v}, reflect.TypeFor[opts](), map[string]bool{"module": true})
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

// An option declared in several disjuncts or conjuncts is checked against each
// declaration, and its own options against all of them.
func TestCompareChecksEveryDeclaration(t *testing.T) {
	type nested struct {
		N struct {
			A string `json:"a"`
			B int    `json:"b"`
		} `json:"n"`
	}
	type drifted struct {
		N struct {
			A int    `json:"a"`
			B string `json:"b"`
		} `json:"n"`
	}
	type collections struct {
		L []struct {
			A string `json:"a"`
			B int    `json:"b"`
		} `json:"l"`
		M map[string]struct {
			A string `json:"a"`
			B int    `json:"b"`
		} `json:"m"`
	}
	drift := []string{".n.a: Go int, CUE string", ".n.b: Go string, CUE int"}
	for _, tc := range []struct {
		name string
		cue  string
		typ  reflect.Type
		want []string
	}{
		{
			name: "default that accepts anything",
			cue:  `{name: string} & {name: *"k" | _}`,
			typ: reflect.TypeFor[struct {
				Name int `json:"name"`
			}](),
			want: []string{".name: Go int, CUE string"},
		},
		{
			name: "derived secret's name",
			cue: `{
				#Derive: {name: string}
				derive: #Derive
				_key:   string
				derive: name: *_key | _
			}`,
			typ: reflect.TypeFor[struct {
				Derive struct {
					Name int `json:"name"`
				} `json:"derive"`
			}](),
			want: []string{".derive.name: Go int, CUE string"},
		},
		{
			name: "same problem in two disjuncts",
			cue:  `{name: string, a: int} | {name: string, a: int}`,
			typ: reflect.TypeFor[struct {
				Name int `json:"name"`
				A    int `json:"a"`
			}](),
			want: []string{".name: Go int, CUE string"},
		},
		{
			name: "nested in disjuncts",
			cue:  `{n: {a: string}} | {n: {b: int}}`,
			typ:  reflect.TypeFor[nested](),
		},
		{
			name: "drift nested in each disjunct",
			cue:  `{n: {a: string}} | {n: {b: int}}`,
			typ:  reflect.TypeFor[drifted](),
			want: drift,
		},
		{
			name: "nested in conjuncts",
			cue:  `{n: {a: string, b: int}} & {n: {b: 1}}`,
			typ:  reflect.TypeFor[nested](),
		},
		{
			name: "drift nested in the earlier conjunct",
			cue:  `{n: {a: string, b: int}} & {n: {b: 1}}`,
			typ:  reflect.TypeFor[drifted](),
			want: drift,
		},
		{
			name: "missing from Go in the earlier disjunct",
			cue:  `{n: {a: string, c: int}} | {n: {b: int}}`,
			typ:  reflect.TypeFor[nested](),
			want: []string{".n.c: in CUE, not in Go"},
		},
		{
			name: "elements in disjuncts",
			cue: `{l: [...{a: string}], m: [string]: {a: string}} |
				{l: [...{b: int}], m: [string]: {b: int}}`,
			typ: reflect.TypeFor[collections](),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := cuecontext.New().CompileString(tc.cue)
			if err := v.Err(); err != nil {
				t.Fatal(err)
			}
			if got := compare("", []cue.Value{v}, tc.typ, nil); !slices.Equal(got, tc.want) {
				t.Errorf("compare:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}
}

// elements returns the type of each value's elements.
func elements(vs []cue.Value, sel cue.Selector) []cue.Value {
	var es []cue.Value
	for _, v := range vs {
		es = append(es, element(v, sel))
	}
	return es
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
