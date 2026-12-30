package lego

import (
	"github.com/pdeslaur/hl/modules/certs"
	"github.com/pdeslaur/hl/schema"
)

// #Lego obtains a certificate from Let's Encrypt with a DNS-01 challenge
// solved through dns, and renews it daily, from a BusyBox init script or a
// systemd timer.
#Lego: {
	module: "certs.lego"
	// Folder of this instance alone. On a BusyBox init host, it becomes private
	// to root: don't share it with anything other users need to reach.
	home: *"/userdata/lego" | =~"^/"
	// Init script running the renewal loop, on a BusyBox init host.
	initScript: *"S99lego-renew" | =~"^S[0-9][0-9][a-z0-9-]+$"
	// Name of the systemd service and timer renewing it, on a systemd host.
	unit: *"lego-renew" | =~"^[a-z0-9-]+$"
	domains: [string, ...string]
	email: string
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
	// Script lego runs after issuing a certificate.
	deployHook?: =~"^/"
}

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
