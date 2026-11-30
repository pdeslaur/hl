package schema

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
	// The SPIRE release of the agents, from SPIRE's GitHub releases. Agents
	// may lag the server by one minor version: upgrade the server first.
	version: =~"^[0-9]+\\.[0-9]+\\.[0-9]+$"
	server: {
		// The service running the server.
		service: *"spire-server" | string
		// The port agents attest and fetch SVIDs on.
		port: *8081 | int & >0 & <65536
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
	// A DevID made in the host's TPM by `hl host devid`: its certificate,
	// listed in the server's DevID bundle, and the key's blobs, which only
	// that TPM can load.
	devid?: {
		certificate: string
		public:      bytes
		private:     bytes
	}
}
