package homelab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
)

hl.#Lab

identity: {
	trustDomain: "example.com"
	domain:      "example.com"
	version:     "1.16.0"
	devidDir:    "certs"
	agent: trustBundleURL: "https://oidc.example.com/bundle"
}

for h in ["a", "b", "c"] {
	hosts: (h): {platform: schema.#Ubuntu & {arch: "arm64"}, ssh: host: "\(h).example.com"}
}

// b's DevID is set here, replacing its files'.
hosts: b: identity: devid: {
	certificate: """
		-----BEGIN CERTIFICATE-----
		MIIBUjCB+KADAgECAhR3sYuBTFXzAS3SGSo+BzrT9ipHejAKBggqhkjOPQQDAjAP
		MQ0wCwYDVQQDDARwaTAyMB4XDTI2MTExODIxMjM1M1oXDTI2MTExOTIxMjM1M1ow
		DzENMAsGA1UEAwwEcGkwMjBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABD48xiFE
		esoohK0fTlIwf+gLTM25PuqywiKPuqbCEzsOd7qTgjSEYM1qWROP75yIkP3IpyN6
		LRutlAiFfVs7kCSjMjAwMB0GA1UdDgQWBBSnOMIXbGUr/w3SsGm/CWBZRlrnZTAP
		BgNVHRMBAf8EBTADAQH/MAoGCCqGSM49BAMCA0kAMEYCIQDF5m4z3LC6Bz7HT7To
		GyZ2wCx7zFl9UuzZ2Fu4OR1p7gIhAIuwexpmxW9bO7F0tvmPueT95bJ9td6RYkoD
		KglUMQw2
		-----END CERTIFICATE-----
		"""
	public:  'p'
	private: 'q'
}

// c's certificate and the one replacing it are set here, replacing its files'.
hosts: c: identity: {
	attest: "x509pop"
	x509pop: certificate: hosts.b.identity.devid.certificate
	next: certificate:    hosts.b.identity.devid.certificate
}

services: "spire-server": {host: "a", uid: 2000}
