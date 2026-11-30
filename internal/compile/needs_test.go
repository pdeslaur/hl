package compile

import (
	"reflect"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/backup/restic"
	"github.com/pdeslaur/hl/modules/service/netns"
	"github.com/pdeslaur/hl/modules/service/podman"
)

// plain is a host module that doesn't merge: requests for it must be equal.
type plain struct{ Option string }

func (*plain) Render(modules.Host, *modules.Builder) error { return nil }

func TestProvide(t *testing.T) {
	report := &restic.Report{URL: "https://status.example.com", Token: modules.Secret{Op: "op://v/i/token"}}
	other := &restic.Report{URL: "https://status.example.org", Token: modules.Secret{Op: "op://v/i/token"}}
	backup := func(r *restic.Report) []modules.HostModule {
		return []modules.HostModule{{Name: "restic", Module: &restic.Restic{Report: r}}}
	}
	asking := func(option string) []modules.HostModule {
		return []modules.HostModule{{Name: "plain", Module: &plain{option}}}
	}

	for _, tc := range []struct {
		name    string
		reqs    []request
		shims   []string
		want    []instance
		wantErr string
	}{{
		name: "nothing asked",
	}, {
		name:  "a shim alone",
		shims: []string{"eth0"},
		want:  []instance{{"netns", &netns.Netns{Shims: []string{"eth0"}}}},
	}, {
		name: "podman, macvlans and backups merge",
		reqs: []request{
			{"a", modules.Needs{Podman: true, Macvlan: true, Modules: backup(report)}},
			{"b", modules.Needs{Podman: true, Modules: backup(nil)}},
			{"c", modules.Needs{Podman: true, Macvlan: true, Modules: backup(report)}},
		},
		want: []instance{{"podman", &podman.Podman{}}, {"netns", &netns.Netns{}}, {"restic", &restic.Restic{Report: report}}},
	}, {
		name: "podman alone, on podman's default network",
		reqs: []request{{"a", modules.Needs{Podman: true}}},
		want: []instance{{"podman", &podman.Podman{}}},
	}, {
		name: "backups reporting nowhere",
		reqs: []request{{"a", modules.Needs{Modules: backup(nil)}}},
		want: []instance{{"restic", &restic.Restic{}}},
	}, {
		name: "a backup reporting nowhere leaves it to a later one",
		reqs: []request{{"a", modules.Needs{Modules: backup(nil)}}, {"b", modules.Needs{Modules: backup(report)}}},
		want: []instance{{"restic", &restic.Restic{Report: report}}},
	}, {
		name: "reports disagree",
		reqs: []request{
			{"a", modules.Needs{Modules: backup(report)}},
			{"b", modules.Needs{Modules: backup(nil)}},
			{"c", modules.Needs{Modules: backup(other)}},
		},
		wantErr: "a and c ask for different restic modules: they report their backups to different places",
	}, {
		name: "equal requests for a module that doesn't merge",
		reqs: []request{{"a", modules.Needs{Modules: asking("x")}}, {"b", modules.Needs{Modules: asking("x")}}},
		want: []instance{{"plain", &plain{"x"}}},
	}, {
		name:    "different requests for a module that doesn't merge",
		reqs:    []request{{"a", modules.Needs{Modules: asking("x")}}, {"b", modules.Needs{Modules: asking("y")}}},
		wantErr: "a and b ask for different plain modules",
	}, {
		name: "requested modules render in the order of their names",
		reqs: []request{{"a", modules.Needs{Modules: append(backup(nil), asking("x")...)}}},
		want: []instance{{"plain", &plain{"x"}}, {"restic", &restic.Restic{}}},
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
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("instances:\n got %+v\nwant %+v", got, tc.want)
			}
		})
	}
}
