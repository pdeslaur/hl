// Package lab is a made-up homelab the tests compile: a JetKVM and two
// Raspberry Pis running services that, together, use every module and
// service option hl has.
package lab

import (
	"github.com/pdeslaur/home-infra/hl/schema"
	"github.com/pdeslaur/home-infra/hl/modules/cockpit"
	"github.com/pdeslaur/home-infra/hl/modules/jetkvm"
	"github.com/pdeslaur/home-infra/hl/modules/lego"
	"github.com/pdeslaur/home-infra/hl/modules/netns"
	"github.com/pdeslaur/home-infra/hl/modules/netplan"
	"github.com/pdeslaur/home-infra/hl/modules/nfs"
	"github.com/pdeslaur/home-infra/hl/modules/restic"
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
			dhclient: netns.#Netns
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
			repository: "/mnt/nas/backups"
			password: op: "RESTIC_PASSWORD"
			mount: "mnt-nas-backups.mount"
			// For every host backing up to the repository.
			prune: true
			report: {
				url: "https://status.example.com"
				token: op: "Status/BACKUP_TOKEN"
			}
		}
	}
	services: ["dns01proxy", "site", "media"]
}

hosts: pi02: {
	// A certificate with more than one domain.
	cert: domains: ["pi02.example.com", "cockpit.example.com"]
	// A local repository nobody prunes, its backups reporting nowhere.
	modules: backup: restic.#Restic & {
		repository: "/srv/restic"
		password: op: "RESTIC_PASSWORD"
	}
	services: ["exitnode"]
}
