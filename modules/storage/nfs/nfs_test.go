package nfs

import (
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/modules"
)

// A mount point outside the tmpfs couldn't be created on the read-only root.
func TestMountOutsideTmpfs(t *testing.T) {
	n := &NFS{Server: "nas", Tmpfs: "/mnt", Mounts: map[string]Mount{
		"/mnt/nas/backups": {Export: "/backups"},
		"/srv/media":       {Export: "/media"},
	}}
	b := modules.NewBuilder(&bundle.Bundle{}, "nas", map[string]string{})
	err := n.Render(modules.Host{Name: "test"}, b)
	if err == nil || !strings.Contains(err.Error(), "/srv/media isn't under the tmpfs /mnt") {
		t.Errorf("err = %v, want /srv/media refused", err)
	}
}

// TestMountAfterStatd checks that a share unmounts before rpc-statd stops:
// unmounting a share with NFSv3 locks asks statd to stop monitoring the
// server, which waits out an RPC timeout once statd is gone.
func TestMountAfterStatd(t *testing.T) {
	bun := &bundle.Bundle{}
	n := &NFS{Server: "nas", Mounts: map[string]Mount{"/mnt/nas/media": {Description: "media", Export: "/media"}}}
	if err := n.Render(modules.Host{}, modules.NewBuilder(bun, "nfs", map[string]string{})); err != nil {
		t.Fatal(err)
	}
	for _, f := range bun.Files {
		if !strings.HasSuffix(f.Path, ".mount") {
			continue
		}
		var text strings.Builder
		for _, p := range f.Parts {
			text.WriteString(p.Text)
		}
		if !strings.Contains(text.String(), "\nAfter=rpc-statd.service\n") {
			t.Errorf("%s isn't ordered after rpc-statd.service:\n%s", f.Path, text.String())
		}
		return
	}
	t.Fatal("no mount unit rendered")
}
