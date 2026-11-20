package nfs

import (
	"strings"
	"testing"

	"github.com/pdeslaur/home-infra/hl/internal/bundle"
	"github.com/pdeslaur/home-infra/hl/modules"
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
