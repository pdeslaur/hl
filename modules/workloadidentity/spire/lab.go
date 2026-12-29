package spire

import (
	"encoding/json"
	"fmt"
)

// KeybrokerPort is the port of the key broker in the server's pod.
const KeybrokerPort = 8443

// Lab mirrors #SPIRE: the lab's SPIRE server, and what its agents
// share.
type Lab struct {
	TrustDomain string `json:"trustDomain"`
	Domain      string `json:"domain"`
	Version     string `json:"version"`
	DevIDDir    string `json:"devidDir"`
	// Server is the server's service. hl.#Lab fills it in from the rest,
	// which Go only decodes.
	Server struct {
		Service         string          `json:"service"`
		Image           string          `json:"image"`
		Port            int             `json:"port"`
		JWTIssuer       string          `json:"jwtIssuer,omitempty"`
		EndorsementCAs  []string        `json:"endorsementCAs"`
		BundlePublisher json.RawMessage `json:"bundlePublisher,omitempty"`
	} `json:"server"`
	Agent struct {
		UID                int               `json:"uid"`
		SHA256             map[string]string `json:"sha256"`
		TrustBundleURL     string            `json:"trustBundleURL"`
		AvailabilityTarget string            `json:"availabilityTarget"`
	} `json:"agent"`
}

// ServiceID returns the SPIFFE ID of a service: spiffe://<trust
// domain>/svc/<name>.
func (l *Lab) ServiceID(name string) string {
	return "spiffe://" + l.TrustDomain + "/svc/" + name
}

// HostID returns the SPIFFE ID of a host's workload: spiffe://<trust
// domain>/host/<host>/<workload>.
func (l *Lab) HostID(host, workload string) string {
	return "spiffe://" + l.TrustDomain + "/host/" + host + "/" + workload
}

// Address returns a service's DNS name: <name>.<domain>.
func (l *Lab) Address(name string) string {
	return name + "." + l.Domain
}

// KeybrokerURL returns the URL of the key broker in the server's pod.
func (l *Lab) KeybrokerURL() string {
	return fmt.Sprintf("https://%s:%d", l.Address(l.Server.Service), KeybrokerPort)
}
