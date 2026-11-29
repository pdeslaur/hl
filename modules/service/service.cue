package service

import (
	"strings"

	"github.com/pdeslaur/hl/schema"
)

// #Service runs containers in a pod as the service's own user. The pod lives
// in a network namespace with its own macvlan interface on the service's
// network, an optional Caddy sidecar terminates TLS, restic backs up its
// volumes and ~/.config every 6 hours, and podman auto-updates its images.
#Service: {
	module: "service"
	// The service's key in services; also its user and group.
	name: string
	// The host it runs on.
	host: string
	// The images of the containers hl adds to its pod.
	sidecars: schema.#Sidecars
	// Also the gid, and the MAC: uid 2004 → b2:3f:d8:00:20:04.
	uid: int & >=1000 & <=9999
	// Name of the network, and its definition. Without one, the pod is on
	// podman's default network, in a namespace of its own, reaching out
	// through the host and reached on the host's address at its ports.
	// https, mtls, wireguard and credentials need a macvlan network.
	network?: string
	net?:     schema.#Network
	// Ports published on the host's address, on podman's default network:
	// the same port in the pod. Rootless podman can't publish ports below
	// 1024.
	ports?: [...int & >=1024 & <65536]
	https?: #HTTPS
	// Serves the service on the tailnet as https://<name>.<tailnet>.ts.net,
	// with Tailscale's certificate, through a tailscale sidecar in its pod:
	// tailscaled in userspace, logging in with authKey only when its node in
	// the sidecar's volume isn't, and tailscale serve proxying HTTPS to port on
	// localhost. Needs nothing inbound, so it works on podman's default
	// network. Restores carry the node, so a moved service keeps its name.
	tailnet?: {
		port:    int & >0 & <65536
		authKey: schema.#Secret
	}
	// Files in ~/.config by name, e.g. an app's config for a container to
	// mount as "~/.config/<name>": text, or parts joining text and secrets
	// like a podman secret's. A name may be in a directory of ~/.config,
	// "<dir>/<file>", which hl creates. A change restarts the pod, unless
	// restart is false: for a file the app watches. It must then mount the
	// directory, not the file: hl replaces a file, and a container that
	// mounted it keeps the old one. executable makes it 0755, for a script the
	// container runs, rather than 0644.
	files: [=~"^([A-Za-z0-9._-]+/)?[A-Za-z0-9._-]+$"]: string | #File
	// Podman secrets of the service's user by name, for containers to list in
	// their secrets. A change restarts the pod.
	secrets: [Name=(=~"^[A-Za-z0-9_-]+$")]: #PodmanSecret & {_key: Name}
	// The service's own restic repository, <repository>/<name>, and its
	// password, hex(HMAC-SHA256(password, name)). Only the service can
	// decrypt its repository: a compromised service reads no other's backups.
	// Without one, hl check and hl plan warn of named volumes outside
	// noBackup, and hl move refuses to leave them behind without
	// --discard-data; false acknowledges that the service keeps no backups.
	backup?: false | {
		// Directory the service's user creates its repository in.
		repository: =~"^/"
		password:   schema.#Secret
		// Copies the repository daily to the managed folder <name>/ of bucket,
		// with the same password, authenticating to Cloud Storage as
		// spiffe://<trust domain>/backup/<name> through workload identity
		// federation: spire.#Entries renders its registration entry. Forgets
		// old snapshots on every run, and prunes on Sundays.
		offsite?: {
			bucket: =~"^[a-z0-9][a-z0-9_.-]+$"
			// The workload identity provider, as credential configurations
			// name it: //iam.googleapis.com/projects/<number>/locations/...
			audience: =~"^//iam\\.googleapis\\.com/"
		}
		// Gatus receiving each backup's result as the external endpoint
		// backups_<name>. Every service on a host that sets it must agree:
		// the host's report units are shared.
		report?: {
			url:   =~"^https://"
			token: schema.#Secret
		}
	}
	// Named volumes restic skips, such as downloads in progress.
	noBackup: *[] | [...=~"^[a-z0-9-]+$"]
	// Secrets sealed to the host's TPM, by name: made by hand, once, with
	// `systemd-creds encrypt --with-key=tpm2 --tpm2-pcrs= --name=<name> -
	// /etc/credstore.encrypted/<service>-<name>.cred`. At boot, before the
	// pod starts, each is decrypted into memory and mounted read-only at path
	// in container, readable by its user alone; the pod doesn't start without
	// it. Nothing about it is backed up: keep a recovery copy elsewhere.
	credentials: [=~"^[a-z0-9-]+$"]: {
		container: string
		path:      =~"^/"
	}
	// Rules added to a host AppArmor profile through /etc/apparmor.d/local/,
	// reloaded with apparmor_parser when they change.
	apparmor?: {
		profile: =~"^[a-z0-9_.-]+$"
		local:   string
	}
	// Gives the service's processes a SPIFFE ID, spiffe://<trust
	// domain>/svc/<name>: spire.#Entries renders its registration entry.
	spiffe?: {
		// DNS SANs of its X.509-SVIDs, for a caller that checks the name it
		// dialed against the certificate rather than the SPIFFE ID. The first
		// is also the certificate's common name.
		dnsNames?: [=~"^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$", ...=~"^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$"]
	}
	// Accepts mTLS from callers, the services allowed to call this one, by
	// name, each listing it in its calls: a ghostunnel sidecar listens on
	// port, authenticates them by their SPIFFE IDs, and forwards to target on
	// 127.0.0.1. Implies spiffe.
	//
	// A caller setting get is allowed only a GET of those paths: its own
	// sidecar, mtls-<caller>, listens on its port instead and forwards to
	// the Caddy sidecar, which sends target that request alone, its path
	// exactly one of get, without a query or a body, and refuses anything
	// else. Needs https, for the Caddy sidecar, and the service can't call
	// that caller too: the sidecars would share the name. port is needed
	// only for the callers without get.
	//
	// A caller setting requests instead is limited the same way, through
	// its own sidecar and port, to the requests matching one of them: its
	// method, and its path, exactly or, ending in *, by prefix. Their queries
	// and bodies pass, unless query is set: it replaces every request's query
	// string, so a caller can't add arguments of its own. dropHeaders removes
	// request headers by name, or by prefix ending in *, before the request
	// reaches target. A caller setting get or requests can set a target of
	// its own, which the Caddy sidecar sends its requests to instead, like a
	// second listener of the app's for it alone. A caller that isn't a
	// service, such as a host's unit, sets its own id.
	mtls?: {
		port?:  int & >=1024 & <65536
		target: int & >0 & <65536
		callers: [string]: {
			// The caller's SPIFFE ID, which the spec derives.
			id:    =~"^spiffe://"
			port?:   int & >=1024 & <65536
			target?: int & >0 & <65536
			get?: [=~"^/[A-Za-z0-9/._-]*$", ...=~"^/[A-Za-z0-9/._-]*$"]
			requests?: [#Request, ...#Request]
			query?: [=~"^[A-Za-z0-9_.-]+$"]: string
			dropHeaders?: [=~"^[A-Za-z0-9-]+\\*?$", ...=~"^[A-Za-z0-9-]+\\*?$"]
		}
	}
	// Services this one calls over mTLS, by name, each listing it in its
	// mtls.callers: a ghostunnel sidecar for each listens on
	// 127.0.0.1:localPort and connects to address, accepting only spiffeID,
	// and the pod resolves the callee's name to 127.0.0.1, so the app calls
	// http://<callee>:<localPort>. The spec derives address and spiffeID, and
	// defaults localPort to the target the callee forwards to: the caller's
	// own, or its mtls.target. Implies spiffe.
	calls: [string]: {
		localPort: int & >=1024 & <65536
		address:   =~":[0-9]+$"
		spiffeID:  =~"^spiffe://"
	}
	if mtls != _|_ || len(calls) > 0 {
		spiffe: {}
	}

	// The key broker derived secrets come from: a oneshot unit outside the
	// pod fetches them, as the service's SVID, from the host's own address.
	// Derived secrets imply spiffe.
	keybroker?: {
		url:      =~"^https://"
		spiffeID: =~"^spiffe://"
	}
	_derived: [
		for _, s in secrets if s.derive != _|_ {s},
		for _, s in secrets if s.parts != _|_ for p in s.parts if p.derive != _|_ {p},
	]
	if len(_derived) > 0 {
		spiffe: {}
	}

	// cloudflare-sts, which https, a tunnel with an id and smtp act through
	// with the service's JWT-SVIDs, for the broker's profiles named
	// <spiffeID>:acme, <spiffeID>:tunnel and <spiffeID>:email.
	cloudflareSTS?: {
		url: =~"^https://"
		// The service's own SPIFFE ID.
		spiffeID: =~"^spiffe://"
	}
	// Sends the app's email through cloudflare-sts: an smtp-relay sidecar
	// listens on 127.0.0.1:2525, without authentication, and sends as the
	// broker's <spiffeID>:email profile. Implies spiffe.
	smtp?: {}
	if smtp != _|_ || oidcRelay != _|_ {
		spiffe: {}
	}
	// Caddy acting through cloudflare-sts, or signing in with the service's
	// JWT-SVID; cloudflared fetching a tunnel's credentials.
	if https.acme.dns.cloudflareSTS != _|_ || https.auth.clientAssertion != _|_ || https.tunnel.id != _|_ {
		spiffe: {}
	}

	// Gives the app an end-to-end encrypted Matrix session: a matrix-relay
	// sidecar, the container relay, listens on 127.0.0.1:8090 and logs in as
	// the service's Matrix user through tuwunel-svid-sts, which the service
	// calls over mTLS. Its crypto store is the named volume relay.
	matrix?: {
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
	}
	if matrix != _|_ {
		calls: (matrix.sts.service): {}
		containers: relay: {
			image: sidecars.matrixRelay
			env: {
				HOMESERVER_URL: matrix.homeserver
				STS_URL:        "http://\(matrix.sts.service):\(calls[matrix.sts.service].localPort)/"
				STS_AUDIENCE:   matrix.sts.audience
				ALLOWED_USERS:  strings.Join(matrix.allowedUsers, ",")
				if matrix.inboundURL != _|_ {
					INBOUND_URL: matrix.inboundURL
				}
			}
			volumes: "/var/lib/matrix-relay": "relay"
			workloadAPI: true
			notify:      "true"
		}
	}

	// Receives ports a forwarder forwards to the service, through WireGuard:
	// a root unit, <name>-wireguard.service, creates wg0 in the service's
	// namespace, so it dials the forwarder from the service's own macvlan,
	// and routes back through it only what came through it. nftables there
	// accepts only the forwarded ports on wg0: the peer allows any source, as
	// viewers' addresses arrive unchanged. The host generates the service's
	// key, /etc/wireguard/<name>.key, and keeps it. The spec derives all but
	// publicKey.
	wireguard?: {
		// The service's public key, for the forwarder's peer, once its host
		// generated it: sudo wg pubkey </etc/wireguard/<name>.key.
		publicKey?: schema.#WireGuardKey
		// The service's tunnel addresses.
		address: {
			ipv4: string
			ipv6: string
		}
		// The forwarder.
		peer: {
			publicKey: schema.#WireGuardKey
			// Its public IPv4 and port: a name would be resolved once.
			endpoint: =~"^[0-9.]+:[0-9]+$"
		}
		// The ports forwarded to the service, the only ones open on wg0.
		ports: [int, ...int]
	}

	// Authenticates the app's own OIDC client with the service's JWT-SVID,
	// for an app that can only send a client secret: an oidc-relay sidecar,
	// the container oidc, serves the issuer's discovery document at
	// http://127.0.0.1:8095/.well-known/openid-configuration with its token
	// endpoint replaced by the sidecar's, which sends the app's token requests
	// on with an SVID in place of the secret. The app takes that discovery
	// URL apart from the issuer, keeps a placeholder secret if it insists on
	// one, and lists oidc in after when it discovers only as it starts. The
	// client trusts the SVID through a federated identity. Implies spiffe.
	oidcRelay?: issuer: =~"^https://"
	if oidcRelay != _|_ {
		containers: oidc: {
			image: sidecars.oidcRelay
			env: ISSUER: oidcRelay.issuer
			workloadAPI: true
			notify:      "true"
		}
	}

	// Every container's TZ, sidecars included, e.g. "America/Los_Angeles".
	// Containers don't set TZ themselves.
	timeZone?: string
	if timeZone != _|_ {
		containers: [string]: env: TZ?: _|_
	}
	containers: [string]: #Container
}

// #PodmanSecret is a 1Password field, a value joining fields and text, e.g.
// parts: [{op: "op://Lab/Secrets/X/KEY"}, {text: ": "}, {op: "op://Lab/Secrets/X/SECRET"}], or a secret the key
// broker derives (see #Derive). A value joins derived secrets with text only,
// never with 1Password fields.
// #File is a file's text, or its parts, whether a change restarts the pod,
// and whether it is executable.
#File: {
	text:       string
	restart:    *true | bool
	executable: *false | bool
} | {
	parts: [#SecretPart, ...#SecretPart]
	restart:    *true | bool
	executable: *false | bool
}

#PodmanSecret: schema.#Secret | {parts: [#SecretPart, ...#SecretPart]} | {
	derive: #Derive
	// The secret's key in secrets, which a derived secret's name defaults to.
	_key: string
	derive: name: *_key | _
}
#SecretPart: {text: string} | {derive: #Derive} | {
	schema.#Secret

	// Replaces the field with hex(HMAC-SHA256(field, hmac)), as dns01proxy
	// passwords are derived.
	hmac?: string
	// With hmac, replaces the derived password with its bcrypt hash, as
	// dns01proxy's config holds it.
	bcrypt?: true
}

// #Derive is a secret the key broker derives from the service's SPIFFE ID, its
// name and its version, which no one stores: see ARCHITECTURE.md. A
// container lists it as an env secret, which it reads from a file a oneshot
// unit fetches before the pod starts.
#Derive: {
	// Defaults to the secret's key in secrets. Renaming a secret changes its
	// key unless name keeps the old one.
	name: =~"^[A-Za-z0-9_.-]+(/[A-Za-z0-9_.-]+)*$"
	// Raising it changes the secret.
	version:  *1 | int & >=1
	bytes:    *32 | int & >=16 & <=64
	encoding: *"hex" | "base64"
}

// #Request is a request an mTLS caller is allowed: its method, and its path,
// exactly or, ending in *, by prefix.
#Request: {
	method: "GET" | "HEAD" | "POST" | "PUT" | "PATCH" | "DELETE"
	path:   =~"^/[A-Za-z0-9/._-]*\\*?$"
}

// #HTTPS adds a Caddy sidecar obtaining certificates for domains, as acme
// says, and proxying them to port on localhost, and optionally a cloudflared
// sidecar connecting the pod to a Cloudflare tunnel.
#HTTPS: {
	port: int & >0 & <65536
	domains: [string, ...string]
	// Paths the sidecar sends to other ports of the pod rather than port, in
	// order. Not with auth, which they would bypass.
	routes: *[] | [...{
		port: int & >0 & <65536
		paths: [string, ...string]
	}]
	// Serves HTTP/3, over UDP on the same port, and advertises it; without
	// it, only HTTP/1.1 and HTTP/2, as behind a forwarder of TCP alone.
	http3: *true | bool
	// Options of the Caddy sidecar alone, which another proxy wouldn't share.
	caddy?: {
		// How long Caddy lets a write to a client stall before closing the
		// connection, its write_idle timeout, reset on every write that makes
		// progress. Without it, Caddy's default of 1 minute.
		writeIdle?: =~"^[0-9]+[smh]$"
	}
	acme: #ACME
	auth?: #Auth
	// Connects the service to a Cloudflare tunnel through a cloudflared
	// sidecar, either:
	// - token: the tunnel's token in a podman secret, its public hostnames,
	//   and where they point in the pod, configured in Cloudflare;
	// - id: a locally-managed tunnel, whose credentials the sidecar gets
	//   from cloudflare-sts for the broker's <spiffeID>:tunnel profile at
	//   each start, and whose ingress sends each of domains to the Caddy
	//   sidecar. Implies spiffe.
	tunnel?: {token: schema.#Secret, id?: _|_} | {id: =~"^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$", token?: _|_}
}

// #ACME is where the Caddy sidecar gets its certificates, either:
// - dns: from Let's Encrypt, answering DNS-01 challenges, which need nothing
//   inbound, through one provider;
// - internal: from Caddy's own CA, which clients must trust.
// Each excludes the other's field: CUE leaves an embedded disjunct open.
#ACME: {
	{
		// The ACME account's email, for Let's Encrypt's notices.
		email?: string
		dns: #ACMEDNS
		internal?: _|_
	} | {
		internal: {}
		email?: _|_
		dns?:   _|_
	}
}

// #ACMEDNS answers DNS-01 challenges through one provider:
// - cloudflare: Cloudflare's API with a token limited to the zone's DNS;
// - cloudflareSTS: cloudflare-sts, as the broker's <spiffeID>:acme profile
//   allows, with no token stored anywhere. Implies spiffe and needs
//   cloudflareSTS.
// The rest are Caddy's tls block's directives of the same names. Without
// them, Caddy asks the zone's nameservers for a challenge's TXT record every
// 2 seconds, for up to 2 minutes, before Let's Encrypt looks: a network whose
// DNS lags behind the zone's needs more time.
#ACMEDNS: {
	{cloudflare: {token: schema.#Secret}, cloudflareSTS?: _|_} | {cloudflareSTS: {}, cloudflare?: _|_}
	resolvers?: [string, ...string]
	propagationDelay?:   =~"^[0-9]+[smh]$"
	propagationTimeout?: =~"^([0-9]+[smh]|-1)$"
}

// #Auth puts the service behind PocketID SSO. Each service registers its own
// OIDC client, which the sidecar authenticates as with either:
// - clientSecret: the client's secret, read from a podman secret;
// - clientAssertion: "spiffe": the service's JWT-SVID, its audience the
//   issuer, which the sidecar fetches from the Workload API for each code
//   exchange and PocketID accepts through the client's federated identity.
//   Implies spiffe.
#Auth: {
	issuer:   string
	clientID: string
	// Each excludes the other's field: CUE leaves an embedded disjunct open.
	{clientSecret: schema.#Secret, clientAssertion?: _|_} | {clientAssertion: "spiffe", clientSecret?: _|_}

	// Paths that skip auth, e.g. "/api/v3/*".
	bypassPaths: *[] | [...string]
	// Query parameters that skip auth when they have these values.
	bypassQuery: [string]: string
	// Headers that skip auth together: a request skips it only when it has
	// every one of them, with these values.
	bypassHeaders: [string]: schema.#Secret
	// Headers set on authenticated requests before they reach the service.
	setHeaders: [string]: schema.#Secret
	// The only paths needing auth, e.g. "/login/*", besides the OIDC
	// callback, /auth/callback: every other path reaches the service without
	// it, for an app whose clients can't sign in through a browser. Not with
	// the bypasses or touchIcon, which assume the opposite.
	paths: *[] | [...=~"^/"]
	if len(paths) > 0 {
		bypassPaths: []
		bypassQuery: close({})
		bypassHeaders: close({})
		touchIcon?: _|_
	}
	// Claims of the user's ID token set as headers on authenticated
	// requests, by claim, e.g. preferred_username: "X-User". A client's own
	// copy of the header is removed from every request, authenticated or
	// not, so the service can trust it wherever it reads it.
	forwardClaims: [string]: =~"^[A-Za-z0-9-]+$"
	// A path signing the user out, here and of PocketID, e.g. "/logout":
	// PocketID then returns the browser to the site's root, which has to be
	// among the client's logout callback URLs, or it asks the user instead.
	logoutPath?: =~"^/"
	// Shares the session cookie with sibling domains: example.com covers
	// a.example.com and b.example.com. Only services sharing a client can
	// share it, as the cookie is an ID token for that client.
	cookieDomain?: string
	// Renews an expired session with PocketID's refresh token instead of
	// redirecting to log in, which breaks the app's fetches, form posts and
	// WebSockets.
	refresh: *true | bool
	// The app's icon, e.g. "/img/icon.png", served without SSO at
	// /apple-touch-icon.png, for apps whose pages don't name one: Safari asks
	// there for its favorites' icons, and would get PocketID's.
	touchIcon?: =~"^/"
}

#Container: {
	// Fully qualified, so auto-updates know the registry.
	image:       schema.#Image
	entrypoint?: string
	exec?:       string
	user:        *"10001" | string
	group:       *"10001" | string
	caps: {
		drop: *["ALL"] | [...string]
		add: *[] | [...string]
	}
	noNewPrivileges: *true | bool
	// "registry" also pulls a newer image, if there is one, each time the
	// container starts.
	autoUpdate: *"registry" | "local" | "off"
	env: [string]: string
	// Extra mounts, as podman run --mount takes them.
	mounts: *[] | [...string]
	devices: *[] | [...string]
	// Secret= lines, e.g. "TOKEN,type=env"; TOKEN must be one of the service's
	// secrets.
	secrets: *[] | [...string]
	// Kernel parameters for the pod's namespaces, e.g. "net.ipv4.ip_forward=1".
	sysctls: *[] | [...string]
	health?: {
		// Run with /bin/sh -c, or without a shell as a JSON array, e.g.
		// ["/bin/app", "healthcheck"], for images that have none.
		cmd:          string
		interval?:    string
		timeout?:     string
		startPeriod?: string
		retries?:     int & >0
	}
	// When systemd considers the container started; "healthy" waits for the
	// health check.
	notify?: "true" | "false" | "healthy"
	// Runs to completion once each time the pod starts, such as a database
	// migration, rather than being restarted. Containers needing it done
	// list it in requires and after.
	oneshot: *false | bool
	if oneshot {
		notify?: _|_
	}

	// Other containers of the service, by name.
	requires: *[] | [...string]
	bindsTo: *[] | [...string]
	upholds: *[] | [...string]
	after: *[] | [...string]
	// The signal `systemctl reload` sends the container, such as "SIGHUP",
	// for an app that re-reads its config on it without restarting.
	reloadSignal?: =~"^SIG[A-Z0-9]+$"
	// Other containers of the service, each setting reloadSignal, reloaded
	// each time this one starts, once systemd considers it started (see
	// notify): an app re-reading a file this one writes at start. The reload
	// is queued without waiting for it, as they may wait for this one to
	// start; one that isn't running is left alone.
	reloads: *[] | [...string]
	// Gives the container the host SPIRE agent's Workload API, for an app
	// fetching the service's SVIDs itself: the socket's directory, mounted
	// read-only and not relabeled, and SPIFFE_ENDPOINT_SOCKET pointing at
	// it. Needs spiffe.
	workloadAPI: *false | bool
	// Writes a JWT-SVID of the service for audience each time the container
	// starts, fetched from the host SPIRE agent before the container is
	// created, and mounts it read-only at path: for an app reading a token
	// from a file at start, which can't fetch it itself. Needs spiffe.
	jwtSVID?: {
		audience: =~"^[A-Za-z0-9._:/-]+$"
		path:     =~"^/"
	}
	// systemd's TimeoutStartSec, e.g. "5min".
	startTimeout?: string
	// Seconds podman waits for the container to exit after its stop signal
	// before killing it, 10 by default: for an app whose clean shutdown can
	// take longer. Below systemd's 90s stop timeout, which would kill the
	// podman command stopping it.
	stopTimeout?: int & >0 & <90
	// Mount target → a named volume of the service, a path on the host, or a
	// path under the service's home as "~/…"; ":ro" mounts it read-only.
	// Volume lines end in :z, asking podman to relabel them for SELinux; false
	// leaves the option off.
	relabel: *true | bool
	volumes: [=~"^/"]: =~"^[a-z0-9-]+(:ro)?$" | =~"^/" | =~"^~/"
}
