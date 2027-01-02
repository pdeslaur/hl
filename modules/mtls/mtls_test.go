package mtls

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/https"
	"github.com/pdeslaur/hl/pod"
)

// impl records what Extend was given.
type impl struct{ got *MTLS }

func (i *impl) Extend(_ modules.Service, m *MTLS, _ *pod.Pod, _ *modules.Builder) error {
	i.got = m
	return nil
}

func init() {
	modules.Register("mtls.test", func() any { return new(impl) })
}

func extend(t *testing.T, m *MTLS, facets ...modules.Facet) (*pod.Pod, error) {
	t.Helper()
	if m.Impl == nil {
		m.Impl = &impl{}
	}
	s := modules.Service{Name: "svc", Facets: append(facets, m), Volumes: []string{"run"}, Namespace: &modules.Namespace{Path: "/run/hl/svc/net"}}
	p := &pod.Pod{Name: "svc"}
	b := modules.NewBuilder(&bundle.Bundle{}, "svc", map[string]string{})
	return p, m.Extend(s, p, b)
}

// web is an https facet serving on port.
func web(port int) *https.HTTPS {
	return &https.HTTPS{Port: port, Domains: []string{"svc.example"}}
}

func caller(id string) Caller { return Caller{ID: "spiffe://td/svc/" + id} }

func get(id string, port int) Caller {
	return Caller{ID: "spiffe://td/svc/" + id, Port: port, Get: []string{"/ping"}}
}

// sock is a caller setting socket, at path in the volume run, on port.
func sock(id string, port int, path string) Caller {
	return Caller{ID: "spiffe://td/svc/" + id, Port: port, Socket: &Socket{Volume: "run", Path: path}}
}

func call(port int) Call {
	return Call{LocalPort: port, Address: "b:9443", SPIFFEID: "spiffe://td/svc/b"}
}

func TestExtendRefuses(t *testing.T) {
	for _, tc := range []struct {
		name  string
		m     *MTLS
		https *https.HTTPS
		want  string
	}{{
		name: "neither callers nor calls",
		m:    &MTLS{},
		want: "mtls sets neither callers nor calls",
	}, {
		name: "a port without callers",
		m:    &MTLS{Port: 9443, Calls: map[string]Call{"b": call(19000)}},
		want: "port or target without callers",
	}, {
		name: "a target without callers",
		m:    &MTLS{Target: 8080, Calls: map[string]Call{"b": call(19000)}},
		want: "port or target without callers",
	}, {
		name: "callers without a target",
		m:    &MTLS{Port: 9443, Callers: map[string]Caller{"a": caller("a")}},
		want: "mtls.target is unset",
	}, {
		name: "to itself",
		m:    &MTLS{Port: 9443, Target: 9443, Callers: map[string]Caller{"a": caller("a")}},
		want: "forwards port 9443 to itself",
	}, {
		name:  "on the app's port",
		m:     &MTLS{Port: 8080, Target: 9000, Callers: map[string]Caller{"a": caller("a")}},
		https: web(8080),
		want:  "mtls.port is port 8080, which https.port uses",
	}, {
		name:  "on a route's port",
		m:     &MTLS{Port: 9000, Target: 8080, Callers: map[string]Caller{"a": caller("a")}},
		https: &https.HTTPS{Port: 8080, Routes: []https.Route{{Port: 9000, Paths: []string{"/api/*"}}}},
		want:  "mtls.port is port 9000, which a route uses",
	}, {
		name: "a call on the mtls port",
		m:    &MTLS{Port: 9443, Target: 8080, Callers: map[string]Caller{"a": caller("a")}, Calls: map[string]Call{"b": call(9443)}},
		want: "mtls.calls.b.localPort is port 9443, which mtls.port uses",
	}, {
		name: "a call on the app's port",
		m:    &MTLS{Port: 9443, Target: 8080, Callers: map[string]Caller{"a": caller("a")}, Calls: map[string]Call{"b": call(8080)}},
		want: "mtls.calls.b.localPort is port 8080, which mtls.target uses",
	}, {
		name: "two calls on one port",
		m:    &MTLS{Calls: map[string]Call{"b": call(8080), "c": call(8080)}},
		want: "mtls.calls.c.localPort is port 8080, which mtls.calls.b.localPort uses",
	}, {
		name:  "a call on the https port, without callers",
		m:     &MTLS{Calls: map[string]Call{"b": call(8080)}},
		https: web(8080),
		want:  "mtls.calls.b.localPort is port 8080, which https.port uses",
	}, {
		name: "get without https",
		m:    &MTLS{Target: 8080, Callers: map[string]Caller{"g": get("g", 9444)}},
		want: "mtls.callers.g sets get, which needs https",
	}, {
		name:  "get without a port",
		m:     &MTLS{Target: 8080, Callers: map[string]Caller{"g": get("g", 0)}},
		https: web(8080),
		want:  "mtls.callers.g sets get without a port",
	}, {
		name: "a port without get, requests or socket",
		m:    &MTLS{Port: 9443, Target: 8080, Callers: map[string]Caller{"a": {ID: "spiffe://td/svc/a", Port: 9444}}},
		want: "mtls.callers.a sets a port without get, requests or socket",
	}, {
		name: "a target without get or requests",
		m:    &MTLS{Port: 9443, Target: 8080, Callers: map[string]Caller{"a": {ID: "spiffe://td/svc/a", Target: 8081}}},
		want: "mtls.callers.a sets a target without get or requests",
	}, {
		name: "requests without https",
		m:    &MTLS{Target: 8080, Callers: map[string]Caller{"r": {ID: "spiffe://td/host/r/up", Port: 9444, Requests: []Request{{Method: "POST", Path: "/up/*"}}}}},
		want: "mtls.callers.r sets requests, which needs https",
	}, {
		name:  "requests without a port",
		m:     &MTLS{Target: 8080, Callers: map[string]Caller{"r": {ID: "spiffe://td/host/r/up", Requests: []Request{{Method: "POST", Path: "/up/*"}}}}},
		https: web(8080),
		want:  "mtls.callers.r sets requests without a port",
	}, {
		name:  "both get and requests",
		m:     &MTLS{Target: 8080, Callers: map[string]Caller{"r": {ID: "spiffe://td/svc/r", Port: 9444, Get: []string{"/ping"}, Requests: []Request{{Method: "POST", Path: "/up/*"}}}}},
		https: web(8080),
		want:  "mtls.callers.r sets both get and requests",
	}, {
		name:  "query without requests",
		m:     &MTLS{Target: 8080, Callers: map[string]Caller{"g": {ID: "spiffe://td/svc/g", Port: 9444, Get: []string{"/ping"}, Query: map[string]string{"a": "b"}}}},
		https: web(8080),
		want:  "mtls.callers.g sets query or dropHeaders without requests",
	}, {
		name: "an empty query without requests",
		m:    &MTLS{Port: 9443, Target: 8080, Callers: map[string]Caller{"a": {ID: "spiffe://td/svc/a", Query: map[string]string{}}}},
		want: "mtls.callers.a sets query or dropHeaders without requests",
	}, {
		name: "dropHeaders without requests",
		m:    &MTLS{Port: 9443, Target: 8080, Callers: map[string]Caller{"a": {ID: "spiffe://td/svc/a", DropHeaders: []string{"X-*"}}}},
		want: "mtls.callers.a sets query or dropHeaders without requests",
	}, {
		name: "callers allowed everything without a port",
		m:    &MTLS{Target: 8080, Callers: map[string]Caller{"a": caller("a")}},
		want: "mtls.port is unset, which callers without get, requests or socket need",
	}, {
		name:  "a port without callers allowed everything",
		m:     &MTLS{Port: 9443, Target: 8080, Callers: map[string]Caller{"g": get("g", 9444)}},
		https: web(8080),
		want:  "mtls.port is set, but every caller sets get, requests or socket",
	}, {
		name:  "get on the mtls port",
		m:     &MTLS{Port: 9443, Target: 8080, Callers: map[string]Caller{"a": caller("a"), "g": get("g", 9443)}},
		https: web(8080),
		want:  "mtls.callers.g.port is port 9443, which mtls.port uses",
	}, {
		name: "the mtls port on a limited caller's target",
		m: &MTLS{Port: 9443, Target: 8080, Callers: map[string]Caller{
			"a": caller("a"),
			"g": {ID: "spiffe://td/svc/g", Port: 9444, Target: 9443, Get: []string{"/ping"}},
		}},
		https: web(8080),
		want:  "mtls.port is port 9443, which mtls.callers.g.target uses",
	}, {
		name:  "the app on the get listener",
		m:     &MTLS{Target: 2020, Callers: map[string]Caller{"g": get("g", 9444)}},
		https: web(2020),
		want:  "is port 2020, which https.port uses",
	}, {
		name:  "a call to a limited caller",
		m:     &MTLS{Target: 8080, Callers: map[string]Caller{"g": get("g", 9444)}, Calls: map[string]Call{"g": call(19000)}},
		https: web(8080),
		want:  "mtls calls g, which mtls.callers limits to get",
	}, {
		name: "a shared port, allowed different paths",
		m: &MTLS{Target: 8080, Callers: map[string]Caller{
			"g": get("g", 9444),
			"h": {ID: "spiffe://td/svc/h", Port: 9444, Get: []string{"/other"}},
		}},
		https: web(8080),
		want:  "mtls.callers.g and h share port 9444, but not what they're allowed",
	}, {
		name: "a shared port, through different targets",
		m: &MTLS{Target: 8080, Callers: map[string]Caller{
			"g": get("g", 9444),
			"h": {ID: "spiffe://td/svc/h", Port: 9444, Target: 8081, Get: []string{"/ping"}},
		}},
		https: web(8080),
		want:  "mtls.callers.g and h share port 9444, but not what they're allowed",
	}, {
		name: "a shared port, one with an empty query",
		m: &MTLS{Target: 8080, Callers: map[string]Caller{
			"r": {ID: "spiffe://td/svc/r", Port: 9444, Requests: []Request{{Method: "POST", Path: "/up/*"}}},
			"s": {ID: "spiffe://td/svc/s", Port: 9444, Requests: []Request{{Method: "POST", Path: "/up/*"}}, Query: map[string]string{}},
		}},
		https: web(8080),
		want:  "mtls.callers.r and s share port 9444, but not what they're allowed",
	}, {
		name: "a shared port, allowed different requests",
		m: &MTLS{Target: 8080, Callers: map[string]Caller{
			"r": {ID: "spiffe://td/svc/r", Port: 9444, Requests: []Request{{Method: "POST", Path: "/up/*"}}},
			"s": {ID: "spiffe://td/svc/s", Port: 9444, Requests: []Request{{Method: "PUT", Path: "/up/*"}}},
		}},
		https: web(8080),
		want:  "mtls.callers.r and s share port 9444, but not what they're allowed",
	}, {
		name: "a shared port, with different query values",
		m: &MTLS{Target: 8080, Callers: map[string]Caller{
			"r": {ID: "spiffe://td/svc/r", Port: 9444, Requests: []Request{{Method: "POST", Path: "/up/*"}}, Query: map[string]string{"a": "b"}},
			"s": {ID: "spiffe://td/svc/s", Port: 9444, Requests: []Request{{Method: "POST", Path: "/up/*"}}, Query: map[string]string{"a": "c"}},
		}},
		https: web(8080),
		want:  "mtls.callers.r and s share port 9444, but not what they're allowed",
	}, {
		name: "a shared port, one dropping headers",
		m: &MTLS{Target: 8080, Callers: map[string]Caller{
			"r": {ID: "spiffe://td/svc/r", Port: 9444, Requests: []Request{{Method: "POST", Path: "/up/*"}}},
			"s": {ID: "spiffe://td/svc/s", Port: 9444, Requests: []Request{{Method: "POST", Path: "/up/*"}}, DropHeaders: []string{"X-*"}},
		}},
		https: web(8080),
		want:  "mtls.callers.r and s share port 9444, but not what they're allowed",
	}, {
		name: "a socket without a port",
		m:    &MTLS{Callers: map[string]Caller{"k": sock("k", 0, "k.sock")}},
		want: "mtls.callers.k sets socket without a port",
	}, {
		name: "a socket and a target",
		m: &MTLS{Callers: map[string]Caller{
			"k": {ID: "spiffe://td/svc/k", Port: 9446, Target: 8098, Socket: &Socket{Volume: "run", Path: "k.sock"}},
		}},
		want: "mtls.callers.k sets socket with target, get or requests",
	}, {
		name: "a socket and an empty query",
		m: &MTLS{Callers: map[string]Caller{
			"k": {ID: "spiffe://td/svc/k", Port: 9446, Query: map[string]string{}, Socket: &Socket{Volume: "run", Path: "k.sock"}},
		}},
		want: "mtls.callers.k sets socket with target, get or requests",
	}, {
		name: "a socket in another volume",
		m: &MTLS{Callers: map[string]Caller{
			"k": {ID: "spiffe://td/svc/k", Port: 9446, Socket: &Socket{Volume: "data", Path: "k.sock"}},
		}},
		want: `mtls.callers.k.socket.volume "data" is no named volume`,
	}, {
		name: "a socket outside its volume",
		m:    &MTLS{Callers: map[string]Caller{"k": sock("k", 9446, "../k.sock")}},
		want: `mtls.callers.k.socket.path "../k.sock" isn't a path inside the volume`,
	}, {
		name: "a socket on a port taken",
		m: &MTLS{Port: 9443, Target: 8080, Callers: map[string]Caller{
			"a": caller("a"),
			"k": sock("k", 9443, "k.sock"),
		}},
		want: "mtls.callers.k.port is port 9443, which mtls.port uses",
	}} {
		t.Run(tc.name, func(t *testing.T) {
			var facets []modules.Facet
			if tc.https != nil {
				facets = append(facets, tc.https)
			}
			if _, err := extend(t, tc.m, facets...); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

// TestExtend checks what the implementation is given, the callers it serves
// and the limited ones the proxy serves, and the pod resolving callees.
func TestExtend(t *testing.T) {
	i := &impl{}
	m := &MTLS{
		Port: 9443, Target: 8080,
		Callers: map[string]Caller{
			"a": caller("a"),
			"g": get("g", 9444),
			"r": {
				ID: "spiffe://td/svc/r", Port: 9445, Target: 8081, Requests: []Request{{Method: "POST", Path: "/up/*"}},
				Query: map[string]string{"a": "b"}, DropHeaders: []string{"X-*"},
			},
			// Shares r's listener, allowed the same requests.
			"s": {
				ID: "spiffe://td/svc/s", Port: 9445, Target: 8081, Requests: []Request{{Method: "POST", Path: "/up/*"}},
				Query: map[string]string{"a": "b"}, DropHeaders: []string{"X-*"},
			},
		},
		Calls: map[string]Call{"b": call(19000)},
		Impl:  i,
	}
	p, err := extend(t, m, web(8080))
	if err != nil {
		t.Fatal(err)
	}
	if i.got != m {
		t.Errorf("implementation given %+v", i.got)
	}
	if got := m.Allowed(); len(got) != 1 || got[0] != "spiffe://td/svc/a" {
		t.Errorf("allowed = %v", got)
	}
	l := m.Limited()
	if len(l) != 2 || !slices.Equal(l[0].Callers, []string{"g"}) || l[0].Listen != 2020 || l[0].Target != 8080 || l[0].Port != 9444 ||
		!slices.Equal(l[1].Callers, []string{"r", "s"}) || l[1].Listen != 2021 || l[1].Target != 8081 ||
		!slices.Equal(l[1].IDs, []string{"spiffe://td/svc/r", "spiffe://td/svc/s"}) {
		t.Errorf("limited = %+v", l)
	}
	proxied := m.LimitedListeners()
	if len(proxied) != 2 || !slices.Equal(proxied[0].Get, []string{"/ping"}) ||
		!slices.Equal(proxied[1].Requests, []Request{{Method: "POST", Path: "/up/*"}}) ||
		!maps.Equal(proxied[1].Query, map[string]string{"a": "b"}) || !slices.Equal(proxied[1].DropHeaders, []string{"X-*"}) {
		t.Errorf("proxied = %+v", proxied)
	}
	if len(p.Keys) != 1 || p.Keys[0] != (pod.Line{Key: "AddHost", Value: "b:127.0.0.1"}) {
		t.Errorf("pod keys = %v", p.Keys)
	}
}

// TestExtendCallsOnly checks a service that only calls others: no port or
// target needed, the pod resolving each callee, and no callers to serve.
func TestExtendCallsOnly(t *testing.T) {
	i := &impl{}
	m := &MTLS{Calls: map[string]Call{"b": call(19000), "c": call(19001)}, Impl: i}
	p, err := extend(t, m)
	if err != nil {
		t.Fatal(err)
	}
	if i.got != m {
		t.Errorf("implementation given %+v", i.got)
	}
	want := []pod.Line{{Key: "AddHost", Value: "b:127.0.0.1"}, {Key: "AddHost", Value: "c:127.0.0.1"}}
	if !slices.Equal(p.Keys, want) {
		t.Errorf("pod keys = %v, want %v", p.Keys, want)
	}
	if got := m.Allowed(); len(got) != 0 {
		t.Errorf("allowed = %v", got)
	}
	if got := m.Limited(); len(got) != 0 {
		t.Errorf("limited = %+v", got)
	}
	if got := m.Sockets(); len(got) != 0 {
		t.Errorf("sockets = %+v", got)
	}
}

// TestDecode checks an mtls field: the shared options and its one
// implementation, unknown fields rejected.
func TestDecode(t *testing.T) {
	var m MTLS
	if err := json.Unmarshal([]byte(`{"target": 8080, "callers": {"a": {"id": "spiffe://td/svc/a"}}, "test": {}}`), &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Impl.(*impl); !ok || m.Target != 8080 || len(m.Callers) != 1 {
		t.Errorf("decoded %+v", m)
	}
	if err := json.Unmarshal([]byte(`{"targt": 8080, "test": {}}`), &m); err == nil || !strings.Contains(err.Error(), "targt") {
		t.Errorf("err = %v, want the unknown field named", err)
	}
}

// TestEmptyQuery checks that an empty query reaches the proxy as one, apart
// from an unset query.
func TestEmptyQuery(t *testing.T) {
	var m MTLS
	if err := json.Unmarshal([]byte(`{"target": 8080, "callers": {
		"r": {"id": "spiffe://td/svc/r", "port": 9444, "requests": [{"method": "POST", "path": "/up/*"}], "query": {}},
		"s": {"id": "spiffe://td/svc/s", "port": 9445, "requests": [{"method": "POST", "path": "/up/*"}]}
	}, "test": {}}`), &m); err != nil {
		t.Fatal(err)
	}
	if _, err := extend(t, &m, web(8080)); err != nil {
		t.Fatal(err)
	}
	l := m.LimitedListeners()
	if len(l) != 2 || l[0].Query == nil || len(l[0].Query) != 0 || l[1].Query != nil {
		t.Errorf("listeners = %+v, want an empty query, then none", l)
	}
}

// TestExtendSockets checks callers setting socket: listeners of their own,
// apart from the callers allowed everything, and no target needed when
// every caller sets socket.
func TestExtendSockets(t *testing.T) {
	m := &MTLS{
		Port: 9443, Target: 8080,
		Callers: map[string]Caller{"a": caller("a"), "k": sock("k", 9446, "internal/k.sock")},
	}
	if _, err := extend(t, m); err != nil {
		t.Fatal(err)
	}
	if got := m.Allowed(); !slices.Equal(got, []string{"spiffe://td/svc/a"}) {
		t.Errorf("allowed = %v", got)
	}
	if got := m.Limited(); len(got) != 0 {
		t.Errorf("limited = %+v", got)
	}
	want := []SocketListener{{Caller: "k", ID: "spiffe://td/svc/k", Port: 9446, Socket: Socket{Volume: "run", Path: "internal/k.sock"}}}
	if got := m.Sockets(); !slices.Equal(got, want) {
		t.Errorf("sockets = %+v, want %+v", got, want)
	}

	alone := &MTLS{Callers: map[string]Caller{"k": sock("k", 9446, "k.sock")}}
	if _, err := extend(t, alone); err != nil {
		t.Errorf("socket callers alone: %v", err)
	}
}

// TestExtendNeedsNamespace checks that mTLS refuses a service without a
// namespace of its own, which only a macvlan network gives it.
func TestExtendNeedsNamespace(t *testing.T) {
	m := &MTLS{Port: 9443, Target: 8080, Callers: map[string]Caller{"a": caller("a")}, Impl: &impl{}}
	s := modules.Service{Name: "svc", Facets: []modules.Facet{m}}
	b := modules.NewBuilder(&bundle.Bundle{}, "svc", map[string]string{})
	if err := m.Extend(s, &pod.Pod{Name: "svc"}, b); err == nil || !strings.Contains(err.Error(), "mtls needs a macvlan network") {
		t.Errorf("err = %v, want mtls to need a macvlan network", err)
	}
}
