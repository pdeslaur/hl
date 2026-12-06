// Package ghostunnel carries services' mTLS through ghostunnel sidecars: an
// implementation of the mtls concept, mtls.ghostunnel.
package ghostunnel

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/mtls"
	"github.com/pdeslaur/hl/modules/workloadidentity"
	"github.com/pdeslaur/hl/pod"
)

func init() {
	modules.Register("mtls.ghostunnel", func() any { return new(Ghostunnel) })
}

// Ghostunnel mirrors #Ghostunnel, a service's mtls.ghostunnel.
type Ghostunnel struct {
	Image string `json:"image"`
}

// Extend adds the sidecars: a server, mtls, if the service accepts callers
// allowed everything, forwarding to its app on 127.0.0.1; one more for each
// listener of limited callers, forwarding to the https proxy, mtls-<caller>
// for one caller and mtls-<port> for several sharing it; one, mtls-<caller>,
// for each caller setting socket, forwarding to the socket in the volume it
// mounts; and a client,
// mtls-<callee>, listening on 127.0.0.1 for each service it calls.
func (g *Ghostunnel) Extend(s modules.Service, m *mtls.MTLS, p *pod.Pod, b *modules.Builder) error {
	wi, ok := workloadidentity.Of(s.Facets)
	if !ok {
		return fmt.Errorf("mtls.ghostunnel needs workloadidentity, which proves the service's SPIFFE ID")
	}
	api := wi.WorkloadAPI()
	add := func(name string, args []string) error {
		c := g.sidecar(s.Name, name, args, api)
		if p.Container(c.Name) != nil {
			return fmt.Errorf("container %s has the name of a ghostunnel sidecar", name)
		}
		p.Add(c)
		return nil
	}
	if allow := m.Allowed(); len(allow) > 0 {
		if err := add("mtls", serverArgs(m.Port, m.Target, allow)); err != nil {
			return err
		}
	}
	for _, l := range m.Limited() {
		name := "mtls-" + l.Callers[0]
		if len(l.Callers) > 1 {
			name = fmt.Sprintf("mtls-%d", l.Port)
		}
		if err := add(name, serverArgs(l.Port, l.Listen, l.IDs)); err != nil {
			return err
		}
	}
	for _, l := range m.Sockets() {
		args := []string{"server",
			"--listen", fmt.Sprintf("0.0.0.0:%d", l.Port),
			"--target", "unix:" + path.Join(socketDir, l.Socket.Path),
			"--allow-uri", l.ID}
		c := g.sidecar(s.Name, "mtls-"+l.Caller, args, api)
		if p.Container(c.Name) != nil {
			return fmt.Errorf("container mtls-%s has the name of a ghostunnel sidecar", l.Caller)
		}
		// Not relabeled: the container serving the socket labels the volume.
		c.Volume = append(c.Volume, pod.VolumeUnit(s.Name, l.Socket.Volume)+":"+socketDir)
		p.Add(c)
	}
	for _, callee := range slices.Sorted(maps.Keys(m.Calls)) {
		c := m.Calls[callee]
		err := add("mtls-"+callee, []string{"client",
			"--listen", fmt.Sprintf("127.0.0.1:%d", c.LocalPort),
			"--target", c.Address,
			"--verify-uri", c.SPIFFEID})
		if err != nil {
			return err
		}
	}
	return nil
}

// socketDir is where a socket caller's sidecar mounts the socket's volume.
const socketDir = "/run/mtls"

// serverArgs returns the arguments of a ghostunnel server listening on port
// and forwarding to target on 127.0.0.1, for the SPIFFE IDs in allow.
func serverArgs(port, target int, allow []string) []string {
	args := []string{"server",
		"--listen", fmt.Sprintf("0.0.0.0:%d", port),
		"--target", fmt.Sprintf("127.0.0.1:%d", target)}
	for _, id := range allow {
		args = append(args, "--allow-uri", id)
	}
	return args
}

// sidecar returns a ghostunnel sidecar of service running args. It obtains
// the service's SVID through api, the Workload API.
func (g *Ghostunnel) sidecar(service, name string, args []string, api workloadidentity.Endpoint) *pod.Container {
	args = append(args, "--use-workload-api-addr", api.Address)
	return &pod.Container{
		Image:           g.Image,
		AutoUpdate:      "registry",
		Name:            service + "-" + name,
		DropCapability:  []string{"ALL"},
		Exec:            strings.Join(args, " "),
		Group:           "10001",
		NoNewPrivileges: true,
		User:            "10001",
		Volume:          []string{api.Volume},
	}
}
