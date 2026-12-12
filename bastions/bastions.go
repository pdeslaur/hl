// Package bastions is how hl reaches a host with no public SSH: through a
// provider's managed access service, such as an OCI Bastion. A provider is a
// Go package beside its CUE options that registers itself from its init; the
// spec sets a host's ssh.bastion, whose `provider` field names it.
package bastions

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"slices"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// Bastion connects to a host's SSH port through a provider's managed access
// service. Its fields are the bastion's options, decoded from the spec with
// unknown fields rejected.
type Bastion interface {
	// Dial connects to addr, the host's SSH port as the bastion reaches it.
	// hl speaks SSH to the host over the connection, checking the host's key
	// as it would without a bastion.
	Dial(ctx context.Context, addr string, auth SSH) (net.Conn, error)
}

// SSH is how hl authenticates over SSH, for bastions reached over SSH
// themselves.
type SSH struct {
	// Config returns the configuration hl connects to addr as user with: the
	// agent's keys, and the host key checked against ~/.ssh/known_hosts.
	Config func(user, addr string) *ssh.ClientConfig
	// Keys lists the agent's public keys.
	Keys func() ([]*agent.Key, error)
	// Add adds a key to the agent, for a bastion that can't take the
	// agent's own keys, such as security keys.
	Add func(agent.AddedKey) error
}

// registered maps the id a bastion names in its `provider` field to a
// constructor of the provider.
var registered = map[string]func() Bastion{}

// Register registers a bastion provider under id, from a package's init.
func Register(id string, new func() Bastion) {
	if _, dup := registered[id]; dup {
		panic(fmt.Sprintf("bastion provider %s is registered twice", id))
	}
	registered[id] = new
}

// IDs returns the registered provider ids, sorted.
func IDs() []string {
	return slices.Sorted(maps.Keys(registered))
}

// New returns the bastion provider registered under id, if any.
func New(id string) (Bastion, bool) {
	new, ok := registered[id]
	if !ok {
		return nil, false
	}
	return new(), true
}

// Decode returns the bastion raw describes, with its options set; nil when
// raw is empty, for a host reached directly.
func Decode(raw json.RawMessage) (Bastion, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	var id string
	if err := json.Unmarshal(fields["provider"], &id); err != nil {
		return nil, fmt.Errorf("no bastion provider: %w", err)
	}
	b, ok := New(id)
	if !ok {
		return nil, fmt.Errorf("unknown bastion provider %q (known: %v)", id, IDs())
	}
	delete(fields, "provider")
	opts, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}

	dec := json.NewDecoder(bytes.NewReader(opts))
	dec.DisallowUnknownFields()
	if err := dec.Decode(b); err != nil {
		return nil, fmt.Errorf("bastion %s: %w", id, err)
	}
	return b, nil
}
