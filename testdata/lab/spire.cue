package lab

// SPIRE gives services and hosts' units their identities: hl adds an agent
// to each host using one, and fills in the server's service.
identity: {
	trustDomain: "example.com"
	domain:      "example.com"
	version:     "1.16.0"
	server: {
		jwtIssuer: "https://oidc.example.com"
		endorsementCAs: [_ekCA]
		bundlePublisher: s3: {
			endpoint: "https://objects.example.com"
			bucket:   "oidc"
			key:      "bundle"
			accessKeyID: op:     "op://Lab/Secrets/SPIRE/ACCESS_KEY_ID"
			secretAccessKey: op: "op://Lab/Secrets/SPIRE/SECRET_ACCESS_KEY"
		}
	}
	agent: {
		sha256: arm64: "3333333333333333333333333333333333333333333333333333333333333333"
		trustBundleURL: "https://oidc.example.com/keys"
	}
}

// The SPIRE server, its registration entries from the services that set
// workloadidentity, applied by a one-shot reconciler once the server is
// healthy, and the key broker.
services: "spire-server": {
	host:    "pi02"
	uid:     2004
	network: "identity"
	backup: exclude: ["keys"]
}

// The CA of the TPMs' endorsement keys.
_ekCA: """
	-----BEGIN CERTIFICATE-----
	MIIBUDCB+KADAgECAhQxiKcfv7v/ZGsJaGOUz/iCUXkiUTAKBggqhkjOPQQDAjAP
	-----END CERTIFICATE-----
	"""

// DevID certificates made by hl host devid. pi01's is being replaced, as
// after its TPM was cleared, so its services' entries are repeated for both
// of its agent's IDs until it attests with the new one.
_devid: {
	pi01: """
		-----BEGIN CERTIFICATE-----
		MIIBUDCB+KADAgECAhQxiKcfv7v/ZGsJaGOUz/iCUXkiUTAKBggqhkjOPQQDAjAP
		MQ0wCwYDVQQDDARwaTAxMB4XDTI2MTExODIxMjM1M1oXDTI2MTExOTIxMjM1M1ow
		DzENMAsGA1UEAwwEcGkwMTBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABJolDYpf
		/KrF5dFqtRFNLHGpwfr7aWptSesRFg7fOpsFqfuJm/9luAdA1kUhAlDuz31lh4gr
		ESDEjx3JXEgR73ejMjAwMB0GA1UdDgQWBBSv7oF6gBEGgSW+kdLYZpRVzcN4sTAP
		BgNVHRMBAf8EBTADAQH/MAoGCCqGSM49BAMCA0cAMEQCIDjEHNiFUVV932zdJRy8
		sLOE/z+u9bH3kd0gLu82mIUoAiAso5plsBfmsc+OrQlB2equdaBXD5W6SoYAlQNG
		QOUGUQ==
		-----END CERTIFICATE-----
		"""
	pi02: """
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
	pi01Next: """
		-----BEGIN CERTIFICATE-----
		MIIBUTCB+KADAgECAhRZSSsHA5J1N7h6YBvDdce5Dntz/jAKBggqhkjOPQQDAjAP
		MQ0wCwYDVQQDDARwaTAxMB4XDTI2MTExODIxNDgwMloXDTI2MTExOTIxNDgwMlow
		DzENMAsGA1UEAwwEcGkwMTBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABDcu6gy2
		JPf3pevVBNYW9DSsG64ZLLRcp4F51tWAU1rA5t2GOZwyzJT5hTkUsG9yD9mMPi8S
		9/E4ll1VDc7jWh6jMjAwMB0GA1UdDgQWBBSU6dZKQOuGHCm2BYjbnFa8BA+gqTAP
		BgNVHRMBAf8EBTADAQH/MAoGCCqGSM49BAMCA0gAMEUCIQCR3v87FOx+uIWKmhMS
		HoxShJYs+T9i4F7tdL4bYksXCQIgK9fMVfl594u18TkOS3Ik/iUpdiCXnH3Kame9
		AdGKIGE=
		-----END CERTIFICATE-----
		"""
}
