# hl: a homelab framework

Design notes for `hl` (short for "homelab"), the purpose-built tool that replaced
pyinfra. It lives in `hl/` as if it were its own repository: its own Go module,
with the homelab spec it deploys in `homelab/` beside it.

## Why

pyinfra is built to apply the same operations to many hosts. By default it runs one
operation on every host in parallel, waits for all of them, then moves on
(`pyinfra/api/operations.py`, `run_ops` → `_run_single_op`). Our hosts run disjoint
sets of services, so they rarely share an operation and mostly wait on each other: a
full deploy costs roughly the sum of both hosts, not the max. On top of that, each
operation checks state with its own SSH round trips.

What this repo actually encodes is a **service model**: a service is a pod with its
own network identity on a VLAN, running as its own Linux user, with a TLS sidecar,
optional SSO, scoped secrets, backed-up volumes, a health check and auto-updates.
`hl` makes that model the API, compiles it locally, and applies it over one SSH
connection per host, with a fixed number of exchanges regardless of how many
services the host runs.

## Constraints

- **Rootless podman stays.** Each service keeps a dedicated Linux user, lingering, a
  user systemd manager, user-scoped podman secrets and per-user auto-update timers.
  The per-service network namespace with a macvlan interface stays too.
- **Written in Go.** `hl` is the CLI on the laptop; `hl-agent` is a small static
  binary on each host.
- **Host bootstrap moves to `hl`.** Packages, netplan, NFS mounts, restic, Cockpit
  certificates and the dhclient script/AppArmor override all become part of the same
  bundle. pyinfra goes away entirely.
- **Not every host is a Pi.** The JetKVMs run no services, have no systemd, no sudo
  and no package manager, and lose their root filesystem on firmware updates. Hosts
  declare a platform, and nothing in the core assumes one.
- **No secrets in the repo.** Secrets are 1Password references resolved at apply time
  and only sent to the host that needs them.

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

1. **Spec**: what we write, in CUE. It declares hosts, their platform, and which
   module instances each host gets with which options. Defaults, validation and the
   wiring between instances live here.
2. **Modules**: Go packages, each rendering one concern (lego, a pod, a Caddy
   sidecar) into files and units. A module's options are a CUE definition next to
   its Go code. Pure, no I/O, snapshot-tested.
3. **Core**: the bundle format, the compiler that runs a host's modules, the CLI,
   transport, secrets and downloads. It knows nothing about JetKVMs, Pis or services.
4. **Agent**: Go, runs on the host as root. Reconciles a bundle against the last
   applied manifest and reports what it did.

Anything that needs I/O (1Password, downloading a release binary) stays out of the
modules: the bundle holds references, and the CLI resolves them before sending.

## Spec in CUE

### CUE composes, Go renders

| | CUE | Go code |
|-|-----|---------|
| Defaults | `*"/userdata/lego" \| string`, declared once next to the module | hand-written in constructors |
| Validation | unification: duplicate uids, unknown services and double placement are evaluation errors | hand-written checks |
| Iterating | edit and run, no rebuild | rebuild `hl` per change |
| Inspecting | `cue export ./homelab -e hosts.kvm01.modules` shows every resolved option | need a dump command |
| Logic | limited on purpose | anything goes, config drifts into code |
| Cost | another language; error messages can be terse | none |

The split is: **CUE composes, Go renders.** CUE says which modules a host gets,
with which options, and how instances refer to each other. A module's Go code turns
its options into files and units. CUE never builds file contents: no templates, no
Caddyfiles, no unit files. Logic stays in one language that has a debugger.

Adding a module means writing Go and a CUE definition, and rebuilding `hl`.
Applying a module to another host, changing its options or bumping a pinned release
is a CUE edit.

### Layout

```
cue.mod/module.cue          one CUE module for the repo: github.com/pdeslaur/home-infra
hl/schema/                  package schema: #Host, #Platform, #Secret, #Artifact, #Network
hl/modules/<name>/          package <name>: the module's CUE definitions, next to its Go code
homelab/                    package homelab: our spec
  hosts.cue                 hosts and their module instances
  acme.cue                  ACME email, dns01proxy endpoint, pinned lego release
  networks.cue
  checks.cue                fleet-wide invariants
```

A CUE instance contains the files of one directory and its ancestors with the same
package name, never its subdirectories. Shared definitions are therefore imported
packages (`hl/schema`, `hl/modules/lego`), not files under `homelab/`.

CUE modules can only depend on each other through a registry, so the CUE packages
under `hl/` belong to the repository's CUE module rather than one of their own.
Extracting `hl` would mean publishing them.

### Framework schema

```cue
package schema

#Platform: {
	arch:     "arm" | "arm64" // GOARCH of the agent; arm is armv7
	stateDir: =~"^/"          // agent binary, lock and manifest
	init:     "initd" | "systemd"
}

#JetKVM:      #Platform & {arch: "arm", stateDir: "/userdata/hl", init: "initd"}
#RaspberryPi: #Platform & {arch: "arm64", stateDir: "/var/lib/hl", init: "systemd"}

#Host: {
	platform: #Platform
	ssh: {
		host:  string
		user?: string // default: User in ~/.ssh/config, then the local user
	}
	// Certificate the host obtains through dns01proxy for its own UI.
	cert: domains: [...string]
	services: *[] | [...string]
	if platform.init == "initd" {services: []} // services run under systemd
	// Module instances by name; `module` names the Go module that renders each.
	modules: [string]: {module: string, ...}
}

#Secret:   {op: string} // relative to op://Personal/HomeInfra/
#Artifact: {url: string, sha256: =~"^[0-9a-f]{64}$", extract?: string}
```

### A module's options

`modules/lego/lego.cue`, next to `lego.go`:

```cue
package lego

import "github.com/pdeslaur/home-infra/hl/schema"

#Lego: {
	module:     "lego"
	home:       *"/userdata/lego" | =~"^/"
	initScript: *"S99lego-renew" | =~"^S[0-9][0-9][a-z0-9-]+$"
	domains: [string, ...string]
	email: string
	dns01proxy: {url: string, user: string, key: schema.#Secret}
	release: schema.#Artifact
	deployHook?: =~"^/"
}
```

The `module` value is the id the registry knows the Go module by.

### Composition

```cue
package homelab

import (
	"github.com/pdeslaur/home-infra/hl/schema"
	"github.com/pdeslaur/home-infra/hl/modules/jetkvm"
	"github.com/pdeslaur/home-infra/hl/modules/lego"
)

hosts: [Name=string]: schema.#Host & {
	cert: domains: *["\(Name).philde.net"] | [...=~"\\.philde\\.net$"]
}

for name in ["kvm01", "kvm02"] {
	hosts: (name): {
		platform: schema.#JetKVM
		ssh: {host: "\(name).philde.net", user: "root"}
		modules: {
			"lego": lego.#Lego & {
				domains:    hosts[name].cert.domains
				email:      _acme.email
				dns01proxy: _acme.dns01proxy & {user: name}
				release:    _legoARMv7
				deployHook: modules.tls.hook
			}
			tls:       jetkvm.#TLS
			blockHTTP: jetkvm.#BlockHTTP
		}
	}
}
```

Instances wire into each other by reference (`deployHook: modules.tls.hook`), so the
connection is visible in the spec rather than hidden in Go.

CUE details that matter here:

- A field label shadows an import of the same name: `lego: lego.#Lego` refers to
  itself. Quote the label (`"lego":`) or alias the import.
- A field that only exists through a pattern constraint (`hosts: [Name=string]: …`)
  can't be referenced by its bare name from a literal; use the full path
  (`hosts[name].cert.domains`).

### Fleet-wide checks

```cue
// checks.cue: what services.check_inventory() does today, as unification.

// Every enabled service exists: referencing a missing one is an evaluation error.
_enabled: [for _, h in hosts for s in h.services {services[s]}]

// Each service runs on exactly one host: a second host for the same key conflicts.
_placement: {for hn, h in hosts for s in h.services {(s): hn}}

// Every defined service is enabled somewhere.
_orphans: {for n, _ in services {(n): _placement[n]}}

// Host and service names are disjoint, so a command argument names one or the other.
_names: {
	for n, _ in hosts {(n): "host"}
	for n, _ in services {(n): "service"}
}
```

The uid check (`_uids: {for n, s in services {"\(s.uid)": n}}`) joins these once
services have uids.

### Loading

Go loads `homelab/` with `cuelang.org/go/cue/load` and `cuecontext`, then validates
with `cue.Concrete(true)`. `Value.Validate` doesn't descend into a package's hidden
fields, so each top-level field, hidden ones included, is also validated on its own;
otherwise the checks above would never run. The value is encoded as JSON and decoded
into the spec's Go structs with unknown fields rejected. Each module instance stays
raw JSON until the compiler hands it to its module.

Each module's options exist twice, as a Go struct and as a CUE definition. Decoding
rejects a CUE option Go lacks, but only once an instance sets it, and can't notice a
Go field CUE lacks: it would silently stay empty. A test in `modules/registry`
loads every module definition and compares it with its Go struct in both
directions, field by field and kind by kind, and checks that every registered module
has a definition and vice versa.

## Modules

```go
// modules
type Module interface {
	Render(h Host, b *Builder) error // fields are the instance's options
}

type Host struct {
	Name     string
	Platform bundle.Platform
}

type Table map[string]func() Module

func (t Table) Decode(raw json.RawMessage) (Module, error) // strict

// Builder adds dirs, files and units to the host's bundle and rejects a
// path or unit already added by another instance.
func (b *Builder) Dir(bundle.Dir)
func (b *Builder) File(bundle.File)
func (b *Builder) Unit(bundle.Unit)
```

```go
// modules/registry
var Modules = modules.Table{
	"lego":             func() modules.Module { return new(lego.Lego) },
	"cockpit.tls":      func() modules.Module { return new(cockpit.TLS) },
	"jetkvm.tls":       func() modules.Module { return new(jetkvm.TLS) },
	"jetkvm.blockHTTP": func() modules.Module { return new(jetkvm.BlockHTTP) },
	"netplan":          func() modules.Module { return new(netplan.Netplan) },
	"netns":            func() modules.Module { return new(netns.Netns) },
	"nfs":              func() modules.Module { return new(nfs.NFS) },
	"restic":           func() modules.Module { return new(restic.Restic) },
	"service":          func() modules.Module { return new(service.Service) },
}
```

The registry is an explicit table: every module is in this repo and this binary, so
there's nothing to gain from self-registration.

The compiler renders a host's instances in the order of their names. A module
embeds its templates (`text/template`) and data files, and renders only from its
options and the host's name and platform. Secrets stay `bundle.Secret` references;
downloads stay `bundle.Artifact` references.

| Module | Renders |
|--------|---------|
| `lego` | lego release, ISRG roots, dns01proxy credentials and renew script; on init.d a renew loop and the init script starting it, on systemd a `.service` and a `.timer` running it a minute after it starts and daily (restarted on change) |
| `jetkvm.tls` | deploy hook installing the certificate as the JetKVM's custom TLS certificate, then rebooting |
| `jetkvm.blockHTTP` | init script rejecting port 80 from the network (started again on change) |
| `service` | a whole service from `#Service`: user and linger, `~/.config` directories, netns holder and ready path/service (user manager), network, DHCP, netns bind, backup and restore units (system manager) with the service's own restic repository and derived password in `/etc/restic-<svc>.env`, its backup initializing and pruning it, `.pod`, `.container` and `.volume` units, data files in `~/.config` (text, or parts joining text and secrets), podman secrets (a 1Password field, or parts joining fields and text; a part may be an HMAC of a field or its bcrypt hash), secrets the key broker derives from the service's SPIFFE ID (`derive`, alone or joined with text: a `<svc>-secrets` oneshot container outside the pod, in the host's network, part of the pod and required by it, fetches them as the service's SVID into env files in `/run/user/<uid>/secrets`, which containers listing them as `type=env` secrets read through `EnvironmentFile=`; it reads its settings from `~/.config/keybroker.env`, and implies `spiffe`), `.nobackup` markers for volumes restic skips, an AppArmor local profile (reloaded by a file trigger), Caddy sidecar with optional SSO or routes to other ports (its OIDC client authenticated by a secret, as a podman secret, or by the service's JWT-SVID, through the Workload API, which implies `spiffe`; header bypasses and injected headers as secret parts of the Caddyfile), container health checks and dependencies, auto-update drop-in, `Pull=newer` for registry images, podman's API socket and service masked by empty unit files |
| `netplan` | `/etc/netplan/60-vlans.yaml` with a VLAN per tagged network, `netplan apply` as its trigger |
| `netns` | `/usr/local/sbin/netns-pin`, with which `service`'s network units pin a namespace into root-owned `/run/hl/<svc>` after checking the PID its user wrote; `/usr/local/sbin/netns-dhclient-script`, which its DHCP units run, and its AppArmor override (`apparmor_parser -r` trigger); `isc-dhcp-client`; for each link in `shims`, a bridge-mode macvlan `shim-<link>` in systemd-networkd (`.netdev`, `.network`, a drop-in attaching it to netplan's `10-netplan-<link>.network`, `networkctl reload` triggers) with its own DHCP and SLAAC addresses and no default route, and `arp_ignore=1` for it; the DHCP script of each service on an untagged network routes the service's addresses through it, as the link can't reach its own macvlans |
| `nfs` | a `.mount` unit per NAS share, enabled and started (never restarted: the share is in use); `nfs-common` |
| `restic` | `restic-succeeded@` and `restic-failed@` units the backups run on success or failure, pushing the result to a Gatus external endpoint when `report` is set, from `/etc/restic-report-env`, which only root reads; `curl` with `report` |
| `cockpit.tls` | lego deploy hook copying the certificate into `/etc/cockpit/ws-certs.d` and restarting Cockpit if it runs |
| `spire.agent` | the SPIRE agent from a pinned release, its config and the host's x509pop certificate and key (root-only, handed over with `LoadCredential=`); a `spire-agent` system user (uid 1990: the system bus refuses dynamic users); a hardened `spire-agent.service`, its data in `/var/lib/spire-agent` and the Workload API socket in `/run/spire/agent/public` (restarted on change) |
| `spire.#Entries` | CUE only, no Go: the registration entries of the services that set `spiffe`, for the reconciler in the server's pod; each parented on its host's agent and selecting `systemd:id:user@<uid>.service` |

The host modules replaced pyinfra's `deploys/` one for one, as small modules like
the JetKVM's. A module needing a program declares its Debian package with
`b.Package(...)`: `service` declares `podman`, `isc-dhcp-client` and `restic`.
Packages aren't removed, so a package nothing declares any more stays installed;
`acl`, which pyinfra installed and nothing uses, is one. Declaring a package on an
init.d host fails compilation: the JetKVM has no apt.

Differences from what pyinfra deployed:

- **Mount points aren't declared.** systemd creates a missing mount point, and a
  declared directory with a mode would be chmod'ed after mounting, i.e. the NFS
  share's root.
- **Cockpit's certificate comes from the `lego` module**, the downloaded release
  instead of Debian's `lego`, keeping its state in `/var/lib/lego` instead of
  `/etc/lego`. pyinfra's renewal (`cockpit-cert-renew` units and script,
  `/etc/lego`, Debian's `lego`) was removed by hand, since hl never removes what it
  didn't write.

Not carried over: the `forward_claims` SSO option, which no service used, and
removing a stray `.nobackup` from a backed-up volume. hl removes the markers it
manages when a volume stops skipping backups. A module is a CUE and Go change; a
building block is a core and agent change.

### Services

A service is what we write most, so its interface is the one that matters:

```cue
services: matrix: {
	uid:     2004
	network: "dmz"
	https: {
		port: 6167
		domains: ["matrix.philde.net"]
		tunnel: token: op: "Matrix/TUNNEL_TOKEN"
	}
	monitor: path: "/_matrix/client/versions"

	containers: app: {
		image: "ghcr.io/matrix-construct/tuwunel:latest"
		noNewPrivileges: false
		volumes: {
			"/var/lib/tuwunel":       "db"
			"/var/lib/tuwunel/media": "/mnt/nas/containers/matrix/media"
		}
		env: {
			TUWUNEL_SERVER_NAME: "matrix.philde.net"
			TUWUNEL_PORT:        "\(https.port)"
			// ...
		}
	}
}
```

SSO, a data file, a NAS path and a tmpfs, from `services/sonarr.py` (as
`homelab/sonarr.cue`):

```cue
services: sonarr: {
	uid:     2012
	network: "mullvad"
	https: {
		port:    8989
		domains: ["sonarr.philde.net"]
		auth: {
			clientID:     "06c23ca4-80f0-4d5f-9a45-b04866fcd48c"
			clientSecret: op: "Sonarr/OIDC_CLIENT_SECRET"
			bypassPaths: ["/ping", "/api/v3/*"]
		}
	}
	files: "config.xml": _ @embed(file=sonarr/config.xml, type=text)
	containers: app: {
		image: "lscr.io/linuxserver/sonarr:latest"
		caps: add: ["SETUID", "SETGID"]
		env: TZ: "America/Los_Angeles"
		mounts: ["type=tmpfs,destination=/run,chown=true"]
		volumes: {
			"/config":            "config"
			"/data":              "/mnt/nas/family/Media"
			"/config/config.xml": "~/.config/config.xml"
		}
	}
}
```

Container dependencies, abridged from `homelab/transmission.cue`. The torrent
client must never run without gluetun's tunnel:

```cue
services: transmission: containers: {
	vpn: {
		image: "ghcr.io/qdm12/gluetun"
		health: {
			cmd:         "/gluetun-entrypoint healthcheck"
			interval:    "5s"
			timeout:     "5s"
			startPeriod: "10s"
			retries:     3
		}
		notify:  "healthy"
		upholds: ["app"]  // bring the client back after gluetun recovers
		// A failed WireGuard handshake costs ~40s before gluetun retries.
		startTimeout: "5min"
	}
	app: {
		image:   "lscr.io/linuxserver/transmission:latest"
		requires: ["vpn"]
		bindsTo:  ["vpn"]
		after:    ["vpn"]
	}
}
```

A container whose app re-reads its config on a signal sets `reloadSignal`, which
`systemctl reload` sends it through `podman kill`. Another container listing it in
`reloads` has it reloaded each time that one starts, after systemd considers it
started, such as once it has written a file the app reads: an `ExecStartPost=`
queuing the reload with `--no-block`, since the app may itself wait, through
`after`, for that container to start, and ignoring an app that isn't running.
The app keeps running while the other restarts, where `bindsTo` would restart it.

The module checks references when it renders, so `hl check` catches them:
container dependencies and `reloads` must name another container of the service, the latter setting `reloadSignal` (a typo like
`bindsTo: ["vnp"]` fails rather than leaving a unit waiting forever on
`transmission-vnp.service`), a container's secrets must be the service's, and
`noBackup` must name a volume a container mounts, and a container setting `workloadAPI` needs `spiffe`. Secure defaults (`user: "10001"`, `caps.drop: ["ALL"]`, `noNewPrivileges`,
`autoUpdate: "registry"`) come from the schema; gluetun opts out of the user,
`caps.drop` and `noNewPrivileges` defaults, as it did under pyinfra. `health` is
podman's view of a container; `monitor` is Gatus's view of the service from outside. `https.tunnel` adds a cloudflared sidecar, `<name>-cloudflared`: with `token`, reading the tunnel's token from the podman secret `<name>-tunnel-token`, the tunnel's routes living in Cloudflare; with `id`, a locally-managed tunnel, running [cloudflared-svid](https://github.com/pdeslaur/hangar/tree/main/cmd/cloudflared-svid), which gets the tunnel's credentials from cloudflare-sts (`cloudflareSTS`) for the profile `<spiffeID>:tunnel` onto a tmpfs, with a rendered `~/.config/cloudflared.yml` sending each of `https.domains` to the Caddy sidecar. `smtp` adds [smtp-relay](https://github.com/pdeslaur/hangar/tree/main/cmd/smtp-relay), `<name>-smtp`, on `127.0.0.1:2525` without authentication, sending through cloudflare-sts as `<spiffeID>:email`. `matrix` adds [matrix-relay](https://github.com/pdeslaur/hangar/tree/main/cmd/matrix-relay) as the container `relay`, on `127.0.0.1:8090`, logging in through tuwunel-svid-sts in `matrix.sts.service`'s pod, which it adds to `calls`; its crypto store is the volume `relay`. The schema adds both, so hl renders them as any container and call. Both get the Workload API socket like the ghostunnel sidecars, restart 5s apart, and imply `spiffe`. `spiffe` gives the service a SPIFFE ID; the service module renders nothing for it, `spire.#Entries` reads it. `mtls` and `calls` add ghostunnel sidecars authenticating with that ID through the host agent's socket, mounted read-only and not relabeled: a server, `<name>-mtls`, listening on `mtls.port` and forwarding to `127.0.0.1:<target>` for the SPIFFE IDs in `allow`, and a client per callee, `<name>-mtls-<callee>`, listening on `127.0.0.1:<localPort>`, which the pod's `AddHost` names after the callee; both imply `spiffe`. `mtls.health` adds a second server, `<name>-mtls-health`, listening on its `port` for the SPIFFE IDs in its `allow` and forwarding to the Caddy sidecar on `127.0.0.1:2020`, which passes only a GET of `path` without a body, rewritten to exactly `path` without a query, to `target`, and refuses anything else; a caller listed there reaches the callee on that port, for a health check that can do nothing more. ghostunnel exits when it can't resolve its target, so the sidecars restart every 5s, below systemd's start limit, until it resolves. The module checks that their ports are free in the pod (`https.port`, `routes`, `mtls.target`, `mtls.health.port`, and Caddy's 80, 443, 2019 and, with `mtls.health`, 2020) and that no container takes their names. Each edge is declared at both ends, the callee's `mtls.callers` or `mtls.health.callers` and the caller's `calls`, and `checks.cue` requires that they agree; the spec derives `allow`, `address` and `spiffeID`, and defaults `localPort` to the callee's `mtls.target`. Deriving one end from the other doesn't work: a comprehension over `services` leaves values it writes back into `services` incomplete. A container whose app fetches SVIDs itself sets `workloadAPI`, which mounts the same socket directory the same way and points `SPIFFE_ENDPOINT_SOCKET` at it; the module checks that the service sets `spiffe`.

A service is one instance of the `service` module, whose options are `#Service`.
Services lean hardest on references between units: every quadlet file and the
Caddyfile restart the pod, the network and DHCP units restart themselves, and the
pod waits for the namespace. Inside one module those links are Go code rather than
unit names matched as strings across instances. The module is split internally into
a quadlet INI writer, the netns units, the Caddy sidecar and backups.

`homelab/services.cue` fills in what a service gets from the spec:

```cue
services: [Name=string]: S=(service.#Service & {
	name: Name
	net:  networks[S.network]
	// Apply only to services that set https, and auth.
	https?: dns01proxy: _acme.dns01proxy
	https?: auth?: issuer: _pocketid.issuer
})

services: seerr: {
	uid:     2003
	network: "internal"
	https: {port: 5055, domains: ["seerr.philde.net"]}
	containers: app: {
		image: "ghcr.io/seerr-team/seerr:latest"
		volumes: "/app/config": "config"
	}
}
```

A host runs the services listed in `hosts.<host>.services`. Each is compiled into
its own bundle, scoped to the service, so `hl apply seerr` touches seerr's files
and units only. `#Service` implements the options seerr and sonarr need; the
other examples above show where it's going. A volume's source is a named volume
of the service, a host path, or a path under the service's home as `~/…`. The
SSO issuer comes from `_pocketid` in `homelab/services.cue`. Environment and
volume lines keep the order the spec declares them in.

`noNewPrivileges` defaults to true, unlike pyinfra, where only some services set
it: a service moving to hl gains `NoNewPrivileges=true` unless it sets `false`, and
its pod restarts once. The Caddy sidecar keeps pyinfra's settings.

A network or DHCP unit change restarts that unit, which re-creates the macvlan
inside the same namespace; the pod keeps running in it.

Data files are embedded with CUE's `@embed` attribute, so a config stays a plain
file while being part of the spec. Embedded files must sit under the CUE file's
directory, so they live in `homelab/<service>/`:

```cue
@extern(embed)

package homelab

services: gatus: files: "config.yaml": _ @embed(file="gatus/config.yaml", type=text)
```

### Fleet-wide data

Some modules need the whole fleet: dns01proxy needs one account per host `cert` and
per service with `https`, Gatus needs an endpoint per `monitor`, reverseproxy needs
every routed domain. CUE computes these with comprehensions over `hosts` and
`services` and passes them as options of the instance that renders them, so modules
keep seeing only their own options and host.

## Platforms

| | `schema.#RaspberryPi` | `schema.#JetKVM` |
|-|---------|----------|
| Architecture | linux/arm64 | linux/arm/v7 |
| Access | SSH, then sudo | SSH as root (Developer Mode) |
| Init | systemd | BusyBox init, `/etc/init.d/S*` scripts |
| Packages | apt | none: binaries ship in the bundle |
| Persistent storage | everything | `/userdata` only; firmware updates replace the root filesystem |
| File transfer | stdin over an exec session | same; no sftp-server needed |
| Agent state | `/var/lib/hl` | `/userdata/hl` |
| Services | yes | no |
| Modules | `netplan`, `netns`, `nfs`, `restic`, `lego`, `cockpit.tls`, `service` | `lego`, `jetkvm.tls`, `jetkvm.blockHTTP` |

The platform picks the agent binary, its state directory and the agent's init
driver:

- **initd**: `/etc/init.d/<name> start|restart|stop`. "Enabled" is the script
  existing in `/etc/init.d`; there's no reload step.
- **systemd**: system manager, plus one user manager per service user.

Because the agent's state lives in `/userdata`, a firmware update that wipes
`/etc/init.d` shows up as drift: the manifest lists `S99lego-renew` but the file is
gone. `hl plan` reports it as a restore and `hl host apply kvm01` writes it back,
instead of having to remember to redeploy after every update.

## Bundle

What the compiler produces for one host, with secrets and downloads as references:

```go
type Bundle struct {
	Host     string
	Scope    string   // "host" for the host layer, or a service name
	Platform Platform // Arch, StateDir, Init, Sudo
	Packages []string // Debian packages, installed when missing; never removed
	Users    []User   // name, uid, gid, home, shell, linger; removed only by hl service remove --purge
	Dirs     []Dir    // path, owner "user:group", mode; parents are 0755
	Files    []File
	Secrets  []PodmanSecret // {User, Name, Unit, Parts []Part}: a user's podman secret; a change restarts Unit
	Units    []Unit   // in order, across managers
}

type File struct {
	Path, Owner string
	Mode        Mode
	Unit        string    // acted on when the file changes; "" for none
	Reloads     *Manager  // daemon-reload this manager when the file changes
	Trigger     []string  // command run once as root when the contents change
	Parts       []Part    // literal text and secrets, or
	Artifact    *Artifact // a downloaded file
}

type Part struct {
	Text   string
	Secret *Secret // {Ref, HMAC, Bcrypt}: HMAC replaces the value with hex(HMAC-SHA256(value, HMAC));
	               // Bcrypt then replaces that with its bcrypt hash, salted from the same HMAC so it stays the same
}

type Artifact struct {
	URL, SHA256 string // checksum of what URL serves
	Extract     string // path inside a .tar.gz, or ""
}

type Unit struct {
	Manager  Manager  // {Init, User}; User "" is the system manager
	Name     string
	OnChange OnChange // Restart, or Start for units whose start re-applies everything
	Enable   bool     // enable at boot; quadlet units are enabled by their [Install]
	// IgnoreFailure logs a failed start instead of failing the apply.
	IgnoreFailure bool
	// Main is what restarting the scope restarts: a service's pod.
	Main bool
}
```

A file with a secret part is sensitive: its contents never appear in logs, diffs or
snapshots, where secrets show as `«op:DNS01_PROXY_KEY hmac:kvm01»`. Its diffs
compare redacted contents, each secret replaced by `REDACTED`: the CLI sends them
with the file, and the agent keeps them in its manifest, so a later plan never
reads the file from disk. A file changed on the host gets no diff.

Before sending, the CLI resolves every secret of the host in one `ResolveAll` call,
fetches artifacts into `.cache/artifacts/<sha256>/` (checked against the archive's
checksum, then extracted), and reduces each file to its sha256: the `Resolved`
bundle. Contents travel separately as blobs keyed by hash. The scope bounds
removals: an apply only removes what its own scope left behind.

## Agent

`hl-agent` is a separate binary from `hl`: no CUE, no 1Password SDK, no SSH client,
so it stays small enough for a JetKVM (about 2.8 MB for armv7). `go generate
./internal/agentbin` builds it for linux/arm64 and linux/arm/v7, and `hl` embeds both.

An apply is three exchanges over one SSH connection, however many bundles (the
host layer and its services) go to the host:

1. **Agent**: `uname -m` and a check for `<state>/bin/hl-agent-<sha256>`. If it's
   missing, stream the binary over stdin (`cat > ….tmp`, `chmod`, `mv`) and delete
   other versions. This needs only `sh` and `cat`, so the JetKVM needs no
   sftp-server. Every command does this first, `hl plan` included:
   the agent is tooling, not managed state.
2. **Manifest**: `hl-agent manifest` takes the paths of every bundle and returns the last
   manifest and the sha256, owner and mode on disk of those paths and the manifest's.
   The CLI uses it to send only blobs whose contents differ.
3. **Apply**: `hl-agent apply` with a tar on stdin: `bundles.json`, the list of
   resolved bundles in the order they apply, then `blobs/<sha256>` for all of them.
   On a Pi this runs through `sudo`. It returns a JSON list of reports, one per
   bundle, on stdout and logs JSON lines on stderr, which `hl` relays with the host's name.

`hl-agent apply --dry-run` takes only `bundles.json` and reports what an apply
would do. That's `hl plan`, two exchanges. Secrets for every bundle of a host are
resolved with one 1Password call.

`hl-agent status` takes a list of scopes and reports, for each, when it was last
applied and the state of the units the manifest records for it, asking each manager
once: `systemctl show` for systemd, the script's `status` for init.d, so every init
script implements `status`, exiting 0 when what it starts is running. A user manager
runs only its service's units, so its other failed units are reported too: quadlet
generates the container units no bundle declares. That's `hl status`, which needs no
bundles and no secrets, and lists only units that aren't active unless `-a`.

`hl-agent restart` takes a list of scopes and restarts the units the manifest marks
`Main` for each, every scope concurrently, under the apply lock. A scope without one
fails before anything restarts. That's `hl service restart`. With `-c`, it restarts containers by their units over SSH instead,
`systemctl --user -M <svc>@ restart <svc>-<container>.service`, needing no agent,
which also starts a sidecar that failed. `hl service logs` doesn't
need the agent: it runs `journalctl _UID=<uid>` over SSH, since every process of a
service, containers included, runs as its user, and `-f` streams until interrupted.
`hl service exec` doesn't either: it runs `podman exec` in one of the service's
containers through `systemd-run --user -M <svc>@`, which reaches the service's user
manager as root, and pipes the output back. It passes no stdin and allocates no
terminal, so it runs commands, not shells.

`hl-agent run-stopped` takes a scope and a unit, under the apply lock: it stops the
scope's `Main` units in reverse order, starts the unit and waits for it, then starts
the `Main` units again unless `KeepStopped`. If the unit fails, they stay stopped.
`hl service restore` runs the restore unit the `service` module renders, and
`hl service move` runs the backup unit, keeping the pod stopped, then the restore
unit on the new host.

Reconcile, under one exclusive lock on the state directory for all the bundles
(steps that don't apply to a platform are skipped). Bundles may not share a scope,
a user or a path. Every bundle is planned before anything changes, so an error in
one leaves all of them unapplied. Each step then runs for every bundle in the
order sent, except reloads, which run once per manager across bundles, and units:
the host layer's start first, then every service's concurrently, each service's in
order. Services don't depend on each other, so a slow pod restart (an image pull)
doesn't hold up the rest:

1. **Packages**: `dpkg-query` once; `apt-get install` the missing ones.
2. **Users**: create missing users and groups (`groupadd`, `useradd`); a user that
   exists with another uid or gid fails the apply. Enable lingering if needed and
   wait for `user@<uid>.service`. Only `hl service remove --purge` removes users
   (step 9).
3. **Plan**: compare each directory and file with disk and the manifest:
   - *create* a missing file; *restore* one the manifest lists but that is missing;
   - *update* one whose contents differ (noted "modified on host" when disk also
     differs from the manifest) or whose owner or mode differ;
   - *adopt* one that already matches but isn't in the manifest, without writing it;
   - *remove* a manifest entry of the bundle's scope that left the bundle, unless
     another bundle of the exchange claims it: a file moving scope is handed over.
4. **Dirs**: create and chmod/chown. Missing parents are created 0755 with the
   directory's owner, so a volume directory under a new user's
   `~/.local/share/containers` doesn't leave podman's storage owned by root.
5. **Files**: stream every needed blob to `<path>.hl-tmp` next to its target,
   checking its sha256, so large files never sit in memory. Only once every blob
   has arrived and matched, set owner and mode and rename into place. A missing or
   corrupt blob leaves every file untouched.
6. **Removals**: stop units of the scope that left the bundle, disable those
   enabled at boot, then delete their files. Entries of other scopes are never
   touched, so a service apply can't remove host files. For a service that left
   the host this stops its pod and system units (`network-*`, `dhcp-*`, netns
   bind, backup timer); the user, home and volumes stay. A bundle that declares nothing removes its whole scope, which
   the manifest then forgets: that is `hl service remove`. This removes the stale
   macvlan footgun.
7. **Podman secrets**: `podman secret inspect` reads each secret's `hash` label (run
   as its user while planning, dry runs included); `podman secret create --replace`
   writes a changed one, value on stdin, and its unit restarts. The label is the
   value's sha256, as pyinfra sets it, so pyinfra's secrets are kept as they are.
   Only the secret's user can read the label, and it can read the value too. The
   manifest exchange doesn't observe secrets, so their values are always sent;
   they're held in memory (at most 1 MiB each), never written to disk.
   `podman secret ls` lists each lingering user's secrets; one carrying the label
   that its bundle no longer declares, such as a renamed secret's old name, is
   removed with `podman secret rm` once the units have run, so restarted pods no
   longer use it. A secret without the label, created by hand, is left alone.
8. **Manifest**: write `manifest.json` (path → sha256, owner, mode, unit, scope;
   units by scope; users by the scope that declared them), before any unit runs,
   so a failing unit doesn't leave written files unaccounted for. A user stays
   recorded after its scope is removed, until the user is.
9. **Reload**: `daemon-reload` once per manager whose unit, drop-in or quadlet files
   were written or removed. Then delete the users an empty bundle lists in
   `RemoveUsers`: `loginctl disable-linger`, stop `user@<uid>.service`, which
   stops every process of the user, and `userdel -r`, which deletes its group and
   home, podman volumes and images included. The agent only deletes a user it
   created for that scope, as the manifest records it, or, in a manifest written
   before users were recorded, as the scope's files' owner; never a uid below 1000,
   nor the owner of another scope's file. A user that fails to go stays recorded,
   so the removal can be retried.
10. **Triggers**: a file may name a command (`apparmor_parser -r <profile>`, later
    `netplan apply`) that runs once, as root, after its contents change and before
    units; plan lists it as `run`.
11. **Units**: the host layer's, then each service's in its own goroutine: in
    order, `enable` the units that ask for it, then `restart` a unit
    whose files changed if its `OnChange` is restart, and `start` it otherwise.
    Starting is idempotent: systemd ignores a running unit, the JetKVM scripts check
    their pid file or replace their rules. A unit marked `IgnoreFailure` only logs a
    failed start.
    A bundle marked `HoldMain` leaves its `Main` units alone: `hl service move`
    starts them once it restored the service's data.

A package several bundles need is installed once and reported with the first.
On a Pi every agent command, the agent's install included, runs through `sudo -n`.

An apply is a no-op when it writes no file and restarts nothing; units are still
started, as pyinfra did.

User managers are driven with `systemctl --user -M <user>@.host` and podman with
`runuser -u <user> -- env -C <home> XDG_RUNTIME_DIR=/run/user/<uid> podman`, as today.
These run locally on the host, so their cost no longer scales with SSH latency.

## CLI

```
hl check                   load + validate the spec, render every host (no network)
hl plan   [host...]        render, dry-run on hosts, print the diff; all hosts by default
hl host add    <host>      first apply to a host hl has never touched
hl host apply  <host>      re-apply the host layer

hl apply  [svc...]         render and apply services; never touches the host layer
hl status [host|svc...]    whether the units hl last applied are active; all hosts by default
hl host drain  <host>      move every service on the host elsewhere
hl host remove <host>      undo the host layer; refuses while services remain

hl service logs    <svc>          the service's journal: units and containers; -f follows, -c one container
hl service exec    <svc> -- <cmd> run a command in its app container; -c picks another
hl service restart <svc>          restart the pod; -c restarts some of its containers
hl service restore <svc> [snap]   apply it, stop the pod, restore its volumes from restic, start it
hl service move    <svc>          move it, with its data, to the host hosts.cue places it on
hl service remove  <svc>          stop and decommission it on hosts that shouldn't run it; with --purge, delete user, home and volumes
```

`check`, `plan`, `apply`, `status`, `host add`, `host apply`, `service logs`,
`service exec`, `service restart`, `service restore`, `service move` and
`service remove` exist; the rest follow.

Commands that act on one host or one service are grouped under `hl host` and
`hl service`, with the same verbs where they mean the same thing (`remove`,
`--purge`). Fleet-wide commands stay at the top level. Keeping the host layer out of
`hl apply` means a service deploy can never run `netplan apply`.

- `plan` arguments name hosts or services; `checks.cue` keeps the names disjoint. A
  host plans its layer and each of its services, a service only itself. Each is a
  separate bundle, planned over the host's one connection.
- `add` refuses a host whose layer was already applied, and `apply` refuses one
  whose layer never was (the manifest records when each scope was last applied),
  so the first apply of a host layer is always a deliberate step. Both are
  idempotent.
- `drain` runs the move flow (see below) for each of the host's services, after their
  entries in `hosts.cue` point elsewhere. Like `kubectl drain`, it's the step before
  removing a host.
- `remove` deletes what `hl` installed for the host layer, except the base network
  config, so SSH keeps working. Service users and data stay unless `--purge`. Delete
  the host from `hosts.cue` once it succeeds.
- `hl service remove` plans an empty bundle of the service's scope on every host,
  and applies it where that changes something. With `--purge` the bundle also
  lists the service's user, named after it, in `RemoveUsers`. It skips the host
  `hosts.cue` lists it under, since the next `hl apply` would bring it back there,
  so it also cleans up after a service moved by hand. `--dry-run` only plans.

`drain` and `remove` have no use case today; they're listed so the vocabulary holds up.

Hosts are planned concurrently. `hl` connects with `golang.org/x/crypto/ssh`. Like
`ssh`, it takes the agent socket from `IdentityAgent` in `~/.ssh/config` (the
1Password agent), falling back to `SSH_AUTH_SOCK`, and the user from `User` there
when the spec has none. Host keys are checked against `~/.ssh/known_hosts`, offering
only the key types listed there for the host. Secrets come from the 1Password Go SDK
through the desktop app, which needs cgo: `hl` is built natively, not cross-compiled.

Logging uses `log/slog` via `clog`. Configuration uses `envconfig.MustProcess`:
`OP_ACCOUNT` (defaults to our account), `SSH_AUTH_SOCK`, `HL_SPEC` (default
`homelab`, relative to the working directory; set it to the spec's absolute path
to run `hl` from anywhere) and `HL_CACHE` (default `hl` in the user's cache
directory). Plans and applies are colored on a terminal, unless `NO_COLOR` is set.

Building and installing:

```
go -C hl generate ./internal/agentbin && go -C hl install ./cmd/hl
```

`hl` runs from the repository root, where `homelab/` and `.cache/` are.

## Code layout

```
go.mod                Go module github.com/pdeslaur/home-infra/hl
cmd/hl/               CLI (cobra)
cmd/hl-agent/         on-host agent (stdlib flag)
schema/               framework CUE schema
modules/              Module, Table, Builder
modules/registry/     every module, and the Go/CUE option test
modules/<name>/       one module: Go, CUE definitions, templates
internal/spec/        spec structs, CUE loading and validation
internal/compile/     host → Bundle by rendering its instances; golden snapshots
internal/bundle/      Bundle, Resolved, Manifest, Report, tar encoding (stdlib only)
internal/agent/       reconcile, users; initd and systemd drivers
internal/agentbin/    embedded agent builds
internal/transport/   SSH and local command execution
internal/secrets/     1Password resolution, HMAC derivation
internal/artifact/    download, checksum, cache
internal/deploy/      materialize, agent install, the exchanges, report printing
```

## Testing

All of it runs with `go test ./...` in `hl/`, without hosts or 1Password:

- **Spec**: the lab in `testdata/lab/` loads; fixtures under `internal/spec/testdata/` must
  fail (services on an initd host, a domain outside the hosts' pattern, an unknown field, an
  unknown init system, an enabled service that doesn't exist).
- **Modules**: every module's options match its CUE definition (see Loading).
- **Compiler**: one golden snapshot per host and service of the lab under
  `internal/compile/testdata/`, and none left over from removed ones: `bundle.json`
  (dirs, files, modes, owners, units, artifacts) and every rendered file, secrets as
  placeholders.
  `go test ./internal/compile -update` rewrites them.
  Errors: unknown module, unknown option, two instances writing one path, a module on
  the wrong platform.
- **Agent**: reconcile against a temp directory with init scripts that log their
  calls: first apply then no changes, dry run writing nothing, adopting, drift,
  restoring, mode-only changes, removals within a scope, missing and corrupt blobs,
  the lock.
- **End to end**: `internal/deploy` drives a real agent, built into a temp
  directory, over a local transport, with a fake 1Password and a local download
  server: plan, apply, plan again, a second apply sending no blobs, the agent
  installed once, a firmware wipe restored, diffs redacting sensitive files.

`testdata/lab/` is a made-up homelab, independent of `../homelab/`: a JetKVM and
two Pis whose services together use every module and service option. A module or
option added to hl gets a use there, so its output has a golden snapshot.

What needs a real host: x/crypto/ssh against the JetKVM's dropbear, 1Password
desktop auth, and the acceptance checks of the migration below.

## Migration

hl replaced pyinfra on 2026-11-09. The goal was a switch-over where the first `hl`
apply changed nothing:

1. **`hl check`**: load and validate the spec.
2. **Render parity**: port hosts and services to modules. Compare rendered files
   byte-for-byte with what pyinfra deployed, or accept intentional
   differences one by one.
3. **`hl plan`** against real hosts with no manifest. The agent adopts files whose
   contents already match, so the plan should list only intentional changes.
4. **`hl host add`** each host, then services one at a time. While both tools
   existed, each service was owned by exactly one of them; `hl` never removes files
   it didn't write. The JetKVMs came first: a small host layer, no
   services, and nothing else depended on them.
5. Delete pyinfra, its deploys, operations and services, the JetKVM's Go
   sftp-server, the Python tests and the Makefile.

The JetKVMs went first: their modules rendered the same bytes as
`deploys/jetkvm/__init__.py`. Two intentional differences: the deploy hook belongs
to `jetkvm.tls`, so changing it doesn't restart the renewal loop (lego reads it on
each run), and units start in instance-name order.

seerr, on rasp01, was the first service: its unit files render the same as
`operations/quadlet/`, except `NoNewPrivileges=true` on its app container.
rasp01's host layer stays with pyinfra; seerr has left its `services_enabled`:
hl applied it, adopting 14 files, and pyinfra no longer deploys it. sonarr follows,
on the mullvad network with SSO; it has left `services_enabled` too. Then nzbget1
(rasp01), and nzbget2 and transmission on rasp02, whose services move to hl while
its host layer stays with pyinfra. Their containers gain `NoNewPrivileges=true`,
except gluetun. Data files embedded from `homelab/` duplicate pyinfra's copies,
including `nzbget.conf` with its passwords in the clear. prowlarr and spacebot
(rasp01) and radarr (rasp02) follow; spacebot's NAS volume sets `relabel: false`, as
its Volume= line never had `:z`. scrypted (rasp01) and jellyfin, oatmeal, anki,
homebox, wealthfolio and tailscale (rasp02) follow, then reverseproxy and gatus,
then matrix, matrixrtc and beeper (rasp01), then dns01proxy (rasp01) and
homeassistant (rasp02), then pocketid (rasp01), leaving pyinfra no services.
matrixrtc's `LIVEKIT_KEYS` secret joins two 1Password fields with text, and its
sidecar routes token paths to a second port. tailscale sets `sysctls` for its exit
node; homebox, wealthfolio, tailscale and beeper opt out of the user and
`caps.drop` defaults, and jellyfin and reverseproxy of the user, as pyinfra never
set them. dns01proxy's `config.toml` holds an account per service with `https` and
per host `cert`; each password is the bcrypt hash of the account's derived
password, which dns01proxy requires. `x/crypto/bcrypt` always picks a random salt,
so `secrets.Bcrypt` salts with the HMAC instead, as pyinfra did, keeping the file
stable between applies.

The Pis' host layers come last. `netplan`, `netns`, `nfs` and `restic` render the
bytes `deploys/` deploys today: `hl plan` adopts all seven files on both Pis. `lego`
on systemd with `cockpit.tls` adds the only new files; its first run issues a new
certificate.
`hl host add rasp01` and `rasp02` followed, then step 5.

## Restoring and moving services

Both exist.

### Restore

`hl service restore <svc> [snapshot]` puts a service's volumes back from restic:
`latest`, the default, or a snapshot ID. Uses: a corrupted database, a bad upstream
image that migrated data, a host that died.

The `service` module renders `<svc>-restore@.service`, a system unit template whose
instance names the snapshot, for the volumes backups hold. As the service user, it
runs `podman volume create --ignore` for each, as starting the pod would, then
`podman unshare restic restore <snapshot>:<volume dir> --tag <svc> --target <volume
dir> --delete` for each. Backups are taken inside `podman unshare`, so restoring the
same way maps the container's uids (e.g. `10001`) onto whatever subuid range this
host gives the user. `--delete` removes what the snapshot doesn't hold, such as a
SQLite `-wal` file left next to a database the snapshot replaces; restoring each
volume on its own keeps it inside that volume. `latest` is the latest snapshot
tagged with the service, from whichever host took it.

`hl service restore`:

1. Applies the service, so its restore unit and volumes match the spec.
2. Runs `hl-agent run-stopped` with the restore unit, which stops the scope's main units (the pod), starts the
   restore unit and waits for it, and starts the main units again. If the restore
   fails, the pod stays stopped: its volumes may be half restored.

Not restored: volumes in `noBackup`, which backups skip; `~/.config`, which hl writes
on every apply; secrets, which come from 1Password; and NAS-backed paths
(`/mnt/nas/containers/...`), which both hosts mount from the same share. A volume added since the
snapshot fails the restore, since the snapshot doesn't hold it.

### Move

Change the host a service is listed under in `hosts.cue`, then run
`hl service move <svc>`. It finds the one other host the service is on, as
`hl service remove` does, by planning an empty bundle of its scope on every host
but the new one, and runs, in order:

1. **Old host**: `hl-agent run-stopped` with `<svc>-backup.service` and
   `KeepStopped`: the pod stops, the backup runs, and the pod stays stopped, so
   SQLite/RocksDB files are consistent and nothing writes after the snapshot.
2. **Old host**: the empty bundle, as `hl service remove` sends, which deletes the
   macvlan before the same MAC appears elsewhere. The user, home and volumes stay,
   until `hl service remove --purge`.
3. **New host**: the service's bundle with `HoldMain`, so the pod doesn't start on
   empty volumes, then `hl-agent run-stopped` with the restore unit and `latest`:
   the snapshot from step 1. The pod starts once the restore succeeds.

A service whose volumes backups don't hold skips the backup and the restore.
`--dry-run` plans steps 2 and 3 without changing anything. A failed backup leaves
the pod stopped on the old host, and `hl service restart` starts it again; a
failed restore leaves it stopped on the new host, and `hl service restore` retries.

The MAC comes from the uid, so the service keeps its DHCP reservation, IP and DNS
records. Its Caddy volume is restored too, so certificates aren't re-issued.

If the old host is unreachable, `--old-host-gone` skips steps 1–2 and restores the
latest snapshot, at most about 6 hours old. That's also the disaster-recovery path.
Once the old host is back, `hl service remove` cleans it up.

A move is a command rather than something `hl apply` infers from the manifests.
Applying a service whose `hosts.cue` entry changed would install it fresh on the
new host while the old host still runs it: the same MAC twice on the network,
empty volumes, and both hosts backing it up under one tag, so `latest` and
retention could pick the empty copy. So `hl apply` and `hl service restore` refuse
a service never applied on its host that another host has applied, pointing at
`hl service move`, and `hl plan` warns. Only hosts running systemd are asked, and
only about services new to their host, so most applies ask no other host.

### What this needs from backups


- **Retention is grouped by service, not host.** Backups forget with
  `restic forget --tag <svc> --group-by tags --prune`, so one service has one
  history wherever it ran, and the old host's snapshots are still pruned after a
  move.
- **Restore picks by tag only**, never by host.
- **Volume names are stable** across hosts. They're derived from the service name by
  the modules, so this holds by construction.

## Later

- **`hl net`**: replace the bash in the netns units with an `hl-agent` subcommand
  that creates the macvlan via netlink and runs DHCP in Go (`vishvananda/netlink`,
  `insomniacslk/dhcp`). That's the layer most of the past bugs came from, but it
  makes the agent a runtime dependency of networking, so only once it's proven.
- **Health-gated auto-updates**: `healthcheck` and `notify` are in the schema, which
  is what `podman auto-update` needs to roll back a bad image. Turn them on for
  pocketid, matrix, reverseproxy and dns01proxy.
- **Extracting the framework** into its own repository, if the API stops changing
  and there's a second user: publish its CUE packages and point the spec at them,
  and give the compiler tests a spec of their own instead of `../homelab/`.

## Open questions

- **References between modules are strings.** A file names the unit it restarts,
  and one instance points at another's path, by string. A typo surfaces at
  `hl check`, not when CUE evaluates. The `service` module keeps its own links in
  Go, so this only concerns links between instances.
- **Applying services in parallel** inside the agent: services share nothing but
  the system manager's `daemon-reload`, which already runs once before their
  units.
  Worth it only if applies that restart many pods turn out slow; within a service
  the order is what makes it correct.
- **Host layer before services.** `hl apply <svc>` doesn't require the host's layer
  to have been added. Once the Pi host module exists and services depend on what it
  installs (dhclient script, NAS mount), it should.
- **Unit order** follows instance names. Fine for init scripts that don't depend on
  each other; systemd units carry their own ordering.
- **CUE version**: pinned in `go.mod` (v0.17.1); no CUE registry.
