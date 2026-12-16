// Package lab is a made-up homelab the tests compile: a JetKVM and two
// Raspberry Pis running services that, together, use every module and
// service option hl has.
package lab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/bastions/oci"
	"github.com/pdeslaur/hl/schema"
	"github.com/pdeslaur/hl/modules/time/chrony"
	"github.com/pdeslaur/hl/modules/edge/wireguard"
	"github.com/pdeslaur/hl/modules/devices/jetkvm"
	"github.com/pdeslaur/hl/modules/logs/journal"
	"github.com/pdeslaur/hl/modules/certs/lego"
	"github.com/pdeslaur/hl/modules/ssh/sshd"
	"github.com/pdeslaur/hl/modules/watchdog/systemd"
)

// The lab's hosts, networks and services, with hl's fleet-wide checks.
hl.#Lab

hosts: [Name=string]: schema.#Host & {
	// A host's certificate names it, in the lab's domain.
	modules: lego?: domains: *["\(Name).example.com"] | [...=~"\\.example\\.com$"]
}

hosts: console: {
	platform: schema.#JetKVM
	ssh: {host: "console.example.com", user: "root"}
	modules: {
		"lego": lego.#Lego & {
			email:   _acme.email
			dns: (#dns01proxy & {user: "console"}).dns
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
				email:   _acme.email
				dns: (#dns01proxy & {user: name}).dns
				release: _legoARM64
			}
			// chrony's config at Ubuntu's path on pi01, openSUSE's on pi02.
			time: chrony.#Chrony & {servers: ["time.example.com"]}
			// sshd at Ubuntu's unit name on pi01, openSUSE's on pi02.
			ssh: sshd.#SSHD
			watchdog: systemd.#Watchdog
		}
	}
}

hosts: pi01: {
	platform: schema.#Ubuntu & {arch: "arm64"}
	// Reaches its own services on the LAN through a shim, which its link can't.
	shims: ["lan"]
	// A VLAN interface beyond its services', ready for the SPIRE server.
	vlans: ["identity"]
	// Its SPIRE agent attests with the DevID in its TPM that hl host devid
	// made, read from spire/devid/pi01.*. It is being replaced, as after its
	// TPM was cleared: spire/devid/pi01.next.pem repeats its services'
	// entries for both of its agent's IDs until it attests with the new one.
	modules: {
		// Its journal goes to the site's events API, which takes it as pi01's.
		"journal": journal.#Upload & {url: "https://www.example.org:9445/api/events"}
	}
}

hosts: pi02: {
	platform: schema.#MicroOS & {arch: "arm64"}
	// Its NAS shares under MicroOS's read-only /mnt, without locking.
	nas: {
		tmpfs:   "/mnt"
		options: "soft,timeo=30,_netdev,nolock"
	}
	// systemd's name for a Pi's ethernet, from its device tree.
	link: "end0"
	// A VLAN interface beyond its services', ready for the media service.
	vlans: ["vpn"]
	// A DevID set in the spec, rather than read from spire/devid.
	identity: devid: {
		certificate: _devid.pi02
		public:      '\x00\x23\x00\x0b\x00\x04\x00\x72'
		private:     '\x00\x20\xde\xad\xbe\xef'
	}
	modules: {
		// A certificate with more than one domain.
		lego: domains: ["pi02.example.com", "console.example.com"]
		// SELinux confines journal-upload to journal-remote's port, so the
		// site's is labeled as one.
		"journal": journal.#Upload & {url: "https://www.example.org:9446/api/events"}
		// OpenSSH 10.6 on MicroOS, offering its ML-DSA host key first.
		ssh: mldsaHostKey: true
		ssh: allowUsers: ["admin"]
	}
}

// A cloud instance with no public SSH, reached through its provider's bastion,
// forwarding HTTPS to a peer over WireGuard.
hosts: relay: {
	platform: schema.#Ubuntu & {arch: "arm64"}
	ssh: {
		host: "10.20.0.10"
		user: "ubuntu"
		bastion: oci.#Bastion & {
			id:     "ocid1.bastion.oc1.iad.example"
			region: "us-ashburn-1"
		}
	}
	modules: "forwarder": wireguard.#Forwarder & {
		endpoint: "203.0.113.10"
		ports: tcp: "443": "media"
		sshFrom: ["10.20.0.0/24"]
		// Viewers are in these countries alone.
		allowCountries: ["ca", "us"]
	}
	// Its journal goes to the site's events API too, as relay's.
	modules: "journal": journal.#Upload & {url: "https://www.example.org:9447/api/events"}
	// Without a TPM, its agent attests with a key on its disk and the
	// certificate it signed, spire/devid/relay.pem.
	identity: attest: "x509pop"
}
