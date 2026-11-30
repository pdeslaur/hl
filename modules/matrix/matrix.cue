package matrix

import (
	"strings"

	"github.com/pdeslaur/hl/schema"
)

// #Extension extends a service with its matrix field.
#Extension: {
	// Gives the app an end-to-end encrypted Matrix session: a matrix-relay
	// sidecar, the container relay, listens on 127.0.0.1:8090 and logs in
	// as the service's Matrix user through tuwunel-svid-sts, which it calls
	// over mTLS. Its crypto store is the named volume relay.
	matrix?: #Matrix

	// The core's containers and mtls, in scope.
	containers?: _
	mtls?:       _
	if matrix != _|_ {
		workloadidentity: {}
		mtls: calls: (matrix.sts.service): {}
		containers: relay: {
			image: matrix.image
			env: {
				HOMESERVER_URL: matrix.homeserver
				STS_AUDIENCE:   matrix.sts.audience
				ALLOWED_USERS:  strings.Join(matrix.allowedUsers, ",")
				if matrix.inboundURL != _|_ {
					INBOUND_URL: matrix.inboundURL
				}
				STS_URL: "http://\(matrix.sts.service):\(mtls.calls[matrix.sts.service].localPort)/"
			}
			volumes: "/var/lib/matrix-relay": "relay"
			workloadAPI: true
			notify:      "true"
		}
	}
}

#Matrix: {
	homeserver: =~"^https://"
	// The service whose pod runs tuwunel-svid-sts, and its audience.
	sts: {
		service:  string
		audience: string
	}
	// The users whose invites it accepts and whose messages it forwards.
	allowedUsers: [string, ...string]
	// Where it forwards those messages; unset, it forwards none.
	inboundURL?: =~"^https?://"
	// The sidecar's image.
	image: *"ghcr.io/pdeslaur/matrix-relay:latest" | schema.#Image
}
