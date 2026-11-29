# Decisions

The choices behind the examples, numbered by the lab where each first comes up. Each lab's README lists the ones it needs that aren't built yet.

- **01.1** Explicit `hl.#Lab`, embedded in one line; closed; holds field types, fleet checks, later lab-level blocks.
- **01.2** `host:` on the service.
- **01.3** Two module kinds: host modules (host bundle) and service modules (service bundle). Service modules (and host modules) declare host modules they need on their host. Needs are partial instances, matched to the host's instance by module id (one per host), unified with the host's own declaration; a conflict fails `hl check` naming both sources.
- **01.4** Backups opt-in; `hl check`/`hl plan` warn for named volumes without backup unless acknowledged (`backup: false`, or all in `noBackup`); `hl move` refuses unbacked volumes without `--discard-data`.
- **01.5** Network kinds: podman's default, pasta, when `network` is unset (`ports:` published on the host's address); `macvlan` networks declared in `networks` (VLAN or untagged); `host`, sharing the host's namespace (e.g. Tailscale). Kinds are declared under `networks`, the host's too (`networks: hostnet: host: {}`). On podman's default network, `https`, `mtls`, `wireguard` and `credentials` are refused for now: they need a namespace of the service's own. Lab 01 uses pasta. Fleet check: no two services on a host publish one port. Ports below 1024 refused for now.
- **02.1** `#Secret` is a disjunction of providers behind one Go interface, resolved in a batch; ship `op` and `env`; `file`/`sops` later.
- **02.2** `acme.dns`: typed `cloudflare: {token}` and `cloudflareSTS: {}`, plus a `generic: {provider, env}` fallback. `acme: internal: {}` for Caddy's own CA.
- **02.2b** Neutral `https` (port, domains, routes, acme, auth, http3); `proxy: "caddy" | "traefik"` picks a renderer, lab-wide default; unsupported options fail `hl check`; proxy-only knobs in a sub-block (`caddy: writeIdle`). Sidecar per pod now; a central per-host proxy later, not in the examples.
- **Tailnet**: a `tailnet` service module (`tailscale serve`, `<svc>.<tailnet>.ts.net`), like `tunnel`; shown in an example.
- **02.3** Defaults through pattern constraints, plain CUE.
- **02.4** One restic password per lab, derived per service.
- **02.5** `hl.#Lab.sidecars`: a map of sidecar images with hl's defaults.
- **03.1** VLAN interfaces derived through needs, keyed by VLAN id; the platform names the renderer (`netplan` or `networkmanager`); hosts may declare extra VLANs.
- **03.2** A volume or `backup.repository` names its NFS share (`nfs: {export, ro}`), with the NAS server lab-level; the mount becomes a need on the service's host, keyed by path.
- **03.3** `#Host.cert` dropped; domains are `lego`'s options.
- **03.4** Host modules shared through pattern constraints.
- **04.1** `identity: hl.#SPIRE` lab-level: trust domain, server, release; hl renders the server's service, entries and key broker; `spire.agent` is a need on hosts whose services or host modules use SPIFFE; without `identity`, options needing it fail `hl check`. Services lose `keybroker`/`cloudflareSTS` blocks.
- **04.2** DevIDs by convention from `<devidDir>/<host>.*` (default `spire/devid`), `<host>.next.*` during rotation; read by hl at load and supplied as CUE defaults, so `hosts.<h>.identity.devid` overrides per host. Hosts without a TPM attest with `x509pop` (`hosts.<h>.identity.attest`), shown in lab 04.
- **04.3** mTLS client wiring derived: `calls: <callee>: {}`; local port from the callee's target, SPIFFE ID from identity, address `<callee>.<identity.domain>` (macvlan) or `<host>:<port>` (pasta); overridable; both-ends check in `hl.#Lab`.
- **04.4** `sso: {issuer, kind: *"oidc" | "pocketid"}` lab-level; neutral `https.auth` fields mapped by the proxy renderer; `kind` gates IdP features (SPIFFE client assertions); the IdP stays the lab's own service.
- **04.5** The server is an ordinary `services` entry (host, uid, network), named by `identity.server.service`; hl fills in its containers. `keybroker` and `spire-entries` move into the hl repository, built with ko, defaults in `sidecars`.
- **05.1** Forwarder wiring derived from its `ports`: tunnel addresses from uids under a lab prefix (default `10.99`), peers on both ends. Host-generated public keys reported by the agent and written by hl to `wireguard/<name>.pub`, read as overridable defaults, like DevIDs.
- **05.2** `lego` shares `https`'s `acme.dns` (`cloudflare`, `cloudflareSTS` as a host workload, `generic`). dns01proxy stays the lab's own service; hl exposes the lego instances and their domains for the lab to build its accounts.
- **05.3** cloudflare-sts stays per service, `cloudflareSTS?: url` (SPIFFE ID from identity), which labs running it set once through a pattern constraint.
- **05.4** Lab-level `images: {mirror, publicKey, unsigned}`; hl renders `policy.json` and `registries.d` as a need on hosts with services, and rewrites quadlet images to the mirror; absent, images are pulled as today. The approver lives in hl, cloud-neutral (KMS and bucket by URI: `gcpkms://`/`awskms://`, `gs://`/`s3://`), with an OpenTofu module per cloud (`tofu/gcp/approver`, `tofu/aws/approver`); AWS pulls need an `aws-svid` beside `gcp-svid`.
- **05.5** Lab-level `hlet: {dashboard, readOnly}`; the hlet host module is a need on hosts with services, read-only where listed; `hlet.actions` defaults to `["restart"]`; the dashboard is an ordinary service entry hl fills in, its image from the hl repository; requires identity.
- **05.6** A host's unit as an mTLS caller: `host: {name, unit}`; hl derives its SPIFFE ID and registration entry.
- **02.6** Labs 02 to 05 run on generic servers: `schema.#Ubuntu` (apt, netplan) and `schema.#MicroOS` (transactional, NetworkManager), each with `arch: "arm64" | "amd64"`; `#RaspberryPi` and `#VPS` stay for lab 01 and existing specs. The agent is built for linux/amd64 too. Lab domains are `example.com` throughout.
