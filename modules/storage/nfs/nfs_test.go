package nfs

import (
	"reflect"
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

// Render accepts what #NAS and #Host.nas accept, as TestLoadNAS in
// internal/spec checks for the schema.
func TestRenderAccepts(t *testing.T) {
	const where = "/mnt/nas/media"
	for _, n := range []*NFS{
		{Server: "nas.example.com", Mounts: map[string]Mount{where: {Description: "NAS media share", Export: "/"}}},
		{Server: "192.0.2.1", Options: "soft,_netdev", Tmpfs: "/mnt", Mounts: map[string]Mount{where: {Export: "/TV Shows", Options: "hard"}}},
		{Server: "[2001:db8::1]", Mounts: map[string]Mount{where: {Export: `/a\b`, Pods: []string{"2fauth", "my_App.x"}}}},
		{Server: "[fe80::1%eth0]", Mounts: map[string]Mount{where: {Export: "/a"}}},
		{Server: "[fe80::1%%br0]", Mounts: map[string]Mount{where: {Export: "/a"}}},
	} {
		t.Run(n.Server, func(t *testing.T) { render(t, n) })
	}
}

// Render refuses values that would add lines to a unit or arguments to a
// command, before it adds anything.
func TestRenderRefuses(t *testing.T) {
	const where = "/mnt/nas/media"
	server := func(s string) NFS { return NFS{Server: s} }
	mount := func(m Mount) NFS {
		if m.Export == "" {
			m.Export = "/media"
		}
		return NFS{Server: "nas", Mounts: map[string]Mount{where: m}}
	}
	at := func(where string) NFS {
		return NFS{Server: "nas", Mounts: map[string]Mount{where: {Export: "/media"}}}
	}
	for _, tc := range []struct {
		n    NFS
		want string
	}{
		{server(""), "server"},
		{server("nas\nType=x"), "server"},
		{server("nas\n"), "server"},
		{server("-nas"), "server"},
		{server("nas x"), "server"},
		{server("nas/x"), "server"},
		{server("fe80::1"), "server"},
		{NFS{Server: "nas", Options: "soft\nType=x"}, "options"},
		{NFS{Server: "nas", Options: "soft, hard"}, "options"},
		{NFS{Server: "nas", Options: "soft\u00a0"}, "options"},
		{NFS{Server: "nas", Tmpfs: "/mnt\n"}, "tmpfs"},
		{NFS{Server: "nas", Tmpfs: "mnt"}, "tmpfs"},
		{at("/mnt/nas/a\nb"), "mount point"},
		{at("/mnt/nas/a b"), "mount point"},
		{at("/mnt/../etc"), "mount point"},
		{at(""), "mount point"},
		{mount(Mount{Description: "media\nAfter=x"}), where + ": description"},
		{mount(Mount{Description: `media\`}), where + ": description"},
		{mount(Mount{Export: "media"}), where + ": export"},
		{mount(Mount{Export: "/media\nEnvironment=LD_PRELOAD=/tmp/x.so"}), where + ": export"},
		{mount(Mount{Export: "/media\r"}), where + ": export"},
		{mount(Mount{Export: `/a\`}), where + ": export"},
		{mount(Mount{Options: "hard\n"}), where + ": options"},
		{mount(Mount{Options: "hard x"}), where + ": options"},
		{mount(Mount{Pods: []string{"jellyfin", "a\nb"}}), where + ": pod"},
		{mount(Mount{Pods: []string{"a b"}}), where + ": pod"},
		{mount(Mount{Pods: []string{""}}), where + ": pod"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			bun := &bundle.Bundle{}
			err := tc.n.Render(modules.Host{Name: "test"}, modules.NewBuilder(bun, "nas", map[string]string{}))
			if err == nil || !strings.HasPrefix(err.Error(), tc.want+" ") {
				t.Errorf("Render(%+v) = %v, want an error naming the %s", tc.n, err, tc.want)
			}
			if !reflect.DeepEqual(bun, &bundle.Bundle{}) {
				t.Errorf("Render(%+v) added %+v to the bundle", tc.n, bun)
			}
		})
	}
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
			text := files["/etc/systemd/system/"+mountUnit(where)].Parts[0].Text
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
