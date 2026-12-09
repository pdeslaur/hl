package nfs

import (
	"encoding/json"
	"reflect"
	"testing"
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

// A host mounts each share once, with the share's options or the NAS's;
// services asking for shares merge, unless they disagree. A share names the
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
