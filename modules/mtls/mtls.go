// Package mtls is the concept of services calling one another over mutual
// TLS, each end authenticated by its SPIFFE ID: the mtls facet. Its
// implementations, such as ghostunnel, register as mtls.<key>.
package mtls

import (
	"cmp"
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/https"
	"github.com/pdeslaur/hl/pod"
)

func init() {
	modules.Register("service.mtls", func() any { return new(MTLS) })
}

// MTLS mirrors #MTLS, a service's mtls field, and its implementation.
type MTLS struct {
	// DNSName is what callers dial, which hl.#Lab reads.
	DNSName string `json:"dnsName,omitempty"`
	Port    int    `json:"port,omitempty"`
	Target  int    `json:"target,omitempty"`
	// Callers are keyed by the services' names.
	Callers map[string]Caller `json:"callers,omitempty"`
	// Calls are keyed by the callees' names.
	Calls map[string]Call `json:"calls,omitempty"`
	// Impl carries the calls, named by its key.
	Impl Implementation `json:"-"`
}

// Caller mirrors an entry of #MTLS.callers.
type Caller struct {
	ID string `json:"id"`
	// Host is a host's unit calling, rather than a service, which hl.#Lab
	// reads.
	Host *struct {
		Name string `json:"name"`
		Unit string `json:"unit"`
	} `json:"host,omitempty"`
	Port        int               `json:"port,omitempty"`
	Target      int               `json:"target,omitempty"`
	Get         []string          `json:"get,omitempty"`
	Requests    []Request         `json:"requests,omitempty"`
	Query       map[string]string `json:"query,omitzero"`
	DropHeaders []string          `json:"dropHeaders,omitempty"`
	Socket      *Socket           `json:"socket,omitempty"`
}

// Socket mirrors #Socket: a unix socket at Path in the service's named
// volume Volume.
type Socket struct {
	Volume string `json:"volume"`
	Path   string `json:"path"`
}

// SocketListener is the listener of a caller setting socket: on Port, it
// accepts only ID and forwards to the socket.
type SocketListener struct {
	Caller string
	ID     string
	Port   int
	Socket Socket
}

// Request mirrors #Request: a method and a path pattern.
type Request = https.AllowedRequest

// Call mirrors an entry of #MTLS.calls.
type Call struct {
	LocalPort int    `json:"localPort"`
	Address   string `json:"address"`
	SPIFFEID  string `json:"spiffeID"`
}

// Limited is a listener for callers limited to get or requests: on Port, it
// accepts only their IDs and forwards to the https proxy on
// 127.0.0.1:Listen, which sends Target the requests they're allowed.
// Callers setting the same port share its listener, limited alike.
type Limited struct {
	// Callers are the callers' names, sorted, and IDs their SPIFFE IDs.
	Callers        []string
	IDs            []string
	Port           int
	Listen, Target int
	// Get are the paths they may GET; Requests, the requests they may make.
	Get      []string
	Requests []Request
	// Query replaces each request's query string, unless nil: an empty one
	// removes it.
	Query       map[string]string
	DropHeaders []string
}

// Implementation carries a service's mTLS calls.
type Implementation interface {
	// Extend adds the listeners and clients: one on m.Port, forwarding to
	// m.Target, for the callers in m.Allowed(); one for each of
	// m.Limited(), on its Port, forwarding to its Listen; one for each of
	// m.Sockets(), on its Port, forwarding to its socket; and a client on
	// 127.0.0.1 for each of m.Calls.
	Extend(s modules.Service, m *MTLS, p *pod.Pod, b *modules.Builder) error
}

// UnmarshalJSON decodes the shared options and the implementation's.
func (m *MTLS) UnmarshalJSON(data []byte) error {
	type plain MTLS
	impl, err := modules.DecodeConcept("mtls", data, (*plain)(m))
	if err != nil {
		return err
	}
	return modules.As(impl, &m.Impl, "mtls")
}

// Implementation returns what carries the calls.
func (m *MTLS) Implementation() any { return m.Impl }

// listenPort is the first port the https proxy serves the limited callers
// on, on 127.0.0.1: the i-th of them on listenPort+i.
const listenPort = 2020

// limit names what limits the caller, get or requests, or is empty for a
// caller allowed everything.
func (c Caller) limit() string {
	switch {
	case len(c.Get) > 0:
		return "get"
	case len(c.Requests) > 0:
		return "requests"
	}
	return ""
}

// Allowed returns the SPIFFE IDs of the callers allowed everything, sorted
// by name.
func (m *MTLS) Allowed() []string {
	var ids []string
	for _, c := range slices.Sorted(maps.Keys(m.Callers)) {
		if m.Callers[c].limit() == "" && m.Callers[c].Socket == nil {
			ids = append(ids, m.Callers[c].ID)
		}
	}
	return ids
}

// Sockets returns the listeners of the callers setting socket, sorted by
// name.
func (m *MTLS) Sockets() []SocketListener {
	var out []SocketListener
	for _, name := range slices.Sorted(maps.Keys(m.Callers)) {
		if c := m.Callers[name]; c.Socket != nil {
			out = append(out, SocketListener{Caller: name, ID: c.ID, Port: c.Port, Socket: *c.Socket})
		}
	}
	return out
}

// Limited returns the listeners of the callers limited to get or requests,
// one for each port they set, in the order of their first caller's name,
// which the https proxy serves: the i-th on listenPort+i. A listener's
// limits are its first caller's; checkOptions refuses callers sharing a port
// but not their limits.
func (m *MTLS) Limited() []Limited {
	var out []Limited
	byPort := map[int]int{}
	for _, name := range slices.Sorted(maps.Keys(m.Callers)) {
		c := m.Callers[name]
		if c.limit() == "" {
			continue
		}
		if i, ok := byPort[c.Port]; ok && c.Port != 0 {
			out[i].Callers = append(out[i].Callers, name)
			out[i].IDs = append(out[i].IDs, c.ID)
			continue
		}
		byPort[c.Port] = len(out)
		out = append(out, Limited{
			Callers: []string{name}, IDs: []string{c.ID}, Port: c.Port, Listen: listenPort + len(out), Target: cmp.Or(c.Target, m.Target),
			Get: c.Get, Requests: c.Requests, Query: c.Query, DropHeaders: c.DropHeaders,
		})
	}
	return out
}

// LimitedListeners implements https.Limiter, returning the local listeners
// the HTTPS proxy serves for limited callers.
func (m *MTLS) LimitedListeners() []https.LimitedListener {
	limited := m.Limited()
	out := make([]https.LimitedListener, len(limited))
	for i, l := range limited {
		out[i] = https.LimitedListener{
			Callers:     l.Callers,
			Listen:      l.Listen,
			Target:      l.Target,
			Get:         l.Get,
			Requests:    l.Requests,
			Query:       l.Query,
			DropHeaders: l.DropHeaders,
		}
	}
	return out
}

// sameLimits reports whether two limited callers are allowed the same
// requests, through the same target.
func sameLimits(a, b Caller) bool {
	return a.Target == b.Target && slices.Equal(a.Get, b.Get) && slices.Equal(a.Requests, b.Requests) &&
		(a.Query == nil) == (b.Query == nil) && maps.Equal(a.Query, b.Query) && slices.Equal(a.DropHeaders, b.DropHeaders)
}

// Extend checks the options and ports, has the pod resolve each callee to
// 127.0.0.1, and adds the implementation's listeners and clients, which
// listen in the service's own namespace.
func (m *MTLS) Extend(s modules.Service, p *pod.Pod, b *modules.Builder) error {
	if _, err := s.RequireNamespace("mtls"); err != nil {
		return err
	}
	if err := m.checkOptions(s); err != nil {
		return err
	}
	if err := m.checkPorts(s); err != nil {
		return err
	}
	for _, callee := range slices.Sorted(maps.Keys(m.Calls)) {
		p.Keys = append(p.Keys, pod.Line{Key: "AddHost", Value: callee + ":127.0.0.1"})
	}
	return m.Impl.Extend(s, m, p, b)
}

// checkOptions checks the options, apart from whether their ports collide.
func (m *MTLS) checkOptions(s modules.Service) error {
	if len(m.Callers) == 0 {
		if len(m.Calls) == 0 {
			return fmt.Errorf("mtls sets neither callers nor calls")
		}
		if m.Port != 0 || m.Target != 0 {
			return fmt.Errorf("mtls sets a port or target without callers")
		}
		return nil
	}
	if m.Target == 0 && len(m.Sockets()) < len(m.Callers) {
		return fmt.Errorf("mtls.target is unset, which callers without socket need")
	}
	_, hasProxy := modules.Find[https.Proxy](s.Facets)
	for _, name := range slices.Sorted(maps.Keys(m.Callers)) {
		c := m.Callers[name]
		if c.Socket != nil {
			if err := checkSocket(name, c, s.Volumes); err != nil {
				return err
			}
			continue
		}
		limit := c.limit()
		if c.Port != 0 && limit == "" {
			return fmt.Errorf("mtls.callers.%s sets a port without get or requests", name)
		}
		if c.Target != 0 && limit == "" {
			return fmt.Errorf("mtls.callers.%s sets a target without get or requests", name)
		}
		if (c.Query != nil || len(c.DropHeaders) > 0) && len(c.Requests) == 0 {
			return fmt.Errorf("mtls.callers.%s sets query or dropHeaders without requests", name)
		}
		if limit == "" {
			continue
		}
		if len(c.Get) > 0 && len(c.Requests) > 0 {
			return fmt.Errorf("mtls.callers.%s sets both get and requests", name)
		}
		if !hasProxy {
			return fmt.Errorf("mtls.callers.%s sets %s, which needs https, for its proxy", name, limit)
		}
		if c.Port == 0 {
			return fmt.Errorf("mtls.callers.%s sets %s without a port", name, limit)
		}
		if _, ok := m.Calls[name]; ok {
			return fmt.Errorf("mtls calls %s, which mtls.callers limits to %s", name, limit)
		}
	}
	for _, l := range m.Limited() {
		first := l.Callers[0]
		for _, name := range l.Callers[1:] {
			if !sameLimits(m.Callers[first], m.Callers[name]) {
				return fmt.Errorf("mtls.callers.%s and %s share port %d, but not what they're allowed", first, name, l.Port)
			}
		}
	}
	if len(m.Allowed()) == 0 {
		if m.Port != 0 {
			return fmt.Errorf("mtls.port is set, but every caller sets get, requests or socket")
		}
		return nil
	}
	if m.Port == 0 {
		return fmt.Errorf("mtls.port is unset, which callers without get or requests need")
	}
	if m.Target == m.Port {
		return fmt.Errorf("mtls forwards port %d to itself", m.Port)
	}
	return nil
}

// checkPorts checks that the listeners have ports of their own: the pod's
// containers share its network namespace. The options have passed
// checkOptions.
func (m *MTLS) checkPorts(s modules.Service) error {
	taken := map[int]string{}
	if proxy, ok := modules.Find[https.Proxy](s.Facets); ok {
		maps.Copy(taken, proxy.Ports())
	}

	// The app listens on the targets, often https.port too, so they may be
	// taken already. Record them all before claiming any listener's port.
	record := func(target int, what string) {
		if _, ok := taken[target]; !ok && target != 0 {
			taken[target] = what
		}
	}
	record(m.Target, "mtls.target")
	for _, name := range slices.Sorted(maps.Keys(m.Callers)) {
		record(m.Callers[name].Target, "mtls.callers."+name+".target")
	}

	claim := func(port int, what string) error {
		if other, ok := taken[port]; ok {
			return fmt.Errorf("%s is port %d, which %s uses", what, port, other)
		}
		taken[port] = what
		return nil
	}
	if m.Port != 0 {
		if err := claim(m.Port, "mtls.port"); err != nil {
			return err
		}
	}
	for _, l := range m.Limited() {
		first := l.Callers[0]
		if err := claim(l.Port, "mtls.callers."+first+".port"); err != nil {
			return err
		}
		if err := claim(l.Listen, "the https proxy's listener for "+first); err != nil {
			return err
		}
	}
	for _, l := range m.Sockets() {
		if err := claim(l.Port, "mtls.callers."+l.Caller+".port"); err != nil {
			return err
		}
	}
	for _, callee := range slices.Sorted(maps.Keys(m.Calls)) {
		if err := claim(m.Calls[callee].LocalPort, "mtls.calls."+callee+".localPort"); err != nil {
			return err
		}
	}
	return nil
}

// checkSocket checks a caller setting socket: a port of its own, nothing
// else limiting it, and a socket in one of the service's named volumes.
func checkSocket(name string, c Caller, volumes []string) error {
	switch {
	case c.Port == 0:
		return fmt.Errorf("mtls.callers.%s sets socket without a port", name)
	case c.limit() != "" || c.Target != 0 || c.Query != nil || len(c.DropHeaders) > 0:
		return fmt.Errorf("mtls.callers.%s sets socket with target, get or requests", name)
	case !slices.Contains(volumes, c.Socket.Volume):
		return fmt.Errorf("mtls.callers.%s.socket.volume %q is no named volume of the service's containers", name, c.Socket.Volume)
	case !filepath.IsLocal(c.Socket.Path):
		return fmt.Errorf("mtls.callers.%s.socket.path %q isn't a path inside the volume", name, c.Socket.Path)
	}
	return nil
}
