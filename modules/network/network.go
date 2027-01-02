// Package network is the concept of configuring a host's network: the VLAN
// interfaces carrying its services' macvlans, a capability (modules.Needs)
// that hl provides with the implementation the platform's netconfig names,
// netplan or networkmanager.
package network

import (
	"fmt"
	"maps"
	"regexp"
	"slices"

	"github.com/pdeslaur/hl/modules"
)

func init() {
	modules.RegisterProvider("vlans", -10, modules.ProviderFunc(provideVLANs))
}

var renderers = map[string]func([]modules.VLAN) modules.Module{}

// Register registers a VLAN renderer for a platform's netconfig value
// (e.g. "netplan" or "networkmanager") from an implementation's init.
func Register(netconfig string, new func([]modules.VLAN) modules.Module) {
	if _, dup := renderers[netconfig]; dup {
		panic(fmt.Sprintf("network renderer %s is registered twice", netconfig))
	}
	renderers[netconfig] = new
}

// linkRE matches the names schema.#Host accepts as a host's link.
var linkRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,14}$`)

// maxName is the longest interface name Linux accepts: IFNAMSIZ, less its NUL.
const maxName = 15

// Interface returns the name of the VLAN interface on link for id.
func Interface(link string, id int) string { return fmt.Sprintf("%s.%d", link, id) }

// Check reports whether h's link can carry vlans. Renderers call it before
// putting the link in paths, commands and files the host uses as root.
func Check(h modules.Host, vlans []modules.VLAN) error {
	if !linkRE.MatchString(h.Link) {
		return fmt.Errorf("link %q isn't an interface name", h.Link)
	}
	for _, v := range vlans {
		if v.ID < 1 || v.ID > 4094 {
			return fmt.Errorf("VLAN %d isn't from 1 to 4094", v.ID)
		}
		if name := Interface(h.Link, v.ID); len(name) > maxName {
			return fmt.Errorf("link %q is too long for VLAN %d: %s is over %d characters", h.Link, v.ID, name, maxName)
		}
	}
	return nil
}

func provideVLANs(h modules.HostSpec, reqs []modules.CapabilityRequest) ([]modules.HostModule, error) {
	vlans := map[int]modules.VLAN{}
	vlanFrom := map[int]string{}
	for _, r := range reqs {
		for _, v := range r.Needs.VLANs {
			prev, ok := vlans[v.ID]
			if !ok {
				vlans[v.ID], vlanFrom[v.ID] = v, r.From
				continue
			}
			if prev != v {
				return nil, fmt.Errorf("%s and %s ask for different VLAN %d interfaces: MTU %d and %d", vlanFrom[v.ID], r.From, v.ID, prev.MTU, v.MTU)
			}
		}
	}
	if len(vlans) == 0 {
		return nil, nil
	}
	var vs []modules.VLAN
	for _, id := range slices.Sorted(maps.Keys(vlans)) {
		vs = append(vs, vlans[id])
	}
	newMod, ok := renderers[h.Platform.NetConfig]
	if !ok {
		id := slices.Min(slices.Collect(maps.Keys(vlans)))
		return nil, fmt.Errorf("%s asks for VLAN %d, but the platform sets no netconfig to add it with", vlanFrom[id], id)
	}
	return []modules.HostModule{{Name: "vlans", Module: newMod(vs)}}, nil
}
