# Architecture

> **Note:** this document is vibe-slopped for now: mostly AI-written and not yet reviewed line by line. Where it disagrees with the code, the code is right.

This document covers how `hl` compiles a CUE homelab spec into scoped host and service bundles and reconciles them via `hl-agent`.

## Why

General-purpose tools like pyinfra or Ansible apply the same operations to many hosts, one operation at a time across all of them, each checking state with its own SSH round trips. Hosts running disjoint sets of services mostly wait on each other: a full deploy costs roughly the sum of the hosts, not the max.

`hl` makes the service model the API instead, compiles it locally, and applies it with a fixed number of exchanges per host, however many services the host runs.

## Constraints

- **Rootless podman.** Each service has a dedicated Linux user, lingering, a user systemd manager, user-scoped podman secrets and per-user auto-update timers, in its own network namespace with a macvlan interface.
- **Go.** `hl` is the CLI on the laptop; `hl-agent` is a small static binary on each host.
- **Not every host is a Pi.** A JetKVM runs no services, has no systemd, no sudo and no package manager, and loses its root filesystem on firmware updates. Hosts declare a platform, and nothing in the core assumes one.
- **No secrets in the spec.** Secrets are references, to 1Password or to `hl`'s environment, resolved when `hl` runs and sent only to the host that needs them, or derived by a key broker from the service's SPIFFE ID.

## Overview

```
 laptop                                          host (as root)
┌────────────────────────────────┐             ┌──────────────────────────────┐
│ CUE spec: hosts compose module │             │ hl-agent apply               │
│ instances  ──load──▶ options   │   one SSH   │  diff against manifest       │
│            │                   │ connection  │  dirs, files                 │
│ Go modules render (pure)       │  per host   │  removals in scope           │
│            │                   │ ──────────▶ │  start/restart units         │
│ Bundle + secret/artifact refs  │ tar + JSON  │  write manifest              │
│ 1Password, downloads ──────────│  on stdin   │                              │
└────────────────────────────────┘             └──────────────────────────────┘
```

Four parts:

1. **Spec**: what you write, in CUE. It declares hosts, their platform, which module instances each host gets with which options, and the services each host runs. Defaults, validation and the wiring between instances live here.
2. **Modules**: Go packages, each rendering one concern (lego, an NFS mount, a whole service) into files and units. A module's options are a CUE definition next to its Go code. Pure, no I/O, snapshot-tested.
3. **Core**: the bundle format, the compiler that runs a host's modules, the CLI, transport, secrets and downloads. It knows nothing about JetKVMs, Pis or services.
4. **Agent**: runs on the host as root, reconciles a bundle against the last applied manifest, and reports what it did.

Anything that needs I/O (1Password, downloading a release binary) stays out of the modules: the bundle holds references, and the CLI resolves them before sending.

## The spec

### CUE composes, Go renders

| | CUE | Go code |
|-|-----|---------|
| Defaults | `*"/userdata/lego" \| string`, declared once next to the module | hand-written in constructors |
| Validation | unification: duplicate uids, unknown services and double placement are evaluation errors | hand-written checks |
| Iterating | edit and run, no rebuild | rebuild `hl` per change |
| Inspecting | `cue export . -e hosts.console.modules` shows every resolved option | need a dump command |
| Logic | limited on purpose | anything goes, config drifts into code |
| Cost | another language; error messages can be terse | none |

CUE says which modules a host gets, with which options, and how instances refer to each other. A module's Go code turns its options into files and units. CUE never builds file contents: no templates, no unit files. Logic stays in one language, which has a debugger.

Adding a module means writing Go and a CUE definition, and rebuilding `hl`. Applying a module to another host, changing its options or bumping a pinned release is a CUE edit.

### Layout

```
cue.mod/module.cue           the CUE module github.com/pdeslaur/hl
lab.cue                      package hl: #Lab, a whole spec's fields and its fleet-wide checks
schema/                      package schema: #Host, #Platform, #Secret, #Artifact, #Network, #Exports
modules/<concept>/<impl>/    package <impl>: the module's CUE definitions, next to its Go code
bastions/<provider>/         package <provider>: the bastion's CUE definition, next to its Go code
<spec>/                      your spec, one package embedding hl.#Lab: hosts, networks, services
  <service>/                 data files a service embeds
```

A spec usually lives in another repository, and needs no CUE module file: when neither its directory nor one above it has a `cue.mod/module.cue`, `hl` supplies one that depends on `hl`'s module alone. A spec that depends on other CUE modules has a module file of its own, listing `hl`'s among them:

```cue
// cue.mod/module.cue
module: "example.com/lab@v0"
language: version: "v0.17.0"
deps: "github.com/pdeslaur/hl@v0": v: "v0.0.0"
```

`hl` embeds its CUE module and serves it to the spec itself, whatever version the spec's module file names: the schema is always the one the binary was built with, and no registry is involved. CUE's loader reads modules from disk, so `hl` extracts the embedded files into `$HL_CACHE/cue/`, once per version of its packages. Other dependencies still come from the registry CUE would use without `hl`. Plain `cue` can't resolve `hl`'s packages, as it doesn't know about the embedded module.

A CUE instance holds the files of one directory and its ancestors with the same package name, never its subdirectories. `hl` adds the spec's subdirectories itself, so a spec can group its files in folders, like a service's file beside the files it embeds: it loads each subdirectory holding `.cue` files as CUE would, which resolves its imports and its embeds relative to its files, and adds that directory's own files and imports to the spec's package. Every file in them must be of the spec's package; like CUE's loader, `hl` skips `cue.mod` and names starting with `.` or `_`. Shared definitions are still imported packages (`schema`, `modules/certs/lego`), not files of the spec.

### Schema

Core framework definitions live in `schema/` (`host.cue`, `types.cue`, `exports.cue`); feature-specific lab definitions live alongside their modules (`modules/workloadidentity/spire/lab.cue`, `modules/https/https.cue`, `modules/edge/wireguard/lab.cue`, `modules/storage/nfs/nfs.cue`, `modules/mtls/lab.cue`, `modules/certs/dns.cue`):

```cue
#Platform: {
	arch:       "arm" | "arm64" | "amd64" // GOARCH of the agent; arm is armv7
	stateDir:   =~"^/"                    // agent binary, lock and manifest
	init:       "initd" | "systemd"
	sudo:       *false | bool             // run the agent through sudo
	packages?:  "apt" | "transactional"   // absent: no package manager
	lsm:        "apparmor" | "selinux" | "none" // the security module modules adapt to
	netconfig?: "netplan" | "networkmanager"    // absent: hl leaves the network alone
}

#JetKVM:  #Platform & {arch: "arm", stateDir: "/userdata/hl", init: "initd", lsm: "none"}
#Debian:  #Platform & {stateDir: "/var/lib/hl", init: "systemd", sudo: true, packages: "apt", lsm: "apparmor", netconfig: _}
#Ubuntu:  #Debian & {netconfig: "netplan"}
#MicroOS: #Platform & {stateDir: "/var/lib/hl", init: "systemd", sudo: true, packages: "transactional", lsm: "selinux", netconfig: "networkmanager"}

#Host: {
	platform: #Platform
	ssh: {
		host:     string   // with a bastion, the address it reaches
		user?:    string   // default: User in ~/.ssh/config, then the local user
		bastion?: #Bastion // `provider` names the Go provider in bastions/
	}
	// carries its services' networks: untagged, or <link>.<vlan>, each at most 15 characters
	link: *"eth0" | =~"^[A-Za-z0-9][A-Za-z0-9_.-]{0,14}$"
	shims: [...string]         // untagged networks the host reaches its own services on
	vlans: [...string]         // tagged networks with a VLAN interface beyond its services'
	nas?: {options?: string, tmpfs?: string} // for the NAS shares its services use
	identity?: {...}           // constrained by spire.#HostIdentity in hl.#Lab
	modules: [string]: #Module // instances by name; `module` names the Go module
}

#Secret:   {op: =~"^op://[^/]+/[^/]+/.+"} | {env: =~"^[A-Za-z_][A-Za-z0-9_]*$"}
#Artifact: {url: string, sha256: =~"^[0-9a-f]{64}$", extract?: string}
#Bastion:  {provider: string, ...}

// A network, by its kind: a macvlan on the host's link, untagged or on <link>.<vlan>,
// or the host's own namespace.
#Network: {macvlan: {vlan?: int & >0 & <4095, mtu?: int & >=576 & <=9000}} | {host: {}}
```

### Hosts and module instances

A module's options are a CUE definition next to its Go code, its `module` field the id the Go registry knows it by. `modules/certs/lego/lego.cue`:

```cue
#Lego: {
	module:     "certs.lego"
	home:       *"/userdata/lego" | #Path // a plain absolute path
	initScript: *"S99lego-renew" | =~"^S[0-9][0-9][a-z0-9-]+$"
	domains: [#Domain, ...#Domain]
	email: =~"^[A-Za-z0-9_][A-Za-z0-9._%+-]*@[A-Za-z0-9][A-Za-z0-9.-]*$"
	dns: certs.#ACMEDNS // cloudflare, or generic: a lego provider by its env
	release: schema.#Artifact
	deployHook?: #Path
}
```

A host composes instances, which wire into each other by reference, so the connection is visible in the spec rather than hidden in Go. From the test lab (`testdata/lab/hosts.cue`):

```cue
hosts: [Name=string]: schema.#Host & {
	// A host's certificate names it, in the lab's domain.
	modules: lego?: domains: *["\(Name).example.com"] | [...=~"\\.example\\.com$"]
}

hosts: console: {
	platform: schema.#JetKVM
	ssh: {host: "console.example.com", user: "root"}
	modules: {
		"lego": lego.#Lego & {
			email:      _acme.email
			dns:        (#dns01proxy & {user: "console"}).dns
			release:    _legoARMv7
			deployHook: modules.tls.hook
		}
		tls:       jetkvm.#TLS
		blockHTTP: jetkvm.#BlockHTTP
	}
}
```

CUE details that matter here:

- A field label shadows an import of the same name: `lego: lego.#Lego` refers to itself. Quote the label (`"lego":`) or alias the import.
- A field that only exists through a pattern constraint (`hosts: [Name=string]: …`) can't be referenced by its bare name from a literal; use the full path (`hosts[name].modules.lego.domains`).

### The lab and its checks

A spec embeds `hl.#Lab` (`lab.cue`, package `hl` at the module's root), which types its `hosts`, `networks` and `services`, places each service on the host it names, and holds the fleet-wide checks. Any other top-level field of a spec is hidden; decoding rejects the rest.

```cue
package lab

import "github.com/pdeslaur/hl"

hl.#Lab

services: media: {
	host: "pi01" // a host's services are derived from these
	...
}
```

The checks are unification too, in hidden fields of `#Lab`:

```cue
// Each service runs on a host of the lab.
_placement: {for n, s in services {(n): hosts[s.host] & {}}}

// uids are unique.
_uids: {for n, s in services if s.uid != _|_ {"\(s.uid)": n}}

// Host and service names are disjoint, so a command's argument names one
// or the other.
_names: {
	for n, _ in hosts {(n): "host"}
	for n, _ in services {(n): "service"}
}
```

They also require both ends of each mTLS edge to agree: the callee's `mtls.callers` and the caller's `mtls.calls`.

### Loading

`hl` loads the spec with `cuelang.org/go/cue/load` and validates it with `cue.Concrete(true)`. `Value.Validate` doesn't descend into a package's hidden fields, so each top-level field, hidden ones included, is also validated on its own; otherwise the checks above would never run. The value is encoded as JSON and decoded into the spec's Go structs with unknown fields rejected. Each module instance stays raw JSON until the compiler hands it to its module.

Each module's options exist twice, as a Go struct and as a CUE definition. Decoding rejects a CUE option Go lacks, but only once an instance sets it, and can't notice a Go field CUE lacks: it would silently stay empty. A test in `modules/standard` compares every module's definition with its Go struct in both directions, field by field and kind by kind, and checks that every registered module has a definition and vice versa. It compares each facet's Go struct with its field of `hl.#Service` the same way, and each implementation's with its key there.

## Modules

See [modules/README.md](../modules/README.md) for a guide to writing host modules, facets, and extensions.

```go
type Module interface {
	Render(h Host, b *Builder) error // the receiver's fields are the instance's options
}

type Host struct {
	Name     string
	Platform bundle.Platform
	Link     string
}

// Builder adds to the host's bundle, and rejects a path or unit another
// instance already added.
func (b *Builder) Package(names ...string)
func (b *Builder) User(bundle.User)
func (b *Builder) Dir(bundle.Dir)
func (b *Builder) File(bundle.File)
func (b *Builder) Secret(bundle.PodmanSecret)
func (b *Builder) Unit(bundle.Unit)
```

Every module—host module, facet, implementation, or capability provider—registers itself from its package's `init` (`modules.Register("time.chrony", ...)`, `modules.Register("service.mesh", ...)`, `modules.Register("mesh.tailscale", ...)`); `modules/standard` blank-imports the packages `hl` ships. Every module lives at the path its id names: `modules/<concept>/<implementation>`, such as `modules/time/chrony` for `time.chrony`. The compiler renders a host's instances in the order of their names, then the modules providing what its services need.

**Capabilities** are the API between services and hosts. A module asks its host for capabilities (`modules.Needs`): every service asks for podman, one on a macvlan network for a macvlan, one on a tagged network for its VLAN interface, and one whose volumes or repository are on the lab's NAS for those shares' mounts; a service with a SPIFFE ID, an offsite backup, or a host module whose unit has one (such as `logs.journal`) asks for the SPIRE agent; a facet asks for host modules of its own by name, as restic's backups ask for `restic`. Registered `modules.Provider`s turn those host needs into host modules (`podman`, `netns`, `vlans`, `nas`, `restic`, `spire`), which a spec never declares. Requests for one module must be equal or merge (`modules.Merger`); two contradicting each other fail `hl check`, naming both.

| Module | Renders |
|--------|---------|
| `time.chrony` | chrony, and its whole config: time from `servers` alone, each authenticated with NTS, stepping the clock after a boot and skipping the certificates' date check until the first update, for a Pi without a clock battery; at Ubuntu's `/etc/chrony/chrony.conf` or openSUSE's `/etc/chrony.conf`. On Ubuntu, installing chrony removes systemd-timesyncd |
| `certs.lego` | a lego release; the ISRG roots, on a host without a package manager and so without a CA bundle; `dns.env`, its DNS provider's environment (`certs.#ACMEDNS`: `cloudflare` or `generic`, such as `httpreq` reaching a DNS-01 proxy with a per-host HMAC password); and a renew script; on init.d a renew loop and init script, on systemd a daily `.timer` and a `.service` with a time limit, sandboxed as its own user (`uid`, 1992 by default) that writes only to `<home>/data`, or run as root with a `deployHook` |
| `devices.jetkvm.tls` | a lego deploy hook installing the certificate as the JetKVM's custom TLS certificate, then rebooting |
| `devices.jetkvm.blockHTTP` | an init script rejecting port 80 from the network |
| `vlans` (provided, `modules/network/netplan`, when `netconfig` is `netplan`) | `/etc/netplan/60-vlans.yaml`, a VLAN per tagged network the host's services are on or its `vlans` names, without addresses of its own, `netplan apply` as its trigger; and `/etc/sysctl.d/60-vlans.conf`, which keeps the host from answering ARP or accepting IPv4 and IPv6 on them. The interface of a VLAN that leaves the file is [deleted](#reconciliation-steps) |
| `vlans` (provided, `modules/network/networkmanager`, when `netconfig` is `networkmanager`) | a NetworkManager connection per tagged network (`/etc/NetworkManager/system-connections/<link>.<id>.nmconnection`), loaded and brought up as its trigger; and `/etc/sysctl.d/60-vlans.conf`, which keeps the host from answering ARP or accepting IPv4 and IPv6 on them; for MicroOS and Raspberry Pi OS. The interface of a VLAN whose connection is removed is [deleted](#reconciliation-steps) |
| `podman` (provided, `modules/service/podman`) | podman, podman's API socket and service masked in `/etc/systemd/user` before a service's user exists, and a `user@.service` drop-in delegating `pids`, `memory`, and `cpu` with `MemoryAccounting=yes` (overriding openSUSE MicroOS's defaults) |
| `netns` (provided, `modules/service/netns`) | `netns-pin` (pins a namespace into `/run/hl/<svc>`), `netns-dhclient-script` and its AppArmor override (`lsm: "apparmor"`), or `hl-netns` SELinux policy module (`lsm: "selinux"`) and `macvlan` at boot; with `shims`, a bridge-mode macvlan `shim-<link>` in systemd-networkd |
| `nas` (provided, `modules/storage/nfs`) | a `.mount` unit per share at `/mnt/nas/<share>`, always mounted `nosuid,nodev`, enabled and started (never restarted), ordered before `rpc-statd` stops; optional `tmpfs` mount on read-only roots like MicroOS's `/mnt`; and `nfs-heal.timer` (every 2 minutes) to mount missing shares or heal stale handles and restart affected pods |
| `edge.wireguard.forwarder` | WireGuard (`wg-quick@wg0`) to `peers` (key generated on-host), nftables DNAT firewall with MSS clamping, SSH allowlist, SSH-only fallback firewall when the ruleset fails to load with none live, monthly egress quota with persistence/reset timers, optional daily country-IP allowlist (`allowCountries`), forwarding with `accept_ra = 2` |
| `logs.journal` | `systemd-journal-remote` and a drop-in for `systemd-journal-upload.service` authenticating with an X.509-SVID fetched via `spire-agent` and rotated every 12 hours; on SELinux hosts, the `hl-journal-upload` policy module |
| `restic` (provided, `modules/backup/restic`) | restic, and `restic-succeeded@` / `restic-failed@` units reporting backup results to a Gatus external endpoint when `backup.restic.report` is set |
| `spire` (provided, `modules/workloadidentity/spire`) | the SPIRE agent musl release, config, DevID TPM attestation (`tpm_devid` + `tpm-udev`) or `x509pop` key via `LoadCredential=`, hardened `spire-agent.service` with Workload API socket in `/run/spire/agent/public`, plus `gcp-svid` and `jwt-svid` helpers; on SELinux hosts, the `hl-spire` policy module, which lets containers reach the socket |
| `spire-server` (filled in by `hl.#Lab` from `identity`, `spire.#Server`) | the SPIRE server service (`server.conf` with `tpm_devid` and `x509pop` attestors, optional `jwtIssuer` and S3 `bundlePublisher`), one-shot entry reconciler (`spire.#Entries`), and TPM-sealed `keybroker` sidecar |
| `gpu.udev` | `/etc/udev/rules.d/70-hl-render.rules`, making `/dev/dri/renderD*` `0666` for rootless containers needing GPU access |
| `ssh.sshd` | `/etc/ssh/sshd_config.d/00-hl.conf`: key-only auth, no root login, optional `mldsaHostKey` and `allowUsers`, restarting `ssh.service` / `sshd.service`; removing it restarts the server with the distribution's settings |
| `watchdog.systemd` | `/etc/systemd/system.conf.d/watchdog.conf`, setting `RuntimeWatchdogSec` to `timeout` (a minute by default), so the hardware resets a host whose kernel or systemd hangs; `systemctl daemon-reexec` as its trigger, failing on a host without `/dev/watchdog0` |
| `service` | a whole service from `#Service`: see [Services](#services) |

A module needing a program declares its Debian package with `b.Package(...)`, renamed for openSUSE hosts where names differ. Packages are installed when missing and never removed. Declaring a package on a platform without a package manager fails compilation.

## Services

A service is one instance of the `service` module, whose core options are `service.#Service` (`modules/service/service.cue`). A **facet** adds a feature through a concept field (`backup`, `edge`, `https`, `mesh`, `mtls`, `workloadidentity`), holding shared concept options plus one implementation key (`backup.restic`, `edge.cloudflared`, `edge.wireguard`, `https.caddy`, `mesh.tailscale`, `mtls.ghostunnel`, `workloadidentity.spire`). **Extensions** (`credentials`, `cloudflarests`, `apparmor`, `hlet`) add a direct field of their own to `#Service`. Another Go module can add extensions and host modules of its own, built into a custom `hl` binary: [hl-sample-module](https://github.com/pdeslaur/hl-sample-module) is a template.

Each service is compiled into its own bundle, scoped to the service, so `hl apply media` touches `media`'s files and units only.

`hl.#Lab` types each service as `#Service`, names it by its key, and supplies its network declaration (`net`), `identity`, `sso`, and `nas`. The spec fills in shared defaults via CUE pattern constraints (`testdata/lab/services.cue`, abridged):

```cue
services: [string]: {
	backup: *{
		restic: {
			repository: nfs: {share: "backups", path: "services"}
			password: op: "op://Lab/Secrets/RESTIC_PASSWORD"
		}
	} | false
	https?: auth?: issuer: _pocketid.issuer
}
```

A service behind SSO with traffic routed through a VPN container (`testdata/lab/media.cue`, abridged):

```cue
services: media: {
	uid:     2002
	network: "vpn"
	https: {
		port: 8000
		domains: ["media.example.com"]
		caddy: acme: dns: cloudflareSTS: {}
		auth: {
			clientID:        "00000000-0000-0000-0000-000000000001"
			clientAssertion: "spiffe"
			bypassPaths: ["/ping", "/api/*"]
		}
	}
	secrets: WIREGUARD_KEY: op: "op://Lab/Secrets/Media/WIREGUARD_KEY"
	backup: exclude: ["inter", "vpn"]
	containers: app: {
		image: "ghcr.io/example/media:latest"
		caps: add: ["SETUID", "SETGID"]
		volumes: {
			"/config": "config"
			"/data": nfs: share: "media"
			"/config/settings.json": "~/.config/settings.json"
		}
		requires: ["vpn"]
		bindsTo: ["vpn"] // never runs without the tunnel
		after: ["vpn"]
	}
	containers: vpn: {
		image: "ghcr.io/example/vpn:latest"
		secrets: ["WIREGUARD_KEY,type=env"]
		health: {cmd: "/healthcheck", interval: "5s", retries: 3}
		notify: "healthy"
		upholds: ["app"] // brings the app back after the VPN recovers
		startTimeout: "5min"
	}
}
```

Sidecar images default to `hl`'s built-in choices and can be overridden fleet-wide in CUE:

```cue
sidecars: keybroker: "mirror.example.com/keybroker:latest"
services: [_]: mtls?: ghostunnel: image: "mirror.example.com/ghostunnel:latest"
```

### What a service gets

- **User and network.** A dedicated Linux user and group with the service's `uid` and lingering enabled; a network namespace with a macvlan on `network`, its MAC derived from the UID (e.g., UID 2004 → `b2:3f:d8:00:20:04`), configured by DHCP. Without `network`, the pod uses podman's default network with `ports` published on the host; on `host: {}`, it shares the host's network namespace. `hl.#Lab` prevents port collisions on a host.
- **Quadlet pod.** `.pod`, `.container`, and `.volume` quadlets in the user's systemd manager. Containers default to `user: "10001"`, `caps.drop: ["ALL"]`, `noNewPrivileges`, and `autoUpdate: "registry"` with `Pull=newer`. Supports container dependencies (`requires`, `bindsTo`, `upholds`, `after`), reload signals (`reloadSignal`/`reloads`), `oneshot` containers, and raw `quadlet` overrides. Every generated quadlet is validated through Podman's own quadlet converter during `hl check`.
- **Files, secrets, and credentials.** Embedded data files in `~/.config` (text or `parts` joining text and secrets). User-scoped podman secrets (plain, `parts`, HMAC, bcrypt). `derive: {}` fetches secrets derived from the service's SPIFFE ID from the TPM-backed key broker into a tmpfs env file. `credentials` (`modules/credentials`) decrypts TPM-sealed `systemd-creds` files into `/run/hl/<svc>/credentials` before pod start.
- **Backups (`backup.restic`).** Backs up named volumes (after all facets finish) and `~/.config` every 6 hours into a per-service restic repository, skipping `backup.exclude`. Adds `<svc>-backup.service` and `<svc>-restore@.service`. Supports Gatus reporting (`report`) and daily GCS offsite copies (`offsite`) authenticated via SPIFFE workload identity federation. Services with unbacked named volumes trigger a warning unless `backup: false`.
- **Mesh (`mesh.tailscale`).** Runs a userspace `tailscale` sidecar exposing `https://<svc>.<tailnet>.ts.net` with Tailscale TLS certificates, working even without a macvlan network. Tailscale forwards every port but 443 to the same port on the pod's `127.0.0.1` (the host's, on a `host` network), so peers can bypass `https.auth`, `https.bearer` and `mtls`, and reach every container, unless the tailnet policy limits the node to `tcp:443`. hl warns of a service combining `mesh.tailscale` with any of those, several app containers or a `host` network. It can't see the policy, so the warning stays once the node is limited, or which ports an app opens, so a single container's other ports are exposed without a warning. [Example 02](../examples/02-https-and-backups/README.md#tailscale) shows the policy.
- **HTTPS & Auth (`https.caddy`).** Terminates TLS via Caddy with ACME DNS-01 (`cloudflare`, `cloudflareSTS`, or `generic`) or internal CA. Supports OIDC browser SSO (`https.auth` with `clientSecret` or SPIFFE `clientAssertion`, bypass rules, claim and ID token forwarding, extra scopes, logout) and RFC 9728 JWT bearer auth (`https.bearer`) for non-browser/MCP clients.
- **Edge (`edge.cloudflared`, `edge.wireguard`).** Exposes HTTP domains via Cloudflare Tunnels (`token` or cloudflare-sts `id`) or forwards raw TCP ports over a per-service WireGuard tunnel to a `forwarder` host, with keys generated on-host and public keys synced back to `wireguard/<name>.pub` on apply.
- **Workload identity (`workloadidentity.spire`).** Issues `spiffe://<trust domain>/svc/<name>` via the host's SPIRE agent. Supports direct Workload API mounting (`workloadAPI`) and pre-start JWT-SVID files (`jwtSVID`).
- **mTLS (`mtls.ghostunnel`).** Service-to-service mutual TLS authenticated by SPIFFE ID using ghostunnel sidecars. `hl.#Lab` enforces agreement between `mtls.callers` and `mtls.calls`, and supports HTTP method/path/header-restricted callers via the HTTPS proxy (`https.Limiter`) as well as host-unit callers like `logs.journal`.
- **Extensions (`cloudflarests`, `credentials`, `apparmor`, `hlet`).** cloudflare-sts integration, TPM-sealed credentials, and local AppArmor profile rules. Extensions from other Go modules add their own fields, such as sidecars (see [hl-sample-module](https://github.com/pdeslaur/hl-sample-module)). `hlet` sets what the lab's dashboard may do to a service: for each of its `actions`, the service's bundle holds a root oneshot, `hl-restart@<svc>.service` or `hl-stop@<svc>.service`, running `hl-agent restart|stop --scope <svc>` then, whether it worked or not, `hl-snapshot.service`, and a polkit rule in `/etc/polkit-1/rules.d/` letting the `hlet` user start that unit and nothing else. A service that allows `restart` also gets such a unit and rule for each of its long-running containers, sidecars included: `hl-restart@<svc>:<container>.service`, the container as podman names it, such as `hl-restart@media:media-vpn.service`, running `hl-agent restart --scope <svc> --container <container>`, then the same. It leaves the pod and the other containers running, except those that `requires` or `bindsTo` tie to the one restarted. One-shot containers get none. Before the snapshot, a restart that worked runs `hl-agent wait`, so that the snapshot shows the containers up: a container still starting after 3 minutes shows as up in a later snapshot, up to a minute late, and the restart still counts as done. hlet starts it at `POST /services/<svc>/restart` or `/stop`, or `POST /services/<svc>/containers/<container>/restart`, when the unit exists and the request bears, in `Authorization`, an ID token issued for the client of the dashboard's `https.auth`, with every claim of the lab's `hlet.adminClaims`, such as `groups: "admins"`: the claim is that value, or a list with it. It checks the token itself, with keys it asks the issuer for each time: without `hlet.adminClaims`, `https.auth` or an answer from the issuer, it refuses. The claims are the token's: someone removed from the admins can still act until their token expires, which the issuer sets. It answers `204` once the action worked, `403` when it refused, `409` when another agent holds the lock and `500` when the action failed, with the reason, and logs who asked for what and the outcome. A host that can't reach the issuer refuses every action, such as the one running the issuer on an untagged macvlan network without a shim; `hl restart` still works. The host layer installs polkit; versions before 0.106 ignore these rules, so nothing is allowed there. Every host with services gets `hl-snapshot.service`, run every minute by a timer, writing `hl-agent snapshot` to `/run/hlet/snapshot.json`; `cmd/hlet` serves that snapshot at `GET /snapshot` and an hour of 5-second samples of each service's and container's cgroup and of the host at `GET /stats`, over mTLS accepting the dashboard's SPIFFE ID alone; hl installs it on each of those hosts from its own build, as the `hlet` system user (`hlet.uid`, 1991 by default), listening on every address on `hlet.port` (9450), with an SVID of its own, `spiffe://<trust domain>/host/<host>/hlet`, fetched before each start and renewed by a restart every 12 hours; the dashboard, a service of the lab's named by the lab-level `hlet`, gets `spec.json`: every host with its address and hlet's port, and every service as written with every container of its pod, sidecars included. hl runs `cmd/dashboard` as that service's `app` container, `hlet.image` (`ghcr.io/pdeslaur/hlet-dashboard:latest`, built by `.github/workflows/build.yaml`), with the Workload API and `spec.json` mounted, listening on the service's `https.port`, which it requires; it serves a card per service from it, live from each host's hlet over mTLS with its own SVID, as server-rendered pages with Unpoly (vendored in `internal/dashboard/static`), behind its pod's Caddy and SSO. When the service has `https.auth`, hl has Caddy pass the user's name (`preferred_username`) in `X-Remote-User` and sign out at `/logout`, unless the service sets others, and tells the dashboard both in `DASHBOARD_USER_HEADER` and `DASHBOARD_LOGOUT_PATH`: it shows the name with a sign-out button. With `hlet.adminClaims` too, Caddy passes the user's ID token in `X-Id-Token` (`https.auth.forwardIDToken`, told in `DASHBOARD_TOKEN_HEADER`), signing in with the `groups` scope if that claim is among them, which needs caddy-pocketid 0.6.0 in the sidecar's image. The Restart, Start and Stop buttons then work for the admins: `POST /services/<svc>/restart` or `/stop` on the dashboard, or `POST /services/<svc>/containers/<container>/restart` from the Restart button of a long-running container on the service's page, has it ask the service's hlet with that token, in the background, and the pages follow the action until a snapshot shows the new state, or show why it wasn't done for an hour. One action runs at a time on a service, its containers included. It keeps this in memory only, so a dashboard that restarts itself forgets it. It refuses cross-origin requests and framing, and shows its pages as view-only, saying why, to anyone else, but hlet's checks are what decide. Without `https.auth`, it reads neither header, as any client could set them.

### Fleet-wide data

Some services need data from across the fleet (e.g., `dns01proxy` needs one account per host running `lego`; `spire-server` needs an entry per workload). CUE computes these via comprehensions over `hosts` and `services` and passes them as normal options, keeping modules isolated to their own options and host—for example `(lego.#Instances & {"hosts": hosts}).out` in `testdata/lab/dns01proxy.cue`, and `spire.#Entries` in `hl.#Lab`.

## Platforms

| | `schema.#Debian` | `schema.#Ubuntu` | `schema.#MicroOS` | `schema.#JetKVM` |
|-|------------------|------------------|-------------------|------------------|
| Architecture | host-specified | host-specified | host-specified | `linux/arm/v7` |
| Access | SSH, then sudo | SSH, then sudo | SSH, then sudo | SSH as root (Developer Mode) |
| Init | systemd | systemd | systemd | BusyBox init (`/etc/init.d/S*`) |
| Packages | `apt` | `apt` | `transactional-update` (reboot) | none (binaries ship in bundle) |
| Security module | AppArmor | AppArmor | SELinux | none |
| Network config | `netplan` or `networkmanager` | `netplan` | `networkmanager` | unmanaged |
| Persistent storage | full filesystem | full filesystem | all except read-only root | `/userdata` only |
| File transfer | stdin over SSH exec | same | same | same (no `sftp-server` needed) |
| Agent state | `/var/lib/hl` | `/var/lib/hl` | `/var/lib/hl` | `/userdata/hl` |
| Services | yes | yes | yes | no |

Platforms are operating systems, not hardware: a Raspberry Pi running Ubuntu is `schema.#Ubuntu & {arch: "arm64"}`, and one running Raspberry Pi OS is `schema.#Debian & {arch: "arm64", netconfig: "networkmanager"}`.

On `#MicroOS`, `transactional-update` installs packages into a new snapshot that activates on reboot. When packages are installed or `/run/reboot-needed` exists, `hl-agent` exits with status `75`; `hl host apply` prompts to reboot, waits for a new boot ID over SSH, and continues applying.

On `#JetKVM`, because `hl-agent`'s state lives in `/userdata`, a firmware update that wipes `/etc/init.d` shows up as drift (`restore`) in `hl host plan`, and `hl host apply` writes everything back.

## Bundle

What the compiler produces for one scope of a host, with secrets and downloads still as references:

```go
type Bundle struct {
	Host     string
	Scope    string   // "host" for the host layer, or a service name
	Platform Platform // Arch, StateDir, Init, Sudo
	Packages []string // Debian names (remapped on openSUSE), installed when missing
	Users    []User   // name, uid, gid, home, shell, linger; removed only by hl remove --purge
	Dirs     []Dir    // path, owner "user:group", mode; parents are 0755
	Files    []File
	Secrets  []PodmanSecret // {User, Name, Unit, Parts []Part}: user-scoped podman secret
	Units    []Unit         // in order, across managers
}

type File struct {
	Path, Owner string
	Mode        Mode
	Unit        string    // acted on when the file changes; "" for none
	Reloads     *Manager  // daemon-reload this manager when the file changes
	Trigger     []string  // command run once as root when contents change
	Interfaces  []string  // VLAN interfaces it defines, deleted once no file does
	Parts       []Part    // literal text and secrets, or
	Artifact    *Artifact // a downloaded file
}

type Part struct {
	Text   string
	Secret *Secret // {Ref, HMAC, Bcrypt, Dotenv}: optional HMAC-SHA256 and deterministic bcrypt, then quoting for lego's env file
}

type Unit struct {
	Manager       Manager  // {Init, User}; User "" is the system manager
	Name          string
	OnChange      OnChange // Restart, or Start for units whose start re-applies everything
	Enable        bool     // enable at boot; quadlet units are enabled by their [Install]
	IgnoreFailure bool     // log a failed start instead of failing the apply
	Main          bool     // what restarting the scope restarts: a service's pod
}
```

Files containing secrets are marked sensitive: their values never appear in logs, diffs, or snapshots, and diffs compare `REDACTED` forms stored in the manifest. Before sending, the CLI resolves all secrets for a host in one batch, fetches and verifies artifacts in `$HL_CACHE`, reduces files to SHA-256 hashes, and streams only needed blobs.

## Agent

`hl-agent` is a standalone static binary (no CUE, no 1Password SDK, no SSH client; ~5.4 MB for armv7). `go generate ./internal/agentbin` cross-compiles it for `linux/arm64`, `linux/amd64`, and `linux/arm/v7`, and `hl` embeds all three.

An apply takes three exchanges over one SSH connection per host (two for `hl plan`):

1. **Bootstrap**: `uname -m` and check for `<stateDir>/bin/hl-agent-<sha256>`, its contents against that hash, and the link `<stateDir>/bin/hl-agent` to it. If any is missing or wrong, stream the binary over stdin (`sh` + `cat`), check its hash, as a dropped connection leaves part of it, atomically rename into place, point the link at it, and remove older versions. Units running the agent, such as `hl-snapshot.service`, name the link.
2. **Manifest**: `hl-agent manifest` returns the current on-disk SHA-256, owner, and mode of the requested paths, and nothing else, so the CLI transfers only changed blobs.
3. **Apply**: `hl-agent apply` reads a tar stream on stdin (`bundles.json` + `blobs/<sha256>`), executes under `sudo -n` if required, returns a JSON report per bundle on stdout, and streams JSON log lines on stderr.

### Reconciliation steps

Reconciliation runs under a single exclusive lock on `stateDir`. Every bundle in the exchange is planned before anything mutates disk:

1. **Packages & requirements**: query installed packages once (`dpkg-query` / `rpm -qa`), install missing ones (or exit `75` on MicroOS pending reboot), and check minimum binary versions (e.g., `podman >= 5.7.0`).
2. **Users**: create missing users/groups (failing on UID/GID mismatch), enable lingering, and wait for `user@<uid>.service`.
3. **Plan**: classify each path as `create`, `restore`, `update`, `adopt`, `record`, or `remove` (scoped so a service apply never touches host files, and supporting scope handovers within one exchange).
4. **Dirs**: create directories and set owner/mode, creating missing parents owned by the target owner.
5. **Files**: stream blobs to `<path>.hl-tmp` verifying SHA-256; only after all blobs arrive intact are ownership, mode, and atomic rename applied. Before the first rename, the units to restart are recorded in `manifest.json`, so an apply that ends early still owes their restarts.
6. **Removals**: stop and disable removed units in scope, then delete removed files. A system unit that hl neither enabled nor wrote a unit file for is the distribution's, such as the SSH server `ssh.sshd` configures: it's never stopped, but restarts right after its files are deleted, back on the distribution's settings. If one of them can't be deleted, the apply fails without restarting it. A file in `/etc/apparmor.d/local/` is emptied instead of deleted, since its profile may fail to load without it, and the profile is reloaded with `apparmor_parser -r` right away; if the profile itself is gone, the file is deleted. Deleting `gpu.udev`'s rule reloads udev right away and has it reapply the distribution's mode to the render nodes; programs that already have one open keep their access until they close it. A rule letting hlet start a unit is deleted before the unit's file, and polkit stopped in between, which D-Bus starts again with the rules left: without the file, the rule would let hlet create a root unit of that name. If either step fails, the unit's file stays, and the next apply tries again. When VLANs leave netplan's file or lose their NetworkManager connection, `netplan apply` or `nmcli connection reload` runs right away, then `ip link delete` for each of their interfaces still there, whether or not a deployed service uses it ([the order to apply in](operations.md#removing-a-vlan-from-a-host)). Only interfaces the previous version of hl's file named are deleted. A failed deletion fails the apply, naming the interface; the next apply doesn't retry it, so delete it by hand. An empty bundle removes the entire scope (`hl remove`).
7. **Podman secrets**: inspect `hash` labels, update changed secrets via `podman secret create --replace` (in memory, never on disk), and prune removed `hl`-managed secrets after units run.
8. **Manifest**: write `manifest.json` before starting units so failures never leave written files untracked. It keeps the restarts still owed, other scopes' included, except those of units that left their bundle.
9. **Reload & quadlet check**: run `daemon-reload` once per modified manager and per manager of a unit owed a restart, remove purged users (`--purge`), and dry-run the host's `podman-user-generator` before starting units.
10. **Triggers**: run root trigger commands (e.g. `netplan apply`, `apparmor_parser -r`) for changed files.
11. **Units**: enable requested units, restart changed units and those an earlier apply still owed a restart (`OnChange: Restart`), and start the rest—host layer first, then services concurrently, retrying transient failures up to one minute while peer hosts converge. Each restart is cleared from the manifest once it succeeds; until then, plans list it and applies try it again. With `HoldMain`, a service's pod and containers are left alone and no restart is recorded for them: `run-stopped` starts the pod later, which also clears any restart already owed.

Other agent subcommands: `status`, `restart` and `stop` (of the scopes on stdin, or of `--scope`'s; `restart --scope` with `--container` restarts that container alone), `wait` (until none of the containers of `--scope`'s service is starting, one fails or is being retried, or 3 minutes pass; it doesn't take the lock), `run-stopped` (used by `hl backup`, `hl restore`, `hl move`), `devid` (generates TPM-bound DevID keys via `/dev/tpmrm0`), and `snapshot` (each service's units and containers for hlet, as allow-listed fields of `systemctl show` and `podman inspect`, to stdout or `--out FILE`, replaced whole, mode 0640, group of its directory; a service whose queries take over 20 seconds, or print over 1 MiB, gets an error instead of holding up the others). A command that needs the lock doesn't wait for it: it exits `76` when another agent holds it.

## Code layout

```
go.mod                Go module github.com/pdeslaur/hl
cue.go                hl's embedded CUE module
agentbins.go          registers a custom hl binary's own hl-agent and hlet builds
lab.cue               hl.#Lab
facets.cue            hl.#Service: service.#Service plus facets and extensions
pod/                  a service's pod, rendered as quadlets
cli/                  CLI (cobra), which custom hl binaries also call; registers the built-in bastions
cli/testing/          fakes a lab's hosts for tests of the CLI's commands
cmd/hl/               thin entrypoint: imports the standard modules, calls cli.Main
cmd/hl-agent/         on-host agent's thin entrypoint: calls command.Run
cmd/hlet/             serves its host's snapshot and live samples to the dashboard, and acts on services for it
cmd/dashboard/        the lab's dashboard, live from each host's hlet
schema/               core CUE schema (host.cue, types.cue, exports.cue)
bundle/               Bundle, File, Unit, Platform (stdlib only)
modules/              Module, Builder, Facet, Concept, Provider, Register, Decode
modules/standard/     built-in module imports and Go/CUE option parity tests
modules/moduletest/   checks a module's Go type against its CUE definition
modules/service/      core service module plus podman and netns host modules
modules/<concept>/    concept shared options, interfaces, and lab CUE schemas
modules/<concept>/<impl>/
                      implementation Go code, CUE definitions, templates/
bastions/             Bastion, Register, Decode, and Go/CUE option tests
bastions/<provider>/  bastion provider Go code and CUE definition
internal/spec/        spec structs, CUE loading and validation
internal/compile/     host/service compilation and .txtar golden snapshots
internal/wire/        agent protocol: Resolved, Manifest, Report, tar (stdlib only)
internal/agent/       reconcile, fs, users, units, packages, initd/systemd drivers
internal/agent/command/
                      hl-agent's commands (stdlib flag)
internal/agentbin/    embedded cross-compiled agent binaries
internal/hlet/        hlet's server, its actions on services and live sampling of the host and its services
internal/dashboard/   dashboard server, views, templates and static files
internal/httpserver/  serves HTTP for hlet and the dashboard, and lets requests finish on stopping
internal/svidtest/    issues SVIDs for tests of hlet and the dashboard
internal/transport/   SSH and local command execution
internal/console/     terminal slog handler
internal/secrets/     1Password and env providers, HMAC and bcrypt derivation
internal/dotenv/      quoting for lego's env file
internal/devid/       TPM DevID key creation and self-signed certificates
internal/artifact/    download, SHA-256 verification, cache
internal/deploy/      materialize, agent install, protocol exchanges, report output
internal/version/     version comparison for the programs hl needs (stdlib only)
testdata/lab/         synthetic homelab compiled by golden tests
examples/             six progressive example labs
```

## Limits

- **Cross-instance references are strings.** A file names the unit it restarts, and one host module points at another's path by string; typos surface at `hl check` rather than CUE evaluation. The `service` module manages its internal links in Go.
- **Host-layer unit order follows instance names.** Fine for independent init scripts; systemd units declare their own ordering.
- **`hl apply <svc>` doesn't check whether the host layer was applied.** Services rely on host-layer prerequisites (DHCP scripts, VLANs, NAS mounts) being applied via `hl host apply`.
- **CUE packages are embedded, not published.** Only `hl` resolves `github.com/pdeslaur/hl/...`, so standalone `cue export` / `cue vet` won't resolve them outside this repository.
