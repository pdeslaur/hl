// Package https is the concept of serving a service over HTTPS through a
// proxy in its pod: the https facet. Its implementations, such as caddy,
// register as https.<key>.
package https

import (
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/pod"
)

func init() {
	modules.Register("service.https", func() any { return new(HTTPS) })
}

// HTTPS mirrors #HTTPS, a service's https field, and its implementation.
type HTTPS struct {
	Port     int      `json:"port"`
	Domains  []string `json:"domains"`
	Routes   []Route  `json:"routes"`
	Auth     *Auth    `json:"auth,omitempty"`
	Bearer   *Bearer  `json:"bearer,omitempty"`
	HTTP3    bool     `json:"http3"`
	Timeouts Timeouts `json:"timeouts"`
	// Impl is the proxy, named by its key.
	Impl Implementation `json:"-"`
}

// Implementation is a proxy serving the service over HTTPS.
type Implementation interface {
	// Extend adds the proxy, serving h, to the service's pod.
	Extend(s modules.Service, h *HTTPS, p *pod.Pod, b *modules.Builder) error
	// Ports returns the ports the proxy itself listens on in the pod, and
	// what each is.
	Ports() map[int]string
}

// Timeouts mirrors #HTTPS.timeouts.
type Timeouts struct {
	Send string `json:"send,omitempty"`
}

// Route mirrors #HTTPS.routes.
type Route struct {
	Port  int      `json:"port"`
	Paths []string `json:"paths"`
}

// Auth mirrors #Auth.
type Auth struct {
	Issuer          string                    `json:"issuer"`
	ClientID        string                    `json:"clientID"`
	ClientSecret    *modules.Secret           `json:"clientSecret,omitempty"`
	ClientAssertion string                    `json:"clientAssertion,omitempty"`
	BypassPaths     []string                  `json:"bypassPaths"`
	BypassQuery     modules.Ordered           `json:"bypassQuery"`
	BypassHeaders   map[string]modules.Secret `json:"bypassHeaders"`
	SetHeaders      map[string]modules.Secret `json:"setHeaders"`
	Paths           []string                  `json:"paths"`
	ForwardClaims   map[string]string         `json:"forwardClaims"`
	Scopes          []string                  `json:"scopes,omitempty"`
	ForwardIDToken  string                    `json:"forwardIDToken,omitempty"`
	CallbackPath    string                    `json:"callbackPath,omitempty"`
	LogoutPath      string                    `json:"logoutPath,omitempty"`
	CookieDomain    string                    `json:"cookieDomain,omitempty"`
	Refresh         bool                      `json:"refresh"`
	TouchIcon       string                    `json:"touchIcon,omitempty"`
}

// Bearer mirrors #Bearer.
type Bearer struct {
	Issuer        string            `json:"issuer"`
	Resource      string            `json:"resource"`
	ClientIDs     []string          `json:"clientIDs"`
	ForwardClaims map[string]string `json:"forwardClaims"`
}

// UnmarshalJSON decodes the shared options and the implementation's.
func (h *HTTPS) UnmarshalJSON(data []byte) error {
	type plain HTTPS
	impl, err := modules.DecodeConcept("https", data, (*plain)(h))
	if err != nil {
		return err
	}
	return modules.As(impl, &h.Impl, "https")
}

// Implementation returns the proxy.
func (h *HTTPS) Implementation() any { return h.Impl }

// Extend adds the proxy.
func (h *HTTPS) Extend(s modules.Service, p *pod.Pod, b *modules.Builder) error {
	return h.Impl.Extend(s, h, p, b)
}

// Proxy is a facet serving the service over HTTPS, which also serves its
// limited mTLS callers.
type Proxy interface {
	// Ports returns the ports it listens on in the pod, and what each is.
	Ports() map[int]string
	// Hostnames returns the domains it serves.
	Hostnames() []string
}

// Front is in front of the service's proxy, such as a tunnel: it dials the
// proxy on localhost:443 and passes on the client's address in a header,
// which the proxy trusts from it alone.
type Front interface {
	ClientIPHeader() string
}

// Limiter is a facet asking the HTTPS proxy to serve local listeners that
// forward only allowed requests to a target port, such as limited mTLS
// callers.
type Limiter interface {
	LimitedListeners() []LimitedListener
}

// LimitedListener is a local HTTP listener the proxy serves for callers
// allowed only specific requests.
type LimitedListener struct {
	// Callers are the callers' names, sorted.
	Callers []string
	Listen  int
	Target  int
	// Get are the paths they may GET; Requests, the requests they may make.
	Get      []string
	Requests []AllowedRequest
	// Query replaces each request's query string, unless nil: an empty one
	// removes it.
	Query       map[string]string
	DropHeaders []string
}

// AllowedRequest is a method and path pattern a LimitedListener permits.
type AllowedRequest struct {
	Method string `json:"method"`
	Path   string `json:"path"`
}

// Hostnames returns the domains the proxy serves.
func (h *HTTPS) Hostnames() []string { return h.Domains }

// Ports returns the ports the proxy listens on in the pod, and what each
// is, which the pod's other listeners can't take: its own, the service's,
// and its routes'.
func (h *HTTPS) Ports() map[int]string {
	ports := map[int]string{}
	if h.Impl != nil {
		ports = h.Impl.Ports()
	}
	ports[h.Port] = "https.port"
	for _, r := range h.Routes {
		ports[r.Port] = "a route"
	}
	return ports
}
