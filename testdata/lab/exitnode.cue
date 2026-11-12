package lab

// A VPN exit node: no domain, and a container running as root that
// forwards packets. It calls the site's API over mTLS.
services: exitnode: {
	uid:     2003
	network: "dmz"
	calls: site: localPort: 19000
	secrets: AUTHKEY: op:   "ExitNode/AUTHKEY"
	containers: node: {
		image: "docker.io/example/exitnode:latest"
		user:  ""
		group: ""
		caps: {
			drop: []
			add: ["NET_ADMIN", "NET_RAW"]
		}
		devices: ["/dev/net/tun"]
		secrets: ["AUTHKEY,type=env,target=NODE_AUTHKEY"]
		sysctls: [
			"net.ipv4.ip_forward=1",
			"net.ipv6.conf.all.forwarding=1",
		]
		volumes: "/var/lib/node": "state"
	}
}
