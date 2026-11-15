// Package lab is a made-up homelab the tests compile: a JetKVM and two
// Raspberry Pis running services that, together, use every module and
// service option hl has.
package lab

import (
	"github.com/pdeslaur/home-infra/hl/bastions/oci"
	"github.com/pdeslaur/home-infra/hl/schema"
	"github.com/pdeslaur/home-infra/hl/modules/cockpit"
	"github.com/pdeslaur/home-infra/hl/modules/forwarder"
	"github.com/pdeslaur/home-infra/hl/modules/jetkvm"
	"github.com/pdeslaur/home-infra/hl/modules/lego"
	"github.com/pdeslaur/home-infra/hl/modules/netns"
	"github.com/pdeslaur/home-infra/hl/modules/netplan"
	"github.com/pdeslaur/home-infra/hl/modules/nfs"
	"github.com/pdeslaur/home-infra/hl/modules/restic"
	"github.com/pdeslaur/home-infra/hl/modules/spire"
)

hosts: [Name=string]: schema.#Host & {
	cert: domains: *["\(Name).example.com"] | [...=~"\\.example\\.com$"]
}

hosts: kvm01: {
	platform: schema.#JetKVM
	ssh: {host: "kvm01.example.com", user: "root"}
	modules: {
		"lego": lego.#Lego & {
			domains: hosts.kvm01.cert.domains
			email:   _acme.email
			dns01proxy: _acme.dns01proxy & {user: "kvm01"}
			release:    _legoARMv7
			deployHook: modules.tls.hook
		}
		tls:       jetkvm.#TLS
		blockHTTP: jetkvm.#BlockHTTP
	}
}

// pi01 has every host module; pi02 only its certificate and the services'
// networking.
for name in ["pi01", "pi02"] {
	hosts: (name): {
		platform: schema.#RaspberryPi
		ssh: host: "\(name).example.com"
		modules: {
			vlans: netplan.#Netplan & {
				vlans: [for n in networks if n.vlan != _|_ {
					id:   n.vlan
					link: n.link
					if n.mtu != _|_ {mtu: n.mtu}
				}]
			}
			// The untagged networks' link: the host reaches their services through
			// the shim.
			dhclient: netns.#Netns & {shims: ["eth0"]}
			"lego": lego.#Lego & {
				home:    "/var/lib/lego"
				domains: hosts[name].cert.domains
				email:   _acme.email
				dns01proxy: _acme.dns01proxy & {user: name}
				release:    _legoARM64
				deployHook: modules.tls.hook
			}
			tls: cockpit.#TLS & {domain: hosts[name].cert.domains[0]}
		}
	}
}

hosts: pi01: {
	modules: {
		nas: nfs.#NFS & {
			server: "nas.example.com"
			mounts: {
				"/mnt/nas/backups": {description: "NAS backups share", export: "/export/backups"}
				"/mnt/nas/media": {description: "NAS media share", export: "/export/media"}
			}
		}
		backup: restic.#Restic & {
			report: {
				url: "https://status.example.com"
				token: op: "Status/BACKUP_TOKEN"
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
			x509pop: {
				certificate: "-----BEGIN CERTIFICATE-----\npi01\n-----END CERTIFICATE-----\n"
				key: op: "SPIRE/PI01_X509POP_KEY"
			}
		}
	}
	services: ["dns01proxy", "site", "media"]
}

hosts: pi02: {
	// A certificate with more than one domain.
	cert: domains: ["pi02.example.com", "cockpit.example.com"]
	// Backups reporting nowhere.
	modules: backup: restic.#Restic
	services: ["exitnode", "spire-server"]
}

// A cloud instance with no public SSH, reached through its provider's bastion,
// forwarding HTTPS to a peer over WireGuard.
hosts: vps01: {
	platform: schema.#VPS
	ssh: {
		host: "10.0.1.10"
		user: "ubuntu"
		bastion: oci.#Bastion & {
			id:     "ocid1.bastion.oc1.phx.example"
			region: "us-phoenix-1"
		}
	}
	modules: "forwarder": forwarder.#Forwarder & {
		address: {ipv4: "10.99.0.1", ipv6: "fd00:99::1"}
		peers: media: {
			publicKey: "mQ0Y3S8B1x2c3d4e5f6g7h8i9j0k1l2m3n4o5p6q7rs="
			ipv4:      "10.99.7.211"
			ipv6:      "fd00:99::7d3"
		}
		ports: tcp: "443": "media"
		sshFrom: ["10.0.1.0/24"]
	}
}
