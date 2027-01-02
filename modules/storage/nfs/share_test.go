package nfs

import (
	"encoding/json"
	"reflect"
	"testing"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"

	"github.com/pdeslaur/hl/modules/moduletest"
)

func TestPath(t *testing.T) {
	for _, tc := range []struct {
		json string
		want Path
	}{
		{`"/srv/backups"`, Path{Dir: "/srv/backups"}},
		{`{"nfs": {"share": "backups"}}`, Path{Dir: "/mnt/nas/backups", NFS: &Ref{Share: "backups"}}},
		{`{"nfs": {"share": "family", "path": "Media", "ro": true}}`, Path{Dir: "/mnt/nas/family/Media", NFS: &Ref{Share: "family", Path: "Media", RO: true}}},
	} {
		var got Path
		if err := json.Unmarshal([]byte(tc.json), &got); err != nil {
			t.Fatalf("%s: %v", tc.json, err)
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s = %+v, want %+v", tc.json, got, tc.want)
		}
	}
	if err := json.Unmarshal([]byte(`{"smb": {}}`), new(Path)); err == nil {
		t.Error("an unknown kind of share decoded")
	}
}

// A host mounts each share with the share's own options, else the host's,
// else the NAS's. The module keeps the host's tmpfs, and a share names the
// services whose pods mount it.
func TestMounts(t *testing.T) {
	nas := &NAS{Server: "nas", Options: "soft", Shares: map[string]Share{
		"backups": {Export: "/export/backups"},
		"logs":    {Export: "/export/logs", Options: "hard"},
	}}
	mounts := map[string]Mount{
		"/mnt/nas/backups": {Description: "NAS backups share", Export: "/export/backups"},
		"/mnt/nas/logs":    {Description: "NAS logs share", Export: "/export/logs", Options: "hard", Pods: []string{"victorialogs"}},
	}
	for _, tc := range []struct {
		name string
		host Host
		want *NFS
	}{
		{"the lab's options", Host{}, &NFS{Server: "nas", Options: "soft", Mounts: mounts}},
		{"the host's options", Host{Options: "soft,nolock", Tmpfs: "/mnt"}, &NFS{Server: "nas", Options: "soft,nolock", Tmpfs: "/mnt", Mounts: mounts}},
	} {
		if got := nas.Mounts([]string{"backups", "logs"}, map[string][]string{"logs": {"victorialogs"}}, tc.host); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: mounts = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

// TestPathValues checks which paths inside a share #NFSPath and #NFSVolume
// accept: a line break would add lines to a container's quadlet.
func TestPathValues(t *testing.T) {
	for _, name := range []string{"#NFSPath", "#NFSVolume"} {
		def := moduletest.Definition(t, ".", name)
		check := func(path string) error {
			v := cuecontext.New().Encode(map[string]any{"share": "media", "path": path})
			return def.Unify(v).Validate(cue.Concrete(true))
		}
		for _, path := range []string{"a", "TV Shows", "Media/TV Shows", `Bob's "best"`, "Séries", ".hidden"} {
			if err := check(path); err != nil {
				t.Errorf("%s: %q refused: %v", name, path, err)
			}
		}
		for _, path := range []string{"", "/a", "a/", "../a", "a/./b", "\na", "a\n", "a\nPodmanArgs=--privileged", "a\rb", "a\tb", "a\x7fb", "a\u0085b"} {
			if check(path) == nil {
				t.Errorf("%s: %q accepted", name, path)
			}
		}
	}
}
