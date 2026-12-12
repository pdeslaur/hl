package spire

import "github.com/pdeslaur/hl/schema"

// #SPIRE is the lab's identity plane: SPIRE gives workloads their SPIFFE
// IDs, spiffe://<trustDomain>/svc/<service>, which they prove with SVIDs. hl
// adds an agent to every host whose services or host modules use one,
// attesting to the server, which is the service server.service names. The
// key broker, deriving secrets from a service's SPIFFE ID, runs in the
// server's pod.
#SPIRE: {
	trustDomain: =~"^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$"
	// Services' DNS names are <service>.<domain>: the server's, which agents
	// and the key broker's callers dial, among them.
	domain: =~"^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$"
	// The SPIRE release of the server and the agents, from SPIRE's GitHub
	// releases. Agents may lag the server by one minor version: upgrade the
	// server first.
	version: =~"^[0-9]+\\.[0-9]+\\.[0-9]+$"
	// Where `hl host devid` writes hosts' DevIDs, under the spec: hl reads
	// <host>.pem, .pub and .priv as hosts.<host>.identity.devid, and
	// <host>.next.pem, a DevID replacing it, as identity.next, for hosts
	// setting neither.
	devidDir: *"spire/devid" | string
	// The server, which hl fills in as the service named service: the
	// server's container, a reconciler applying the registration entries of
	// the lab's services and hosts' units, and the key broker. The service
	// sets the rest: its host, uid and network, and its backup.
	server: {
		service: *"spire-server" | string
		image:   *"ghcr.io/spiffe/spire-server:\(version)" | schema.#Image
		// The port agents attest and fetch SVIDs on.
		port: *8081 | int & >0 & <65536
		// The issuer of its JWT-SVIDs, for clouds trusting them through OIDC
		// discovery.
		jwtIssuer?: =~"^https://"
		// The CAs of the TPMs' endorsement key certificates, in PEM, with
		// which hosts attesting with a DevID prove their TPM.
		endorsementCAs: *[] | [...string]
		// Publishes the server's bundle, in the spiffe format, for the agents'
		// trustBundleURL to fetch: an object of an S3-compatible bucket.
		bundlePublisher?: s3: {
			endpoint: =~"^https://"
			region:   *"auto" | string
			bucket:   string
			key:      string
			// The bucket's credentials, the service's podman secrets
			// AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY, which its other
			// containers may list too. Write access to the bucket forges any
			// identity.
			accessKeyID:     schema.#Secret
			secretAccessKey: schema.#Secret
		}
	}
	agent: {
		// The agents' user and group: static, since the system bus refuses
		// dynamic users, and the systemd attestor needs it. Below the
		// services' uids.
		uid: *1990 | int & >=1000 & <2000
		// The sha256 of the release's musl tarball for each arch hosts with
		// agents have.
		sha256: ["arm64" | "amd64"]: =~"^[0-9a-f]{64}$"
		// The server's bundle in the spiffe format, fetched only when an agent
		// has none saved: on first start, or after losing its data directory.
		trustBundleURL: =~"^https://"
		// How long SVIDs must outlast an outage of the server; at least 24h.
		availabilityTarget: *"24h" | =~"^[0-9]+h$"
	}
}

// #HostIdentity is how a host's SPIRE agent attests to the server.
#HostIdentity: {
	// tpm_devid proves the host by a key in its TPM; x509pop, for a host
	// without one, by a key on its disk, which never leaves it.
	attest: *"tpm_devid" | "x509pop"
	if attest == "tpm_devid" {
		// A DevID made in the host's TPM by `hl host devid`: its certificate,
		// listed in the server's DevID bundle, and the key's blobs, which only
		// that TPM can load.
		devid?: {
			certificate: string
			public:      bytes
			private:     bytes
		}
		x509pop?: _|_
	}
	if attest == "x509pop" {
		// The certificate `hl host devid` had the host sign for itself with a
		// key it made, listed in the server's x509pop bundle.
		x509pop?: certificate: string
		devid?: _|_
	}

	// The certificate replacing the host's, made by `hl host devid --next`
	// before the host attests with it: the server accepts both.
	next?: certificate: string
}
