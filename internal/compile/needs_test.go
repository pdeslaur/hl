package compile

import (
	"encoding/json"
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

func rawJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	if v == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestProvide(t *testing.T) {
	report := &restic.Report{URL: "https://status.example.com", Token: modules.Secret{Op: "op://v/i/token"}}
	other := &restic.Report{URL: "https://status.example.org", Token: modules.Secret{Op: "op://v/i/token"}}
	backup := func(r *restic.Report) []modules.HostModule {
		return []modules.HostModule{{Name: "restic", Module: &restic.Restic{Report: r}}}
	}
	lab := &spire.Lab{TrustDomain: "example.com"}
	agent := &spire.Agent{Lab: *lab}
	running := func(version string) *spire.Lab { return &spire.Lab{TrustDomain: "example.com", Version: version} }
	delegate := func(workload string, gid int) modules.Needs {
		return modules.Needs{SPIFFE: true, SPIFFEDelegates: []modules.SPIFFEDelegate{{Workload: workload, GID: gid}}}
	}
	x509pop := spec.Host{Identity: json.RawMessage(`{"x509pop":{"certificate":"CERT"}}`)}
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
	req := func(from string, needs modules.Needs) modules.CapabilityRequest {
		return modules.CapabilityRequest{From: from, Needs: needs}
	}

	for _, tc := range []struct {
		name    string
		reqs    []modules.CapabilityRequest
		host    spec.Host
		lab     *spire.Lab
		nas     *nfs.NAS
		want    []modules.HostModule
		wantErr string
	}{{
		name: "nothing asked",
	}, {
		name: "a shim alone",
		host: spec.Host{Link: "eth0", Shims: []string{"lan"}},
		want: []modules.HostModule{{Name: "netns", Module: &netns.Netns{Shims: []string{"eth0"}}}},
	}, {
		name: "podman, macvlans and backups merge",
		reqs: []modules.CapabilityRequest{
			req("a", modules.Needs{Podman: true, Macvlan: true, Modules: backup(report)}),
			req("b", modules.Needs{Podman: true, Modules: backup(nil)}),
			req("c", modules.Needs{Podman: true, Macvlan: true, Modules: backup(report)}),
		},
		want: []modules.HostModule{
			{Name: "podman", Module: &podman.Podman{}},
			{Name: "netns", Module: &netns.Netns{}},
			{Name: "restic", Module: &restic.Restic{Report: report}},
		},
	}, {
		name: "podman alone, on podman's default network",
		reqs: []modules.CapabilityRequest{req("a", modules.Needs{Podman: true})},
		want: []modules.HostModule{{Name: "podman", Module: &podman.Podman{}}},
	}, {
		name: "backups reporting nowhere",
		reqs: []modules.CapabilityRequest{req("a", modules.Needs{Modules: backup(nil)})},
		want: []modules.HostModule{{Name: "restic", Module: &restic.Restic{}}},
	}, {
		name: "a backup reporting nowhere leaves it to a later one",
		reqs: []modules.CapabilityRequest{req("a", modules.Needs{Modules: backup(nil)}), req("b", modules.Needs{Modules: backup(report)})},
		want: []modules.HostModule{{Name: "restic", Module: &restic.Restic{Report: report}}},
	}, {
		name: "reports disagree",
		reqs: []modules.CapabilityRequest{
			req("a", modules.Needs{Modules: backup(report)}),
			req("b", modules.Needs{Modules: backup(nil)}),
			req("c", modules.Needs{Modules: backup(other)}),
		},
		wantErr: "a and c ask for different restic modules: they report their backups to different places",
	}, {
		name: "equal requests for a module that doesn't merge",
		reqs: []modules.CapabilityRequest{req("a", modules.Needs{Modules: asking("x")}), req("b", modules.Needs{Modules: asking("x")})},
		want: []modules.HostModule{{Name: "plain", Module: &plain{"x"}}},
	}, {
		name:    "different requests for a module that doesn't merge",
		reqs:    []modules.CapabilityRequest{req("a", modules.Needs{Modules: asking("x")}), req("b", modules.Needs{Modules: asking("y")})},
		wantErr: "a and b ask for different plain modules",
	}, {
		name: "requested modules render in the order of their names",
		reqs: []modules.CapabilityRequest{req("a", modules.Needs{Modules: append(backup(nil), asking("x")...)})},
		want: []modules.HostModule{{Name: "plain", Module: &plain{"x"}}, {Name: "restic", Module: &restic.Restic{}}},
	}, {
		name: "VLANs merge, by id, through netplan",
		reqs: []modules.CapabilityRequest{
			req("a", modules.Needs{VLANs: []modules.VLAN{{ID: 60}}}),
			req("b", modules.Needs{VLANs: []modules.VLAN{{ID: 10, MTU: 9000}}}),
			req("hosts.h.vlans", modules.Needs{VLANs: []modules.VLAN{{ID: 60}}}),
		},
		host: netconfig("netplan"),
		want: []modules.HostModule{{Name: "vlans", Module: &netplan.Netplan{VLANs: []modules.VLAN{{ID: 10, MTU: 9000}, {ID: 60}}}}},
	}, {
		name: "VLANs through NetworkManager",
		reqs: []modules.CapabilityRequest{req("a", modules.Needs{VLANs: []modules.VLAN{{ID: 10}}})},
		host: netconfig("networkmanager"),
		want: []modules.HostModule{{Name: "vlans", Module: &networkmanager.NetworkManager{VLANs: []modules.VLAN{{ID: 10}}}}},
	}, {
		name: "VLANs disagree",
		reqs: []modules.CapabilityRequest{
			req("a", modules.Needs{VLANs: []modules.VLAN{{ID: 10}}}),
			req("b", modules.Needs{VLANs: []modules.VLAN{{ID: 10, MTU: 9000}}}),
		},
		host:    netconfig("netplan"),
		wantErr: "a and b ask for different VLAN 10 interfaces: MTU 0 and 9000",
	}, {
		name:    "a VLAN on a platform leaving the network alone",
		reqs:    []modules.CapabilityRequest{req("a", modules.Needs{VLANs: []modules.VLAN{{ID: 10}}})},
		wantErr: "a asks for VLAN 10, but the platform sets no netconfig to add it with",
	}, {
		name: "SPIFFE IDs through the host's agent, among requested modules",
		reqs: []modules.CapabilityRequest{
			req("a", modules.Needs{SPIFFE: true, Modules: backup(nil)}),
			req("hosts.h.modules.journal", modules.Needs{SPIFFE: true}),
		},
		lab:  lab,
		want: []modules.HostModule{{Name: "restic", Module: &restic.Restic{}}, {Name: "spire", Module: agent}},
	}, {
		name:    "a SPIFFE ID in a lab without identity",
		reqs:    []modules.CapabilityRequest{req("a", modules.Needs{}), req("b", modules.Needs{SPIFFE: true})},
		wantErr: "b uses a SPIFFE ID, but the lab sets no identity",
	}, {
		name: "the agent of a host attesting with x509pop",
		reqs: []modules.CapabilityRequest{req("a", modules.Needs{SPIFFE: true})},
		host: x509pop,
		lab:  lab,
		want: []modules.HostModule{{Name: "spire", Module: &spire.Agent{Lab: *lab, X509Pop: "CERT"}}},
	}, {
		name: "a delegate that isn't the first to ask for the agent, asked for twice",
		reqs: []modules.CapabilityRequest{req("a", modules.Needs{SPIFFE: true}), req("b", delegate("broker", 1500)), req("c", delegate("broker", 1500))},
		lab:  running("1.15.2"),
		want: []modules.HostModule{{Name: "spire", Module: &spire.Agent{Lab: *running("1.15.2"), Delegate: &modules.SPIFFEDelegate{Workload: "broker", GID: 1500}}}},
	}, {
		name: "a delegate alone brings the agent",
		reqs: []modules.CapabilityRequest{req("a", modules.Needs{SPIFFEDelegates: []modules.SPIFFEDelegate{{Workload: "broker", GID: 1500}}})},
		lab:  running("1.16.0"),
		want: []modules.HostModule{{Name: "spire", Module: &spire.Agent{Lab: *running("1.16.0"), Delegate: &modules.SPIFFEDelegate{Workload: "broker", GID: 1500}}}},
	}, {
		name:    "two delegates",
		reqs:    []modules.CapabilityRequest{req("a", delegate("broker", 1500)), req("b", delegate("other", 1501))},
		lab:     running("1.16.0"),
		wantErr: "a and b ask for different SPIRE delegates",
	}, {
		name:    "a delegate with SPIRE just too old",
		reqs:    []modules.CapabilityRequest{req("a", modules.Needs{SPIFFE: true}), req("b", delegate("broker", 1500))},
		lab:     running("1.15.1"),
		wantErr: "b asks for a SPIRE delegate, which needs SPIRE 1.15.2 or later: identity.version is 1.15.1",
	}, {
		name:    "a delegate with SPIRE too old, by number",
		reqs:    []modules.CapabilityRequest{req("a", delegate("broker", 1500))},
		lab:     running("1.9.0"),
		wantErr: "identity.version is 1.9.0",
	}, {
		name:    "a delegate whose workload makes no SPIFFE ID",
		reqs:    []modules.CapabilityRequest{req("a", delegate("bro ker", 1500))},
		lab:     running("1.16.0"),
		wantErr: "a asks for a SPIRE delegate with an invalid workload",
	}, {
		name:    "a delegate without a group",
		reqs:    []modules.CapabilityRequest{req("a", delegate("broker", 0))},
		lab:     running("1.16.0"),
		wantErr: "a asks for a SPIRE delegate with group 0",
	}, {
		name: "NAS shares merge, mounted with the lab's options",
		reqs: []modules.CapabilityRequest{req("a", sharing("media", "backups")), req("b", sharing("media"))},
		nas:  nas,
		want: []modules.HostModule{{Name: "nas", Module: &nfs.NFS{Server: "nas", Options: "soft", Mounts: mounts}}},
	}, {
		name: "NAS shares mounted as the host says",
		reqs: []modules.CapabilityRequest{req("a", sharing("media", "backups"))},
		host: spec.Host{NAS: json.RawMessage(`{"options":"soft,nolock","tmpfs":"/mnt"}`)},
		nas:  nas,
		want: []modules.HostModule{{Name: "nas", Module: &nfs.NFS{Server: "nas", Options: "soft,nolock", Tmpfs: "/mnt", Mounts: mounts}}},
	}, {
		name: "each share names the pods mounting it, once each, sorted",
		reqs: []modules.CapabilityRequest{
			req("b", modules.Needs{Shares: []string{"media", "backups"}, Pods: []modules.SharePod{{Share: "media", Service: "b"}}}),
			req("a", modules.Needs{Shares: []string{"media"}, Pods: []modules.SharePod{{Share: "media", Service: "a"}, {Share: "media", Service: "a"}}}),
		},
		nas: nas,
		want: []modules.HostModule{{Name: "nas", Module: &nfs.NFS{Server: "nas", Options: "soft", Mounts: map[string]nfs.Mount{
			"/mnt/nas/backups": mounts["/mnt/nas/backups"],
			"/mnt/nas/media":   {Description: "NAS media share", Export: "/export/media", Options: "hard", Pods: []string{"a", "b"}},
		}}}},
	}, {
		name:    "a share the NAS doesn't export",
		reqs:    []modules.CapabilityRequest{req("a", sharing("backups")), req("b", sharing("logs"))},
		nas:     nas,
		wantErr: "b uses NAS share logs, which the lab's nas doesn't export",
	}, {
		name:    "a share in a lab without a NAS",
		reqs:    []modules.CapabilityRequest{req("a", sharing("backups"))},
		wantErr: "a uses NAS share backups, but the lab sets no nas",
	}} {
		t.Run(tc.name, func(t *testing.T) {
			hs := modules.HostSpec{
				Platform: tc.host.Platform, Link: tc.host.Link,
				Shims: tc.host.Shims,
				Lab: map[string]json.RawMessage{
					"nas":      rawJSON(t, tc.nas),
					"identity": rawJSON(t, tc.lab),
				},
				HostConfig: map[string]json.RawMessage{
					"nas":      tc.host.NAS,
					"identity": tc.host.Identity,
				},
			}
			got, err := modules.Provide(hs, tc.reqs)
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
