package modules

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Concept is a facet that one of several implementations carries out, such
// as backups, which restic makes. Its field holds the options every
// implementation shares, and one key naming the implementation, registered
// as <field>.<key>, holding the implementation's own.
type Concept interface {
	Facet
	// Implementation returns the implementation carrying the facet out.
	Implementation() any
}

// Implementations returns the keys of the implementations registered for
// the concept a service field sets, sorted. Host modules sharing the prefix, such
// as edge.wireguard.forwarder, aren't implementations.
func Implementations(field string) []string {
	var keys []string
	for id := range registered {
		if _, host := NewModule(id); host {
			continue
		}
		if key, ok := strings.CutPrefix(id, field+"."); ok {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}

// DecodeConcept decodes the field setting a concept: its own options into
// v, and the one key naming a registered implementation into that
// implementation, which it returns. Both reject unknown fields.
func DecodeConcept(field string, data []byte, v any) (any, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	var keys []string
	for key := range fields {
		if _, ok := registered[field+"."+key]; ok {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	switch len(keys) {
	case 0:
		return nil, fmt.Errorf("names none of its implementations: %v", Implementations(field))
	case 1:
	default:
		return nil, fmt.Errorf("names more than one implementation: %v", keys)
	}
	key := keys[0]
	impl := registered[field+"."+key]()
	if err := Strict(fields[key], impl); err != nil {
		return nil, fmt.Errorf("%s: %w", key, err)
	}
	delete(fields, key)
	rest, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	if err := Strict(rest, v); err != nil {
		return nil, err
	}
	return impl, nil
}

// As sets *target to impl, an implementation DecodeConcept returned for the
// concept field sets, failing if impl doesn't implement the concept's
// interface.
func As[T any](impl any, target *T, field string) error {
	t, ok := impl.(T)
	if !ok {
		return fmt.Errorf("%T doesn't implement %s", impl, field)
	}
	*target = t
	return nil
}

// NewImplementation returns the implementation a key of a concept's field
// names, if one is registered.
func NewImplementation(field, key string) (any, bool) {
	new, ok := registered[field+"."+key]
	if !ok {
		return nil, false
	}
	return new(), true
}
