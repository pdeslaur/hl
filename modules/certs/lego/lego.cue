package lego

import (
	"github.com/pdeslaur/hl/modules/certs"
	"github.com/pdeslaur/hl/schema"
)

// #Lego obtains a certificate from Let's Encrypt with a DNS-01 challenge
// solved through dns, and renews it daily, from a BusyBox init script or a
// systemd timer. Its home, domains, email, deployHook and dns.resolvers go
// into scripts run as root and systemd units, so they are limited to
// characters neither interprets, here and in lego.go's validate.
//
// On a systemd host, the renewal is stopped if it takes more than an hour, plus
// dns.propagationDelay for each domain. Without a deployHook, it runs as its
// own user in a sandbox: it writes only to home's data folder, and can't read
// /home, /root or what only root may. That holds for a program lego's exec
// provider runs, and for a credentials file dns.generic.env names, too. With a
// deployHook, it runs as root, unconfined.
#Lego: {
	module: "certs.lego"
	// Folder of this instance alone. It becomes private to root and the
	// renewal's user: don't share it with anything other users need to reach.
	// On a systemd host without a deployHook, hl check refuses one under
	// /home, /root, /run/user, /tmp or /var/tmp, which the sandbox hides.
	home: *"/userdata/lego" | #Path
	// Init script running the renewal loop, on a BusyBox init host.
	initScript: *"S99lego-renew" | =~"^S[0-9][0-9][a-z0-9-]+$"
	// Name of the systemd service and timer renewing it, on a systemd host, and
	// of the user it runs as without a deployHook: hl check then refuses one
	// that doesn't start with a letter or is longer than 32 characters.
	unit: *"lego-renew" | =~"^[a-z0-9-]+$"
	// That user and its group's id, below the services' uids. A second instance
	// on a host needs its own, as it does its own home and unit.
	uid: *1992 | int & >=1000 & <2000
	// Lowercase names, or wildcards such as *.example.com.
	domains: [#Domain, ...#Domain]
	email: =~"^[A-Za-z0-9_][A-Za-z0-9._%+-]*@[A-Za-z0-9][A-Za-z0-9.-]*$"
	// The DNS provider answering the challenges, as a service's https proxy
	// takes it: cloudflare, or generic, a provider by lego's name for it,
	// configured by its environment alone, such as httpreq reaching a
	// DNS-01 proxy. resolvers are the nameservers lego checks the record
	// with, and propagationDelay how long it waits before the CA looks.
	// hl check refuses cloudflareSTS, which lego can't act through yet,
	// propagationTimeout, and generic.options: lego configures a provider
	// by its environment alone.
	dns: certs.#ACMEDNS

	// The lego release for the host's architecture.
	release: schema.#Artifact
	// Script lego runs after issuing a certificate. On a systemd host, setting
	// it runs the whole renewal as root, without the sandbox.
	deployHook?: #Path
}

// #Path is an absolute path spelled one way only: without . or .. segments,
// or a doubled or trailing slash.
#Path: =~"^(/[A-Za-z0-9._-]+)+$" & !~"(^|/)\\.\\.?(/|$)"

// #Domain is a lowercase domain name, or a wildcard.
#Domain: =~"^(\\*\\.)?[a-z0-9]([a-z0-9-]*[a-z0-9])?(\\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$"

// #Instances lists the hosts' lego instances, for a lab building what they
// reach from them, such as a DNS-01 proxy's accounts, each limited to its
// instance's domains: (lego.#Instances & {"hosts": hosts}).out.
#Instances: {
	hosts: [string]: {modules: [string]: {...}, ...}
	out: [for h, host in hosts for n, m in host.modules if m.module == "certs.lego" {
		host:    h
		name:    n
		domains: m.domains
		dns:     m.dns
	}]
}
