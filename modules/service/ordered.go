package service

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// Ordered is a JSON object of strings decoded in its key order. CUE exports
// fields in the order the spec declares them, and that order decides the
// order of lines such as Environment= and Volume=.
type Ordered []Entry

// Entry is one key and value of an Ordered.
type Entry struct {
	Key, Value string
}

// UnmarshalJSON decodes an object, keeping its key order.
func (o *Ordered) UnmarshalJSON(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return fmt.Errorf("want an object of strings, got %s", b)
	}
	*o = nil
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		var v string
		if err := dec.Decode(&v); err != nil {
			return fmt.Errorf("%v: %w", t, err)
		}
		*o = append(*o, Entry{Key: t.(string), Value: v})
	}
	_, err := dec.Token()
	return err
}
