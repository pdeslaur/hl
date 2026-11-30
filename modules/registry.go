package modules

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// registered maps a module's id to its constructor.
var registered = map[string]func() any{}

// Register registers a module under id, from a package's init. A host
// module's id is what an instance names in its `module` field, such as
// time.chrony; a facet's is service.<field>, the service field setting it;
// an implementation of a concept's is <field>.<key>, the key naming it in
// that field.
func Register(id string, new func() any) {
	if _, dup := registered[id]; dup {
		panic(fmt.Sprintf("module %s is registered twice", id))
	}
	if field, ok := strings.CutPrefix(id, "service."); ok {
		if _, ok := new().(Facet); !ok || field == "" {
			panic(fmt.Sprintf("module %s is not a facet", id))
		}
	}
	registered[id] = new
}

// Modules returns the ids of the registered host modules, sorted: what an
// instance names in its `module` field.
func Modules() []string {
	var ids []string
	for id := range registered {
		if _, ok := NewModule(id); ok {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

// NewModule returns the host module registered under id, if any.
func NewModule(id string) (Module, bool) {
	new, ok := registered[id]
	if !ok {
		return nil, false
	}
	m, ok := new().(Module)
	return m, ok
}

// Decode returns the host module an instance names, with its options set.
func Decode(raw json.RawMessage) (Module, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	var id string
	if err := json.Unmarshal(fields["module"], &id); err != nil {
		return nil, fmt.Errorf("no module id: %w", err)
	}
	m, ok := NewModule(id)
	if !ok {
		return nil, fmt.Errorf("unknown module %q (known: %v)", id, Modules())
	}
	delete(fields, "module")
	opts, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}

	if err := Strict(opts, m); err != nil {
		return nil, fmt.Errorf("module %s: %w", id, err)
	}
	return m, nil
}
