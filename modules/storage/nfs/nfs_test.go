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

// Every share is mounted nosuid and nodev, wherever its options are set.
func TestMountOptions(t *testing.T) {
	const where = "/mnt/nas/media"
	for _, tc := range []struct {
		name, nas, host, share, want string
	}{
		{"default", "soft,timeo=30,_netdev,nosuid,nodev", "", "", "soft,timeo=30,_netdev,nosuid,nodev"},
		{"empty", "", "", "", "nosuid,nodev"},
		{"nas", "hard", "", "", "hard,nosuid,nodev"},
		{"host", "hard", "soft,nolock", "", "soft,nolock,nosuid,nodev"},
		{"share", "soft", "soft,nolock", "hard,_netdev", "hard,_netdev,nosuid,nodev"},
		{"nosuid already set", "nosuid,hard", "", "", "hard,nosuid,nodev"},
		{"nodev already set", "hard,nodev", "", "", "hard,nosuid,nodev"},
		{"both already set", "nodev,nosuid,defaults", "", "", "defaults,nosuid,nodev"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nas := &NAS{Server: "nas", Options: tc.nas, Shares: map[string]Share{"media": {Export: "/media", Options: tc.share}}}
			files := render(t, nas.Mounts([]string{"media"}, nil, Host{Options: tc.host}))
			text := files["/etc/systemd/system/"+Unit(where)].Parts[0].Text
			if want := "\nOptions=" + tc.want + "\n"; !strings.Contains(text, want) {
				t.Errorf("unit = %q, want it to hold %q", text, want)
			}
		})
	}
}

// Options undoing the protections, and empty entries, are refused by mount
// point.
func TestMountOptionsRefused(t *testing.T) {
	const where = "/mnt/nas/media"
	for _, tc := range []struct{ options, want string }{
		{"hard,suid", "allow suid"},
		{"dev,hard", "allow dev"},
		{"suid=recursive", "allow suid"},
		{"hard, dev", "allow dev"},
		{"hard,,nolock", "have an empty entry"},
		{"hard,", "have an empty entry"},
	} {
		for name, n := range map[string]*NFS{
			"module": {Server: "nas", Options: tc.options, Mounts: map[string]Mount{where: {Export: "/media"}}},
			"share":  {Server: "nas", Mounts: map[string]Mount{where: {Export: "/media", Options: tc.options}}},
		} {
			t.Run(name+" "+tc.options, func(t *testing.T) {
				err := n.Render(modules.Host{Name: "test"}, modules.NewBuilder(&bundle.Bundle{}, "nas", map[string]string{}))
				if err == nil || !strings.Contains(err.Error(), where+": ") || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("err = %v, want one naming %s that the options %s", err, where, tc.want)
				}
			})
		}
	}
}
