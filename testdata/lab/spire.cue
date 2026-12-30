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
		MIIBMDCB1qADAgECAhBpYfl3XhNpoaZHMS6TrD8ZMAoGCCqGSM49BAMCMA8xDTAL
		BgNVBAMTBHBpMDIwIBcNMjYxMjMwMDU1MjI3WhgPOTk5OTEyMzEyMzU5NTlaMA8x
		DTALBgNVBAMTBHBpMDIwWTATBgcqhkjOPQIBBggqhkjOPQMBBwNCAATMsW3R4E6Q
		IBqZOqYANK/7oayi3X8DDAsMO9PDKMHaYslVT3vdE2J8rv4iIHPriPwIp9HVnHTX
		r+qYoq/I3FeboxIwEDAOBgNVHQ8BAf8EBAMCB4AwCgYIKoZIzj0EAwIDSQAwRgIh
		AL8/W63MKjq2rGb+9u66sHDCmvrJPq6KD7RDWiMVeIJsAiEAoAcIilV5YxMoxIUL
		qUCyDfKJnSUHL3M/xyk9r8TZI4M=
		-----END CERTIFICATE-----
		"""
}
