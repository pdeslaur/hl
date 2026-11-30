package hl

// #LegoInstances lists the hosts' lego instances, for a lab building what
// they reach from them, such as a DNS-01 proxy's accounts, each limited to
// its instance's domains: (hl.#LegoInstances & {"hosts": hosts}).out.
#LegoInstances: {
	hosts: [string]: {modules: [string]: {...}, ...}
	out: [for h, host in hosts for n, m in host.modules if m.module == "certs.lego" {
		host:    h
		name:    n
		domains: m.domains
		dns:     m.dns
	}]
}
