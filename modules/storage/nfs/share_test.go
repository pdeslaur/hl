package nfs

import (
	"encoding/json"
	"reflect"
	"strings"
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
// services asking for shares merge, unless they disagree.
func TestMounts(t *testing.T) {
	nas := &NAS{Server: "nas", Options: "soft", Shares: map[string]Share{
		"backups": {Export: "/export/backups"},
		"logs":    {Export: "/export/logs", Options: "hard"},
	}}
	refs := []Ref{{Share: "backups", Path: "services"}, {Share: "logs", Path: "a"}, {Share: "logs", Path: "b"}}
	if err := nas.Check(refs); err != nil {
		t.Fatal(err)
	}
	want := &NFS{Server: "nas", Options: "soft", Mounts: map[string]Mount{
		"/mnt/nas/backups": {Description: "NAS backups share", Export: "/export/backups"},
		"/mnt/nas/logs":    {Description: "NAS logs share", Export: "/export/logs", Options: "hard"},
	}}
	a, b := nas.Mounts(refs[:1]), nas.Mounts(refs[1:])
	got, err := a.Merge(b)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("merged = %+v, want %+v", got, want)
	}
	if len(a.Mounts) != 1 {
		t.Errorf("merging changed a request: %+v", a)
	}

	other := *b
	other.Server = "nas2"
	if _, err := a.Merge(&other); err == nil || !strings.Contains(err.Error(), "different NAS servers") {
		t.Errorf("merging another server = %v", err)
	}
	moved := &NFS{Server: "nas", Options: "soft", Mounts: map[string]Mount{"/mnt/nas/logs": {Export: "/export/other"}}}
	if _, err := b.Merge(moved); err == nil || !strings.Contains(err.Error(), "different shares at /mnt/nas/logs") {
		t.Errorf("merging another export = %v", err)
	}

	for refs, want := range map[*NAS]string{nas: "nas has no share media", nil: "share media: the lab sets no nas"} {
		if err := refs.Check([]Ref{{Share: "media"}}); err == nil || err.Error() != want {
			t.Errorf("Check = %v, want %q", err, want)
		}
	}
}
