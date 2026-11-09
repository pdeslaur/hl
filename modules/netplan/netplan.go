// Package netplan adds VLAN interfaces with netplan. Its options are
// #Netplan in netplan.cue.
package netplan

import (
	"embed"
	"text/template"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
	"github.com/pdeslaur/home-infra/hl/modules"
)

//go:embed *.tmpl
var files embed.FS

var tmpl = template.Must(template.New("").Option("missingkey=error").ParseFS(files, "*.tmpl"))

// Netplan mirrors #Netplan.
type Netplan struct {
	Path  string `json:"path"`
	VLANs []VLAN `json:"vlans"`
}

// VLAN is a tagged interface named <link>.<id>.
type VLAN struct {
	ID   int    `json:"id"`
	Link string `json:"link"`
	MTU  int    `json:"mtu,omitempty"`
}

// Render adds the netplan file, applied when it changes. netplan rejects
// files others can read.
func (n *Netplan) Render(_ modules.Host, b *modules.Builder) error {
	text, err := modules.Render(tmpl, "vlans.yaml.tmpl", n)
	if err != nil {
		return err
	}
	b.File(bundle.File{Path: n.Path, Owner: "root:root", Mode: 0o600, Trigger: []string{"netplan", "apply"},
		Parts: []bundle.Part{bundle.Text(text)}})
	return nil
}
