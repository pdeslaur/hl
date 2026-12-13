package lab

// The dashboard, with a card for each service. pi02 holds the SPIRE
// server, so the dashboard only shows its services.
hlet: {
	dashboard: "dashboard"
	readOnly: ["pi02"]
}

// hl fills in its spec.json, which its container reads.
services: dashboard: {
	host:    "pi01"
	uid:     2009
	network: "lan"
	backup:  false
	https: {
		port: 8082
		domains: ["dash.example.com"]
		caddy: acme: dns: cloudflare: token: op: "op://Lab/Secrets/CLOUDFLARE_DNS_TOKEN"
	}
	containers: app: {
		image: "ghcr.io/example/dashboard:latest"
		volumes: "/etc/dashboard/spec.json": "~/.config/spec.json:ro"
	}
}

services: whoami: hlet: actions: ["restart", "stop"]
