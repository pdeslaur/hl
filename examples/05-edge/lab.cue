@extern(embed)

package lab

import "github.com/pdeslaur/hl"

hl.#Lab

networks: {
	lan: macvlan: {}
	dmz: macvlan: vlan: 10
	// The SPIRE server, alone.
	identity: macvlan: vlan: 30
	// What other services depend on, like sign-in.
	infra: macvlan: vlan: 40
	// The rest.
	apps: macvlan: vlan: 60
}

nas: {
	server: "nas.example.com"
	shares: {
		backups: export: "/export/backups"
		media: export:   "/export/media"
	}
}

// SPIFFE identities for the lab's workloads. hl renders the SPIRE server's
// service, its registration entries and the key broker, and adds an agent to
// every host whose services or host modules use an identity. Each agent
// attests with the DevID `hl host devid` made in its host's TPM, read from
// spire/devid/<host>.*.
identity: {
	trustDomain: "lab.example.com"
	// Services' DNS names, which agents, the key broker's callers and mTLS
	// callers dial: <service>.<domain>.
	domain:  "example.com"
	version: "1.14.0"
	server: {
		// The service running the server: hl fills in its containers.
		service: "spire-server"
		// The CA of the TPMs' endorsement keys, with which the Pi and srv02
		// prove their DevIDs are in a TPM.
		endorsementCAs: [_ekCA]
		// Publishes the bundle where agents bootstrap from.
		bundlePublisher: s3: {
			endpoint: "https://s3.us-east-1.amazonaws.com"
			region:   "us-east-1"
			bucket:   "lab-spire"
			key:      "bundle"
			accessKeyID: op:     "op://Lab/SPIRE/access-key-id"
			secretAccessKey: op: "op://Lab/SPIRE/secret-access-key"
		}
	}
	agent: {
		// The agents' releases, for the hosts' arches. Placeholders here.
		sha256: {
			amd64: "1111111111111111111111111111111111111111111111111111111111111111"
			arm64: "0000000000000000000000000000000000000000000000000000000000000000"
		}
		// The publisher's object, readable by anyone.
		trustBundleURL: "https://lab-spire.s3.us-east-1.amazonaws.com/bundle"
	}
}

_ekCA: _ @embed(file=spire/ek.pem, type=text)

// Single sign-on through one OIDC issuer, for every service's https.auth.
sso: {
	issuer: "https://id.example.com"
	// PocketID accepts a JWT-SVID as a client's credential.
	kind: "pocketid"
}
