package compile

import (
	"reflect"
	"strings"
	"testing"

	"github.com/pdeslaur/hl/bundle"
	"github.com/pdeslaur/hl/internal/spec"
	"github.com/pdeslaur/hl/modules"
	"github.com/pdeslaur/hl/modules/backup/restic"
	"github.com/pdeslaur/hl/modules/network/netplan"
	"github.com/pdeslaur/hl/modules/network/networkmanager"
	"github.com/pdeslaur/hl/modules/service/netns"
	"github.com/pdeslaur/hl/modules/service/podman"
	"github.com/pdeslaur/hl/modules/storage/nfs"
	"github.com/pdeslaur/hl/modules/workloadidentity/spire"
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
	lab := &spire.Lab{TrustDomain: "example.com"}
	agent := &spire.Agent{Lab: *lab}
	x509pop := spec.Host{}
	x509pop.Identity.X509Pop = &struct {
		Certificate string `json:"certificate"`
	}{"CERT"}
	asking := func(option string) []modules.HostModule {
		return []modules.HostModule{{Name: "plain", Module: &plain{option}}}
	}
	netconfig := func(n string) spec.Host {
		return spec.Host{Platform: bundle.Platform{NetConfig: n}}
	}
	nas := &nfs.NAS{Server: "nas", Options: "soft", Shares: map[string]nfs.Share{
		"backups": {Export: "/export/backups"},
		"media":   {Export: "/export/media", Options: "hard"},
	}}
	mounts := map[string]nfs.Mount{
		"/mnt/nas/backups": {Description: "NAS backups share", Export: "/export/backups"},
		"/mnt/nas/media":   {Description: "NAS media share", Export: "/export/media", Options: "hard"},
	}
	sharing := func(shares ...string) modules.Needs { return modules.Needs{Shares: shares} }

	for _, tc := range []struct {
		name    string
		reqs    []request
		host    spec.Host
		lab     *spire.Lab
		nas     *nfs.NAS
		want    []instance
		wantErr string
	}{{
		name: "nothing asked",
	}, {
		name: "a shim alone",
		host: spec.Host{Link: "eth0", Shims: []string{"lan"}},
		want: []instance{{"netns", &netns.Netns{Shims: []string{"eth0"}}}},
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
	}, {
		name: "VLANs merge, by id, through netplan",
		reqs: []request{
			{"a", modules.Needs{VLANs: []modules.VLAN{{ID: 60}}}},
			{"b", modules.Needs{VLANs: []modules.VLAN{{ID: 10, MTU: 9000}}}},
			{"hosts.h.vlans", modules.Needs{VLANs: []modules.VLAN{{ID: 60}}}},
		},
		host: netconfig("netplan"),
		want: []instance{{"vlans", &netplan.Netplan{VLANs: []modules.VLAN{{ID: 10, MTU: 9000}, {ID: 60}}}}},
	}, {
		name: "VLANs through NetworkManager",
		reqs: []request{{"a", modules.Needs{VLANs: []modules.VLAN{{ID: 10}}}}},
		host: netconfig("networkmanager"),
		want: []instance{{"vlans", &networkmanager.NetworkManager{VLANs: []modules.VLAN{{ID: 10}}}}},
	}, {
		name: "VLANs disagree",
		reqs: []request{
			{"a", modules.Needs{VLANs: []modules.VLAN{{ID: 10}}}},
			{"b", modules.Needs{VLANs: []modules.VLAN{{ID: 10, MTU: 9000}}}},
		},
		host:    netconfig("netplan"),
		wantErr: "a and b ask for different VLAN 10 interfaces: MTU 0 and 9000",
	}, {
		name:    "a VLAN on a platform leaving the network alone",
		reqs:    []request{{"a", modules.Needs{VLANs: []modules.VLAN{{ID: 10}}}}},
		wantErr: "a asks for VLAN 10, but the platform sets no netconfig to add it with",
	}, {
		name: "SPIFFE IDs through the host's agent, among requested modules",
		reqs: []request{
			{"a", modules.Needs{SPIFFE: true, Modules: backup(nil)}},
			{"hosts.h.modules.journal", modules.Needs{SPIFFE: true}},
		},
		lab:  lab,
		want: []instance{{"restic", &restic.Restic{}}, {"spire", agent}},
	}, {
		name:    "a SPIFFE ID in a lab without identity",
		reqs:    []request{{"a", modules.Needs{}}, {"b", modules.Needs{SPIFFE: true}}},
		wantErr: "b uses a SPIFFE ID, but the lab sets no identity",
	}, {
		name: "the agent of a host attesting with x509pop",
		reqs: []request{{"a", modules.Needs{SPIFFE: true}}},
		host: x509pop,
		lab:  lab,
		want: []instance{{"spire", &spire.Agent{Lab: *lab, X509Pop: "CERT"}}},
	}, {
		name: "NAS shares merge, mounted with the lab's options",
		reqs: []request{{"a", sharing("media", "backups")}, {"b", sharing("media")}},
		nas:  nas,
		want: []instance{{"nas", &nfs.NFS{Server: "nas", Options: "soft", Mounts: mounts}}},
	}, {
		name: "NAS shares mounted as the host says",
		reqs: []request{{"a", sharing("media", "backups")}},
		host: spec.Host{NAS: nfs.Host{Options: "soft,nolock", Tmpfs: "/mnt"}},
		nas:  nas,
		want: []instance{{"nas", &nfs.NFS{Server: "nas", Options: "soft,nolock", Tmpfs: "/mnt", Mounts: mounts}}},
	}, {
		name: "each share names the pods mounting it, once each, sorted",
		reqs: []request{
			{"b", modules.Needs{Shares: []string{"media", "backups"}, Pods: []modules.SharePod{{Share: "media", Service: "b"}}}},
			{"a", modules.Needs{Shares: []string{"media"}, Pods: []modules.SharePod{{Share: "media", Service: "a"}, {Share: "media", Service: "a"}}}},
		},
		nas: nas,
		want: []instance{{"nas", &nfs.NFS{Server: "nas", Options: "soft", Mounts: map[string]nfs.Mount{
			"/mnt/nas/backups": mounts["/mnt/nas/backups"],
			"/mnt/nas/media":   {Description: "NAS media share", Export: "/export/media", Options: "hard", Pods: []string{"a", "b"}},
		}}}},
	}, {
		name:    "a share the NAS doesn't export",
		reqs:    []request{{"a", sharing("backups")}, {"b", sharing("logs")}},
		nas:     nas,
		wantErr: "b uses NAS share logs, which the lab's nas doesn't export",
	}, {
		name:    "a share in a lab without a NAS",
		reqs:    []request{{"a", sharing("backups")}},
		wantErr: "a uses NAS share backups, but the lab sets no nas",
	}} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := provide(tc.reqs, tc.host, tc.lab, tc.nas)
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
