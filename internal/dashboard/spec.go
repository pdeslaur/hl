// Package dashboard is the lab's dashboard: a card for each service of the
// spec hl compiled into it, with what each host's hlet reports, its
// snapshot and live samples.
package dashboard

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
)

// Spec mirrors hlet.#Spec, the spec.json hl fills the dashboard in with.
type Spec struct {
	Hosts    map[string]SpecHost    `json:"hosts"`
	Port     int                    `json:"port"`
	Auth     *SpecAuth              `json:"auth,omitempty"`
	Services map[string]SpecService `json:"services"`
}

// SpecAuth is who signs the dashboard's users in: nil when it doesn't itself.
type SpecAuth struct {
	Issuer   string `json:"issuer"`
	ClientID string `json:"clientID"`
}

// SpecHost is a host of the lab.
type SpecHost struct {
	Address  string `json:"address"`
	ReadOnly bool   `json:"readOnly"`
}

// SpecService is a service as the spec writes it.
type SpecService struct {
	Host       string                   `json:"host"`
	UID        int                      `json:"uid"`
	Network    string                   `json:"network,omitempty"`
	Domains    []string                 `json:"domains,omitempty"`
	Containers map[string]SpecContainer `json:"containers"`
	MTLS       *SpecMTLS                `json:"mtls,omitempty"`
	Actions    []string                 `json:"actions"`
	Backup     *SpecBackup              `json:"backup,omitempty"`
}

// SpecContainer is a container of a service's pod, by podman's name.
type SpecContainer struct {
	Image      string `json:"image"`
	AutoUpdate string `json:"autoUpdate"`
	Health     bool   `json:"health"`
	Oneshot    bool   `json:"oneshot"`
	Sidecar    bool   `json:"sidecar"`
}

// SpecMTLS is who a service calls and is called by.
type SpecMTLS struct {
	Calls   []string `json:"calls"`
	Callers []string `json:"callers"`
}

// SpecBackup is a service's backup.
type SpecBackup struct {
	Offsite bool `json:"offsite"`
}

// LoadSpec reads spec.json.
func LoadSpec(path string) (*Spec, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s Spec
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &s, nil
}

// HletHosts returns the hosts running hlet, those a service names, sorted.
func (s *Spec) HletHosts() []string {
	hosts := map[string]bool{}
	for _, svc := range s.Services {
		hosts[svc.Host] = true
	}
	return slices.Sorted(maps.Keys(hosts))
}

// ServicesOn returns the services on host, sorted.
func (s *Spec) ServicesOn(host string) []string {
	var names []string
	for name, svc := range s.Services {
		if svc.Host == host {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}
