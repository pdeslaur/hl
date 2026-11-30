package compile

import (
	"strings"
	"testing"

	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/backup/restic"
	"github.com/pdeslaur/hl/modules/service/netns"
)

func TestProvide(t *testing.T) {
	report := &modules.Report{URL: "https://status.example.com", Token: modules.Secret{Op: "op://v/i/token"}}
	other := &modules.Report{URL: "https://status.example.org", Token: modules.Secret{Op: "op://v/i/token"}}
	backup := func(r *modules.Report) *modules.Restic { return &modules.Restic{Report: r} }

	for _, tc := range []struct {
		name    string
		reqs    []request
		shims   []string
		want    []string // instance names
		netns   *netns.Netns
		restic  *restic.Restic
		wantErr string
	}{{
		name: "nothing asked",
	}, {
		name:  "a shim alone",
		shims: []string{"eth0"},
		want:  []string{"netns"},
		netns: &netns.Netns{Shims: []string{"eth0"}},
	}, {
		name: "podman, macvlans and backups merge",
		reqs: []request{
			{"a", modules.Needs{Podman: true, Macvlan: true, Restic: backup(report)}},
			{"b", modules.Needs{Podman: true, Restic: backup(nil)}},
			{"c", modules.Needs{Podman: true, Macvlan: true, Restic: backup(report)}},
		},
		want:   []string{"podman", "netns", "restic"},
		netns:  &netns.Netns{},
		restic: &restic.Restic{Report: report},
	}, {
		name: "podman alone, on podman's default network",
		reqs: []request{{"a", modules.Needs{Podman: true}}},
		want: []string{"podman"},
	}, {
		name:   "backups reporting nowhere",
		reqs:   []request{{"a", modules.Needs{Restic: backup(nil)}}},
		want:   []string{"restic"},
		restic: &restic.Restic{},
	}, {
		name: "reports disagree",
		reqs: []request{
			{"a", modules.Needs{Restic: backup(report)}},
			{"b", modules.Needs{Restic: backup(nil)}},
			{"c", modules.Needs{Restic: backup(other)}},
		},
		wantErr: "a and c report their backups to different places",
	}} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := provide(tc.reqs, tc.shims)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, in := range got {
				names = append(names, in.name)
				switch m := in.module.(type) {
				case *netns.Netns:
					if strings.Join(m.Shims, ",") != strings.Join(tc.netns.Shims, ",") {
						t.Errorf("netns shims = %v, want %v", m.Shims, tc.netns.Shims)
					}
				case *restic.Restic:
					if m.Report != tc.restic.Report {
						t.Errorf("restic report = %v, want %v", m.Report, tc.restic.Report)
					}
				}
			}
			if strings.Join(names, ",") != strings.Join(tc.want, ",") {
				t.Errorf("instances = %v, want %v", names, tc.want)
			}
		})
	}
}
