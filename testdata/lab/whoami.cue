package lab

// On podman's default network: a namespace of its own, reached on pi01's
// address at its port.
services: whoami: {
	host: "pi01"
	uid:  2006
	ports: [8080]
	// Stateless: nothing to back up.
	backup: false
	containers: app: {
		image: "docker.io/traefik/whoami:v1"
		exec:  "--port 8080"
	}
}
