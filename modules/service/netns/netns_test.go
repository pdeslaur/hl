package netns

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
)

func TestShimLink(t *testing.T) {
	render := func(link string) (*bundle.Bundle, error) {
		b := &bundle.Bundle{}
		return b, (&Netns{Shims: []string{link}}).Render(modules.Host{Name: "h"}, modules.NewBuilder(b, "netns", map[string]string{}))
	}

	b, err := render("eth0")
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range b.Files {
		paths = append(paths, f.Path)
	}
	want := []string{
		DHCPScript,
		PinScript,
		"/etc/sysctl.d/60-shim-eth0.conf",
		"/etc/systemd/network/50-shim-eth0.netdev",
		"/etc/systemd/network/50-shim-eth0.network",
		"/etc/systemd/network/10-netplan-eth0.network.d/50-shim-eth0.conf",
	}
	if !reflect.DeepEqual(paths, want) {
		t.Errorf("files = %q, want %q", paths, want)
	}

	for _, link := range []string{"", "../../cron.d/x", "eth0;id;", "eth0\n"} {
		t.Run(fmt.Sprintf("refuses %q", link), func(t *testing.T) {
			b, err := render(link)
			if want := fmt.Sprintf("link %q", link); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("err = %v, want %s", err, want)
			}
			if !reflect.DeepEqual(b, &bundle.Bundle{}) {
				t.Errorf("bundle = %+v, want it empty", b)
			}
		})
	}
}
