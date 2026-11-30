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

// pi02's DevID certificate, made by hl host devid; pi01's is in spire/devid.
_devid: {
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
}
