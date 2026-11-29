package lab

// A VPN client in the host's own namespace, reaching the host's routes and
// devices.
services: tailnet: {
	host:    "pi02"
	uid:     2007
	network: "hostnet"
	containers: app: {
		image: "docker.io/tailscale/tailscale:stable"
		env: TS_STATE_DIR:             "/var/lib/tailscale"
		volumes: "/var/lib/tailscale": "state"
	}
}
