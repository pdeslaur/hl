@extern(embed)

package homelab

import "strings"

// A service in a subdirectory, embedding a file beside it and reading a field
// of a file at the top and one of a file in another subdirectory.
services: web: {
	module: "service"
	host:   "pi01"
	uid:    2001
	containers: web: {
		image: "docker.io/library/caddy:alpine"
		env: {
			OWNER: strings.ToUpper(_owner)
			DNS:   "pi01:\(_dnsPort)"
		}
	}
	files: "index.html": _ @embed(file=index.html, type=text)
}
