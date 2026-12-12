package lab

// A VPN exit node: no domain, and a container running as root that
// forwards packets, joining its network with a JWT-SVID it reads from a
// file. It calls the site's API over mTLS, and the media service only for a
// GET of its ping path.
services: exitnode: {
	host:    "pi02"
	uid:     2003
	network: "dmz"
	mtls: calls: {
		site: {}
		media: {}
	}
	containers: node: {
		image: "docker.io/example/exitnode:latest"
		user:  ""
		group: ""
		caps: {
			drop: []
			add: ["NET_ADMIN", "NET_RAW"]
		}
		devices: ["/dev/net/tun"]
		env: NODE_ID_TOKEN: "file:/run/node/id-token"
		jwtSVID: {
			audience: "vpn.example"
			path:     "/run/node/id-token"
		}
		sysctls: [
			"net.ipv4.ip_forward=1",
			"net.ipv6.conf.all.forwarding=1",
			// Quoted when rendered: quadlet splits Sysctl= on whitespace.
			"net.ipv4.ping_group_range=0 2147483647",
		]
		volumes: "/var/lib/node": "state"
	}
}
