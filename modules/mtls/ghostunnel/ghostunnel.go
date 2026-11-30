// Package ghostunnel carries services' mTLS through ghostunnel sidecars: an
// implementation of the mtls concept, mtls.ghostunnel.
package ghostunnel

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/mtls"
	"github.com/pdeslaur/hl/modules/workloadidentity/spire"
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
// allowed everything, forwarding to its app on 127.0.0.1; one more,
// mtls-<caller>, for each limited caller, forwarding to the https proxy;
// and a client, mtls-<callee>, listening on 127.0.0.1 for each service it
// calls.
func (g *Ghostunnel) Extend(s modules.Service, m *mtls.MTLS, p *pod.Pod, b *modules.Builder) error {
	add := func(name string, args []string) error {
		c := g.sidecar(s.Name, name, args)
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
		if err := add("mtls-"+l.Caller, serverArgs(l.Port, l.Listen, []string{l.ID})); err != nil {
			return err
		}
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
// the service's SVID from the host's SPIRE agent, through the socket's
// directory mounted read-only and not relabeled: the agent's, not the
// service's.
func (g *Ghostunnel) sidecar(service, name string, args []string) *pod.Container {
	args = append(args, "--use-workload-api-addr", "unix://"+spire.Socket)
	return &pod.Container{
		Image:           g.Image,
		AutoUpdate:      "registry",
		Name:            service + "-" + name,
		DropCapability:  []string{"ALL"},
		Exec:            strings.Join(args, " "),
		Group:           "10001",
		NoNewPrivileges: true,
		// ghostunnel exits when it can't resolve its target, so it retries
		// slower than systemd's start limit, 5 starts in 10s, until it can.
		RestartSec: "5s",
		User:       "10001",
		Volume:     []string{spire.SocketDir + ":" + spire.SocketDir + ":ro"},
	}
}
