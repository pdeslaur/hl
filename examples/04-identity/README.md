# 04: an identity plane

[03](../03-two-hosts-vlans/)'s lab and a third host, `srv02`, where services get a cryptographic identity. They prove who they are with it instead of sharing passwords. New services use it: PocketID for sign-in, Homepage on the Pi, and Paperless.

## Concepts

### A third host

`srv02` runs openSUSE MicroOS, from the `schema.#MicroOS` preset. MicroOS's `/mnt` is read-only, so `srv02` mounts its NAS shares under a tmpfs there.

```cue
hosts: srv02: {
	platform: schema.#MicroOS & {arch: "amd64"}
	link: "enp1s0"
	ssh: host: "srv02.example.com"
	nas: tmpfs: "/mnt"
}
```

### More VLANs

`identity` (30) holds the SPIRE server alone, `infra` (40) what other services depend on, like sign-in, and `apps` (60) the rest.

### Service identities

Each service gets an ID, like `spiffe://lab.example.com/svc/paperless`, and short-lived certificates or tokens proving it (SVIDs), from SPIRE, which implements the SPIFFE standard. hl runs the SPIRE server as the service `identity.server.service` names, `spire-server`, alone on `srv02` and its own VLAN: the spec only places it, and hl fills in its containers. The server publishes its public keys (its trust bundle) to an S3 bucket, where hosts fetch them first.

```cue
identity: {
	trustDomain: "lab.example.com"
	server: {
		service: "spire-server"
		bundlePublisher: s3: {
			bucket: "lab-spire"
			// ...
		}
	}
}
services: "spire-server": {
	host:    "srv02"
	uid:     2010
	network: "identity"
}
```

The shared defaults pick SPIRE and ghostunnel for the services that have an identity or mTLS. No service sets `workloadidentity` itself: hl gives it to every service using `mtls`, `derive` or a SPIFFE sign-in, and the `?` default then applies. As in 02, `{}` picks an option with no settings. Everything below needs `identity`: without it, `hl check` fails.

```cue
services: [string]: {
	workloadidentity?: spire: {}
	mtls?: ghostunnel: {}
}
```

### Agents

Each host whose services use an identity runs a SPIRE agent, which gets the SVIDs for them. An agent first proves to the server which host it runs on. The Pi, with a TPM add-on board, and `srv02` prove it with a key in their TPM chip, called a DevID, which `hl host devid` creates; hl reads it from `spire/devid/<host>.*`. The server checks a DevID is in a real TPM with the CA of the TPMs' maker, `spire/ek.pem`. `srv01` has no TPM, so it uses a key and certificate on disk (`x509pop`).

```cue
@extern(embed)

identity: server: endorsementCAs: [_ekCA]
_ekCA: _ @embed(file=spire/ek.pem, type=text)
hosts: srv01: identity: attest: "x509pop"
```

`@embed` reads a file next to the spec into it; a CUE file using it starts with `@extern(embed)`. `_` means any value; `` fills it with the file's text. A name starting with `_`, like `_ekCA`, is hidden: a helper inside the spec that hl doesn't read.

### mTLS between services

Homepage shows Jellyfin's status. Homepage names the call, Jellyfin names its caller, and hl adds a ghostunnel container to each pod, each side checking the other's identity. Jellyfin's ghostunnel gives Homepage a listener of its own on 9444, forwarding to Jellyfin on 8096 (`target`) only a `GET` of two paths. Homepage's ghostunnel finds that port from Jellyfin's side.

```cue
services: homepage: mtls: calls: jellyfin: {}
services: jellyfin: mtls: {
	target: 8096
	callers: homepage: {port: 9444, get: ["/System/Info/Public", "/Sessions"]}
}
```

### Derived secrets

The key broker, a container hl adds to the SPIRE server's pod, derives secrets from a service's identity: Paperless's secret key and database password, and PocketID's encryption key. They're stored nowhere, and a restore on another host gets the same values.

```cue
services: paperless: secrets: {
	SECRET_KEY: derive: {}
	DB_PASSWORD: derive: {bytes: 24, encoding: "base64"}
}
```

### Single sign-on

Users sign in to Homepage and Paperless through PocketID, with passkeys. Each service proves itself to PocketID with its identity instead of a client secret. PocketID is an ordinary service in the lab; `sso` only needs its URL.

```cue
sso: {issuer: "https://id.example.com", kind: "pocketid"}
services: homepage: https: auth: {
	clientID:        "00000000-0000-4000-8000-000000000004"
	clientAssertion: "spiffe"
}
```

### Files

A file in the spec's directory, embedded as above, written to the service user's `~/.config`, which the container mounts.

```cue
services: homepage: {
	files: "services.yaml": _ @embed(file=homepage/services.yaml, type=text)
	containers: app: volumes: "/app/config/services.yaml": "~/.config/services.yaml:ro"
}
```

### Two containers in a pod

Paperless runs its database beside it, in the same pod. `requires` and `after` start the database first; `user` runs a container as a user other than hl's default.

```cue
services: paperless: containers: {
	app: {
		image: "ghcr.io/paperless-ngx/paperless-ngx:2"
		user:  "1000"
		requires: ["db"]
		after: ["db"]
	}
	db: {
		image: "docker.io/library/postgres:17"
		user:  "999"
	}
}
```

## You need

- [03](../03-two-hosts-vlans/)'s lab, and a third host, `srv02`, an amd64 machine running MicroOS with a TPM 2.0. The Pi needs a TPM add-on board too; `srv01` needs none.
- The certificate authority of the TPMs' endorsement keys, from their maker, in `spire/ek.pem`: it lets the server check that a DevID is in a real TPM. The lab ships stand-ins for it and for the DevIDs in `spire/devid/`, so it compiles; `hl host devid` replaces them with your hosts' own.
- VLANs 30 (`identity`), 40 (`infra`) and 60 (`apps`) on the switch; the firewall letting every VLAN reach `spire-server` on 8081 and 8443, and `pocketid` on 443.
- A publicly readable S3 bucket for the trust bundle, and a key that writes to it, in 1Password.

## Run

```bash
hl host apply srv02
hl host devid pi && hl host devid srv02      # a DevID in each TPM
hl host devid srv01                          # a key and certificate on disk
hl host apply pi srv01 srv02                 # their SPIRE agents
hl apply spire-server
hl apply pocketid homepage jellyfin paperless
```

## Not built yet

- `keybroker` and `spire-entries` built in this repository (decision 04.5 in [DECISIONS.md](../DECISIONS.md)), once it's public: hangar builds them until then.
