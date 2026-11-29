// Package lab is a made-up homelab the tests compile: a JetKVM and two
// Raspberry Pis running services that, together, use every module and
// service option hl has.
package lab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/bastions/oci"
	"github.com/pdeslaur/hl/schema"
	"github.com/pdeslaur/hl/modules/chrony"
	"github.com/pdeslaur/hl/modules/cockpit"
	"github.com/pdeslaur/hl/modules/forwarder"
	"github.com/pdeslaur/hl/modules/jetkvm"
	"github.com/pdeslaur/hl/modules/journal"
	"github.com/pdeslaur/hl/modules/lego"
	"github.com/pdeslaur/hl/modules/netns"
	"github.com/pdeslaur/hl/modules/netplan"
	"github.com/pdeslaur/hl/modules/networkmanager"
	"github.com/pdeslaur/hl/modules/nfs"
	"github.com/pdeslaur/hl/modules/restic"
	"github.com/pdeslaur/hl/modules/spire"
	"github.com/pdeslaur/hl/modules/sshd"
)

// The lab's hosts, networks and services, with hl's fleet-wide checks.
hl.#Lab

// The mTLS tunnels from a mirror; the other sidecars from hl's defaults.
sidecars: ghostunnel: "mirror.example.com/ghostunnel:latest"

hosts: [Name=string]: schema.#Host & {
	cert: domains: *["\(Name).example.com"] | [...=~"\\.example\\.com$"]
}

hosts: console: {
	platform: schema.#JetKVM
	ssh: {host: "console.example.com", user: "root"}
	modules: {
		"lego": lego.#Lego & {
			domains: hosts.console.cert.domains
			email:   _acme.email
			dns01proxy: _acme.dns01proxy & {user: "console"}
			release:    _legoARMv7
			deployHook: modules.tls.hook
		}
		tls:       jetkvm.#TLS
		blockHTTP: jetkvm.#BlockHTTP
	}
}

// pi01 has every host module; pi02, on MicroOS, its certificate and the
// services' networking, without a shim: none of its services is on its
// untagged network.
for name in ["pi01", "pi02"] {
	hosts: (name): {
		ssh: host: "\(name).example.com"
		modules: {
			"lego": lego.#Lego & {
				home:    "/var/lib/lego"
				domains: hosts[name].cert.domains
				email:   _acme.email
				dns01proxy: _acme.dns01proxy & {user: name}
				release:    _legoARM64
				deployHook: modules.tls.hook
			}
			tls: cockpit.#TLS & {domain: hosts[name].cert.domains[0]}
			// chrony's config at Ubuntu's path on pi01, openSUSE's on pi02.
			time: chrony.#Chrony & {servers: ["time.example.com"]}
			// sshd at Ubuntu's unit name on pi01, openSUSE's on pi02.
			ssh: sshd.#SSHD
		}
	}
}

hosts: pi01: {
	platform: schema.#RaspberryPi
	modules: {
		vlans: netplan.#Netplan & {
			vlans: [for n in networks if n.macvlan.vlan != _|_ {
				id: n.macvlan.vlan
				if n.macvlan.mtu != _|_ {mtu: n.macvlan.mtu}
			}]
		}
		// The untagged networks' link: the host reaches their services through
		// the shim.
		dhclient: netns.#Netns & {shims: ["eth0"]}
		nas: nfs.#NFS & {
			server: "nas.example.com"
			mounts: {
				"/mnt/nas/backups": {description: "NAS backups share", export: "/export/backups"}
				// Its writer waits out the NAS instead of failing.
				"/mnt/nas/media": {description: "NAS media share", export: "/export/media", options: "hard,_netdev"}
			}
		}
		backup: restic.#Restic & {
			report: {
				url: "https://status.example.com"
				token: op: "op://Lab/Secrets/Status/BACKUP_TOKEN"
			}
		}
		"spire": spire.#Agent & {
			release: {
				url:     "https://example.com/spire-linux-arm64.tar.gz"
				sha256:  "3333333333333333333333333333333333333333333333333333333333333333"
				extract: "spire/bin/spire-agent"
			}
			trustDomain: "example.com"
			server: address: "spire-server.example.com"
			trustBundleURL: "https://oidc.example.com/keys"
			tpmDevID: {
				certificate: _devid.pi01
				public:      '\x00\x23\x00\x0b\x00\x04\x00\x72\x01'
				private:     '\x00\x20\xca\xfe'
			}
		}
		// Its journal goes to the site's events API, which takes it as pi01's.
		"journal": journal.#Upload & {url: "https://www.example.org:9445/api/events"}
	}
}

hosts: pi02: {
	platform: schema.#MicroOS & {arch: "arm64"}
	// systemd's name for a Pi's ethernet, from its device tree.
	link: "end0"
	// A certificate with more than one domain.
	cert: domains: ["pi02.example.com", "cockpit.example.com"]
	modules: {
		vlans: networkmanager.#NetworkManager & {
			vlans: [for n in networks if n.macvlan.vlan != _|_ {
				id: n.macvlan.vlan
				if n.macvlan.mtu != _|_ {mtu: n.macvlan.mtu}
			}]
		}
		// SELinux, not AppArmor, confines dhclient and the namespaces' tools.
		dhclient: netns.#Netns & {apparmor: false, selinux: true}
		// Under MicroOS's read-only /mnt.
		nas: nfs.#NFS & {
			server: "nas.example.com"
			tmpfs:  "/mnt"
			mounts: "/mnt/nas/backups": {description: "NAS backups share", export: "/export/backups"}
		}
		// Backups reporting nowhere.
		backup: restic.#Restic
		// Attesting with a DevID in the TPM.
		"spire": spire.#Agent & {
			release: {
				url:     "https://example.com/spire-linux-arm64.tar.gz"
				sha256:  "3333333333333333333333333333333333333333333333333333333333333333"
				extract: "spire/bin/spire-agent"
			}
			trustDomain: "example.com"
			server: address: "spire-server.example.com"
			trustBundleURL: "https://oidc.example.com/keys"
			tpmDevID: {
				certificate: _devid.pi02
				public:      '\x00\x23\x00\x0b\x00\x04\x00\x72'
				private:     '\x00\x20\xde\xad\xbe\xef'
			}
		}
		// SELinux confines journal-upload to journal-remote's port, so the
		// site's is labeled as one.
		"journal": journal.#Upload & {url: "https://www.example.org:9446/api/events", selinux: true}
	}
}

// A cloud instance with no public SSH, reached through its provider's bastion,
// forwarding HTTPS to a peer over WireGuard.
hosts: relay: {
	platform: schema.#VPS
	ssh: {
		host: "10.20.0.10"
		user: "ubuntu"
		bastion: oci.#Bastion & {
			id:     "ocid1.bastion.oc1.iad.example"
			region: "us-ashburn-1"
		}
	}
	modules: "forwarder": forwarder.#Forwarder & {
		publicKey: "WIAVJVKsQ2xTzD4BA0K1GtBOFMGkdktNDCVfRHh4mx0="
		endpoint:  "203.0.113.10"
		ports: tcp: "443": "media"
		address: _wireguard.forwarder
		peers: {for _, svc in ports.tcp {(svc): _wireguard.peer[svc]}}
		sshFrom: ["10.20.0.0/24"]
		// Viewers are in these countries alone.
		allowCountries: ["ca", "us"]
	}
}
