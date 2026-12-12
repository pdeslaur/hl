# hl

`hl` (short for "homelab") deploys a homelab from a spec written in CUE. It compiles the spec on your laptop into one bundle per host and per service, and an agent on each host reconciles it, over one SSH connection per host.

It's built around one **service model**: a service is a rootless podman pod with its own network identity on a VLAN, running as its own Linux user, with a TLS sidecar, optional SSO, scoped secrets, backed-up volumes and auto-updates. Hosts get a **host layer** too: VLANs, NFS mounts, certificates, a SPIRE agent.

Its Go module and its CUE module are both `github.com/pdeslaur/hl` (see [Layout](#layout)).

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
2. **Modules**: Go packages, each rendering one concern (lego, a NFS mount, a whole service) into files and units. A module's options are a CUE definition next to its Go code. Pure, no I/O, snapshot-tested.
3. **Core**: the bundle format, the compiler that runs a host's modules, the CLI, transport, secrets and downloads. It knows nothing about JetKVMs, Pis or services.
4. **Agent**: runs on the host as root, reconciles a bundle against the last applied manifest, and reports what it did.

Anything that needs I/O (1Password, downloading a release binary) stays out of the modules: the bundle holds references, and the CLI resolves them before sending.

## Getting started

`hl` embeds the agent, built for each platform, so build both:

```bash
go generate ./internal/agentbin && go install ./cmd/hl
```

`hl` uses the 1Password Go SDK through the desktop app, which needs cgo: build it natively, not cross-compiled. Run it from the directory holding the spec:

```bash
hl check                     # load and validate the spec, compile everything, no network
hl plan [service...]         # what applying services would change; all by default
hl host plan [host...]       # what applying hosts' own layers would change; all by default
hl apply <service...>        # apply services; never a host's own layer
hl host add <host>           # first apply of a host's layer
hl host apply <host...>      # apply hosts' own layers, one at a time
hl status [service...]       # services' units that aren't active; -a for all
hl host status [host...]     # the same for hosts' own layers and their services
```

Configuration comes from the environment:

| Variable | Default | |
|---|---|---|
| `HL_SPEC` | `.` | The spec's directory, relative to the working directory, which it is by default, as for terraform; an absolute path runs `hl` from anywhere. |
| `HL_CACHE` | `hl` in the user's cache directory | Downloaded artifacts, and hl's CUE module, extracted for a spec in another CUE module. |
| `OP_ACCOUNT` | | The 1Password account secrets come from: its UUID, `account_uuid` in `op account list --format=json`, or its name in the app's sidebar. The UUID also works for `op --account`. |
| *any* | | A secret `{env: "NAME"}` comes from `hl`'s environment variable `NAME`, which must be set: for a lab keeping its secrets in another manager that exports them. |
| `SSH_AUTH_SOCK` | | The SSH agent, when `~/.ssh/config` names no `IdentityAgent`, or `none`: ssh then signs with key files, printing its own prompt to touch a security key, and hl still signs through this agent. |
| `NO_COLOR` | | Plans and applies are colored on a terminal unless it's set. |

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
cue.mod/module.cue          the CUE module github.com/pdeslaur/hl
lab.cue                     package hl: #Lab, a whole spec's fields and its fleet-wide checks
schema/                     package schema: #Host, #Platform, #Secret, #Artifact, #Network, #Sidecars
modules/<concept>/<impl>/    package <impl>: the module's CUE definitions, next to its Go code
bastions/<provider>/        package <provider>: the bastion's CUE definition, next to its Go code
<spec>/                     your spec, one package embedding hl.#Lab: hosts, networks, services
  <service>/                data files a service embeds
```

A spec usually lives in another repository, and needs no CUE module file: when neither its directory nor one above it has a `cue.mod/module.cue`, hl supplies one that depends on hl's module alone. A spec that depends on other CUE modules has a module file of its own, listing hl's among them:

```cue
// cue.mod/module.cue
module: "example.com/lab@v0"
language: version: "v0.17.0"
deps: "github.com/pdeslaur/hl@v0": v: "v0.0.0"
```

hl embeds its CUE module and serves it to the spec itself, whatever version the spec's module file names: the schema is always the one the binary was built with, and no registry is involved. CUE's loader reads modules from disk, so hl extracts the embedded files into `$HL_CACHE/cue/`, once per version of its packages. Other dependencies still come from the registry CUE would use without hl. Plain `cue` can't resolve hl's packages, as it doesn't know about the embedded module.

A CUE instance holds the files of one directory and its ancestors with the same package name, never its subdirectories. Shared definitions are therefore imported packages (`schema`, `modules/certs/lego`), not files of the spec.

### Schema

```cue
#Platform: {
	arch:     "arm" | "arm64" | "amd64" // GOARCH of the agent; arm is armv7
	stateDir: =~"^/"          // agent binary, lock and manifest
	init:     "initd" | "systemd"
	sudo:     *false | bool   // run the agent through sudo
	packages?: "apt" | "transactional" // absent: no package manager
	lsm:      "apparmor" | "selinux" | "none" // the security module modules adapt to
	netconfig?: "netplan" | "networkmanager" // absent: hl leaves the network alone
}

#JetKVM:      #Platform & {arch: "arm", stateDir: "/userdata/hl", init: "initd", lsm: "none"}
#Debian:      #Platform & {stateDir: "/var/lib/hl", init: "systemd", sudo: true, packages: "apt", lsm: "apparmor", netconfig: _}
#Ubuntu:      #Debian & {netconfig: "netplan"}
#MicroOS:     #Platform & {stateDir: "/var/lib/hl", init: "systemd", sudo: true, packages: "transactional", lsm: "selinux", netconfig: "networkmanager"}

#Host: {
	platform: #Platform
	ssh: {
		host:     string   // with a bastion, the address it reaches
		user?:    string   // default: User in ~/.ssh/config, then the local user
		bastion?: #Bastion // `provider` names the Go provider in bastions/
	}
	link: *"eth0" | string     // carries its services' networks: untagged, or <link>.<vlan>
	shims: [...string]         // untagged networks the host reaches its own services on
	vlans: [...string]         // tagged networks with a VLAN interface beyond its services'
	nas?: {options?: string, tmpfs?: string} // for the NAS shares its services use
	identity?: {attest: *"tpm_devid" | "x509pop", devid?: {certificate: string, public: bytes, private: bytes}, x509pop?: certificate: string, next?: certificate: string} // its SPIRE agent's, from `hl host devid`, read from identity.devidDir by default
	modules: [string]: #Module // instances by name; `module` names the Go module
}

#Secret:   {op: =~"^op://[^/]+/[^/]+/.+"} | {env: =~"^[A-Za-z_][A-Za-z0-9_]*$"} // op://vault/item/[section/]field, or an environment variable
#Artifact: {url: string, sha256: =~"^[0-9a-f]{64}$", extract?: string}
#Bastion:  {provider: string, ...}

// A network, by its kind: a macvlan on the host's link, untagged or on <link>.<vlan>,
// or the host's own namespace.
#Network: {macvlan: {vlan?: int & >0 & <4095, mtu?: int & >=576 & <=9000}} | {host: {}}

// The lab's SPIRE: its agents go on the hosts using a SPIFFE ID.
#SPIRE: {
	trustDomain: string
	domain:      string // services are <service>.<domain>, the server among them
	version:     string // SPIRE's, for the server and the agents
	devidDir:    *"spire/devid" | string // hosts' DevIDs, under the spec
	server: {                // a service hl fills in; the lab places it
		service: *"spire-server" | string
		image:   *"ghcr.io/spiffe/spire-server:<version>" | #Image
		port:    *8081 | int
		jwtIssuer?:     =~"^https://"
		endorsementCAs: [...string] // PEMs, for hosts attesting with a DevID
		bundlePublisher?: s3: {endpoint: string, region: *"auto" | string, bucket: string, key: string, accessKeyID: #Secret, secretAccessKey: #Secret}
	}
	agent: {
		uid:                *1990 | int
		sha256: ["arm64" | "amd64"]: string // of the release's musl tarball
		trustBundleURL:     =~"^https://"
		availabilityTarget: *"24h" | =~"^[0-9]+h$"
	}
}

// The lab's single sign-on, for every service's https.auth.
#SSO: {
	issuer: =~"^https://"
	kind:   *"oidc" | "pocketid" // pocketid accepts a JWT-SVID as a client's credential
}

// The lab's forwarder tunnels: addresses from services' uids, keys from wireguard/<name>.pub.
#WireGuard: {
	ipv4: *"10.99" | string // the first two octets
	ipv6: string             // the lab's unique local prefix, such as fd9a:ed12:1144
	keys: [string]: #WireGuardKey // by forwarder host and by service
}
```

### Hosts and module instances

A module's options are a CUE definition next to its Go code, its `module` field the id the Go registry knows it by. `modules/certs/lego/lego.cue`:

```cue
#Lego: {
	module:     "certs.lego"
	home:       *"/userdata/lego" | =~"^/"
	initScript: *"S99lego-renew" | =~"^S[0-9][0-9][a-z0-9-]+$"
	domains: [string, ...string]
	email: string
	dns: schema.#ACMEDNS // cloudflare, or generic: a lego provider by its env
	release: schema.#Artifact
	deployHook?: =~"^/"
}
```

A host composes instances, which wire into each other by reference, so the connection is visible in the spec rather than hidden in Go. From the lab (`testdata/lab/hosts.cue`):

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
			email:   _acme.email
			dns: (#dns01proxy & {user: "console"}).dns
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

```go
type Module interface {
	Render(h Host, b *Builder) error // the receiver's fields are the instance's options
}

type Host struct {
	Name     string
	Platform bundle.Platform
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

Every module—host module, facet, or implementation—registers itself from its package's `init` (`modules.Register("time.chrony", ...)`, `modules.Register("service.mesh", ...)`, `modules.Register("mesh.tailscale", ...)`); `modules/standard` blank-imports the packages hl ships. Every module, concept or implementation, lives at the path its id names: `modules/<concept>/<implementation>`, such as `modules/time/chrony` for `time.chrony`. The compiler renders a host's instances in the order of their names, then the modules providing what its services need.

**Capabilities** are the API between services and hosts. A module asks its host for capabilities (`modules.Needs`): every service asks for podman, one on a macvlan network for a macvlan, one on a tagged network for its VLAN interface, and one whose volumes or repository are on the lab's NAS for those shares' mounts, in hl's terms; a service with a SPIFFE ID, an offsite backup, or a host module whose unit has one, such as `logs.journal`, asks for the SPIRE agent, which a lab without `identity` fails `hl check` on; a facet asks for host modules of its own by name, as restic's backups ask for `restic`, with `backup.restic.report` if they set one. hl merges the requests of a host's services and renders the host modules providing them, such as `podman`, `netns`, `vlans` (netplan or NetworkManager, as the platform's `netconfig` says), `nas`, `restic` and `spire`, which a spec never declares; a host lists tagged networks it needs a VLAN interface for beyond its services' in `vlans`, such as one a service will move to, and sets its own `nas.options` and `nas.tmpfs` for the shares its services use. Requests for one module must be equal or merge (`modules.Merger`); two contradicting each other, such as services on one host reporting their backups to different places, fail `hl check`, naming both. A module embeds its templates (`text/template`) and data files, and renders only from its options and the host's name and platform. Secrets stay `bundle.Secret` references; downloads stay `bundle.Artifact` references.

| Module | Renders |
|--------|---------|
| `time.chrony` | chrony, and its whole config: time from `servers` alone, each authenticated with NTS, stepping the clock after a boot and skipping the certificates' date check until the first update, for a Pi without a clock battery; at Ubuntu's `/etc/chrony/chrony.conf` or openSUSE's `/etc/chrony.conf`. On Ubuntu, installing chrony removes systemd-timesyncd |
| `certs.lego` | a lego release; the ISRG roots, on a host without a package manager and so without a CA bundle; `dns.env`, its DNS provider's environment, from `dns`, which takes `https.caddy.acme.dns`'s shape (`schema.#ACMEDNS`): `cloudflare`, or `generic`, lego's provider by its name and its `env`, text or secrets, such as `httpreq` reaching a DNS-01 proxy with a password derived per host by `hmac`, with `resolvers` and `propagationDelay`; and a renew script; on init.d a renew loop and the init script starting it, on systemd a `.service` and a `.timer` running it a minute after it starts and daily |
| `devices.jetkvm.tls` | a lego deploy hook installing the certificate as the JetKVM's custom TLS certificate, then rebooting |
| `devices.jetkvm.blockHTTP` | an init script rejecting port 80 from the network |
| `vlans` (provided, `modules/network/netplan`, on a platform whose `netconfig` is `netplan`) | `/etc/netplan/60-vlans.yaml`, a VLAN per tagged network the host's services are on or its `vlans` names, without addresses of its own, `netplan apply` as its trigger |
| `vlans` (provided, `modules/network/networkmanager`, on a platform whose `netconfig` is `networkmanager`) | a NetworkManager connection per tagged network the host's services are on or its `vlans` names, `/etc/NetworkManager/system-connections/<link>.<id>.nmconnection`, a VLAN without addresses of its own, loaded and brought up as its trigger; for MicroOS, where netplan isn't. Removing one leaves its connection until `nmcli connection reload` |
| `podman` (provided, `modules/service/podman`) | podman, and podman's API socket and service masked in every user's manager, in `/etc/systemd/user`, before a service's user exists: nothing uses them, and Debian starts them with each manager |
| `netns` (provided, `modules/service/netns`) | `netns-pin`, with which services' network units pin a namespace into root-owned `/run/hl/<svc>`; `netns-dhclient-script`, which their DHCP units run, and its AppArmor override on a host whose platform's `lsm` is `apparmor`; on one whose `lsm` is `selinux`, a policy module, `hl-netns`, giving the tools that set up the namespaces their capabilities in them and containers the SPIRE agent's socket, and `macvlan` loaded at boot; with any `shims` on the host, a bridge-mode macvlan `shim-<link>` in systemd-networkd through which the host reaches the services on the link's untagged networks, as a link can't reach its own macvlans |
| `nas` (provided, `modules/storage/nfs`) | a `.mount` unit per share of the lab's `nas` the host's services use, at `/mnt/nas/<share>`, enabled and started (never restarted: the share is in use), ordered to unmount before `rpc-statd` stops, which releasing NFSv3 locks waits on, with the share's `options`, else the host's `nas.options`, else the lab's; with the host's `nas.tmpfs`, first a tmpfs on that directory of a read-only root, such as MicroOS's `/mnt`, for the mount points; and `nfs-heal.timer`, every 2 minutes mounting a share left unmounted, as when the NAS was still booting, or remounting one whose handle went stale, then restarting the running pods whose containers mount it |
| `edge.wireguard.forwarder` | WireGuard (`wg-quick@wg0`) to `peers`, its key generated on the host before it first starts and never leaving it, and the host's whole firewall in nftables: `ports` DNATed to a peer's tunnel addresses without masquerading, only replies leaving the tunnel, TCP MSS clamped, SSH from `sshFrom`, a monthly egress quota on `interface`, and the image's `InstanceServices` rules; `forwarder-firewall.service` loads it, keeping the quota's count across reloads and reboots, with timers saving it every 10 minutes and resetting it on the 1st (UTC); with `allowCountries`, ports are forwarded only from those countries' addresses, which `forwarder-countries.timer` downloads daily from ipverse/country-ip-blocks, and every apply too, forwarding nothing until the first. The image's `rules.v4` emptied, and forwarding on with `accept_ra = 2` |
| `logs.journal` | `systemd-journal-remote`, and a drop-in for `systemd-journal-upload.service` sending the journal to `url` with an X.509-SVID of its own: `ExecStartPre=` fetches it with `spire-agent api fetch x509` into its `RuntimeDirectory`, which only its dynamic user reads, the agent attesting it as `systemd:id:systemd-journal-upload.service`; `journal-upload-restart.timer` restarts it every 12 hours, which resumes from its cursor, so its SVID is never older than the agent's renewal plus 12 hours. Needs `spire.agent`, and an entry from `spire.#Entries`' host workloads. On a host whose platform's `lsm` is `selinux`, enforcing openSUSE's policy, which lets journal-upload reach journal-remote's port alone, a policy module, `hl-journal-upload`, labels `url`'s port as `journal_remote_port_t` and the SVID's directory as the uploader's own state, `systemd_journal_upload_var_lib_t`, which it may read; the URL must name a port of 1024 or above |
| `restic` (provided) | restic, and the `restic-succeeded@` and `restic-failed@` units the backups run, pushing the result to a Gatus external endpoint when the host's services set `backup.restic.report` |
| `spire` (provided, `modules/workloadidentity/spire`, from the lab's `identity`) | the SPIRE agent from the lab's `identity.version`, its musl release for the host's arch checked against `identity.agent.sha256`, its config, dialing `<identity.server.service>.<identity.domain>`, and the host's DevID certificate and TPM blobs from `hl host devid`, in `identity.devid`, attesting with `tpm_devid`; `tpm-udev`, the unit reaching `/dev/tpmrm0` as its only device beyond the pseudo-devices (`DevicePolicy=closed`, group `tss`); or, on a host whose `identity.attest` is `x509pop`, without a TPM, its certificate, attesting with `x509pop`, the key in `/etc/spire-agent/x509pop/<fingerprint>.key`, readable by root alone, passed to the agent by `LoadCredential=`, and no device beyond the pseudo-devices; a `spire-agent` system user, and a hardened `spire-agent.service` with the Workload API socket in `/run/spire/agent/public`, started only once `spire-agent healthcheck` passes, which needs it attested; `gcp-svid`, printing a JWT-SVID as Google's executable-sourced credentials expect; `jwt-svid`, writing one to a file |
| `spire-server` (filled in by `hl.#Lab` from `identity`, `spire.#Server`) | the service `identity.server.service` names, which the lab places (`host`, `uid`, `network`) and backs up: the SPIRE server from `identity.server.image`, its `server.conf` attesting agents with `tpm_devid` against the hosts' DevID certificates (`identity.devid`, and `identity.next` while one is replaced) and `identity.server.endorsementCAs`, and with `x509pop` against the certificates of hosts without a TPM, each its own CA, issuing JWT-SVIDs as `jwtIssuer`, and publishing its bundle with `bundlePublisher` (`s3`, its credentials as the secrets `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY`); a one-shot reconciler (`sidecars.spireEntries`) applying `entries.json`, `spire.#Entries`: the entries of the services with a SPIFFE ID, each parented on its host's agent, repeated for each ID it may hold (`-1`, `-2`... after the first), and selecting `systemd:id:user@<uid>.service`, with `workloadidentity.dnsNames` as DNS SANs; of the units services' facets export (`schema.#Exports`), such as restic's offsite copy, `spiffe://<trust domain>/backup/<svc>`, selecting `systemd:id:<svc>-offsite.service`; and of the units hosts' modules export, such as `logs.journal`'s, `spiffe://<trust domain>/host/<host>/journal-upload`; and the key broker (`sidecars.keybroker`), its master sealed to the host's TPM as the credential `master`. The lab may add containers of its own to the service |
| `gpu.udev` | `/etc/udev/rules.d/70-hl-render.rules`, making the GPU's render nodes, `/dev/dri/renderD*`, `0666`, as systemd does upstream, and applied to the nodes present as its trigger: a service's rootless container given one in `devices` runs as subordinate ids, in none of the host's groups such as `render`. Card nodes, the display, keep their mode. Removing it leaves the present nodes 0666 until udev next changes them or the host reboots |
| `ssh.sshd` | `/etc/ssh/sshd_config.d/00-hl.conf`, read before the distribution's config and later drop-ins: keys alone, no password, keyboard-interactive or root login, and with `mldsaHostKey`, the `ssh-mldsa44-ed25519` host key offered first whatever the crypto policy lists; with `allowUsers`, only those users may log in; restarting `ssh.service` on Ubuntu or `sshd.service` on openSUSE, which leaves open sessions up |
| `service` | a whole service from `#Service`: see [Services](#services) |

A module needing a program declares its Debian package with `b.Package(...)`, renamed for a host installing openSUSE's where the names differ. Packages are installed when missing and never removed. Declaring a package on a platform without a package manager fails compilation: the JetKVM has none.

## Services

A service is one instance of the `service` module, whose core options are `service.#Service` (`modules/service/service.cue`, which documents each option). A facet adds a feature to a service through a field of its own, named for a concept rather than a tool: `backup`, `edge`, `https`, `mesh`, `mtls` and `workloadidentity`. The field holds the options every implementation of the concept shares, from the concept's package (`modules/<concept>`), and one key naming the implementation, holding its own, from the implementation's package: `backup.restic` (`modules/backup/restic`), `edge.cloudflared` (`modules/edge/cloudflared`) or `edge.wireguard` (`modules/edge/wireguard`), `https.caddy` (`modules/https/caddy`), `mesh.tailscale` (`modules/mesh/tailscale`), `mtls.ghostunnel` (`modules/mtls/ghostunnel`) and `workloadidentity.spire` (`modules/workloadidentity/spire`). A rule making one facet imply another, such as mTLS implying `workloadidentity`, lives in `facets.cue`. An implementation registers as `<concept>.<key>`, so another, such as `backup.kopia`, plugs in without changing the concept or the service. `hl.#Service` (`facets.cue`) is the core and a field per facet hl registers, which a test keeps in step with the Go registry. A facet's Go type decodes its field and implements `modules.Facet`: its `Extend` adds containers, volumes, files, secrets and units to the service's `pod.Pod` and bundle, its units after the service's own. A facet implementing `modules.Finisher` also reads the finished pod, as backups do its volumes, so a facet's volumes are restored with the rest. A service names the host it runs on in `host`; each is compiled into its own bundle, scoped to the service, so `hl apply media` touches media's files and units only.

`hl.#Lab` types each service as `#Service`, names it by its key and gives it its network's declaration as `net`, and the lab's `identity`, `sso` and `nas`, the NFS server and its `shares` by name, which a volume or a restic repository names as `nfs: {share, path?}` (a volume's also `ro`), for the host to mount at `/mnt/nas/<share>`. The spec fills in what every service shares (`testdata/lab/services.cue`, abridged):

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

A service behind SSO, its traffic held in a VPN container's tunnel (`testdata/lab/media.cue`, abridged):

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
	smtp: {}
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

The key broker's container, which the service module adds to a pod, takes its image from the lab's `sidecars`, `schema.#Sidecars`, whose default is hl's own image; a facet's sidecar takes its image from its implementation's `image`, such as `https.caddy.image` or `mtls.ghostunnel.image`, and an extension's from its own, such as `smtp.image`. A lab points one at a fork or a mirror for every service:

```cue
sidecars: keybroker: "mirror.example.com/keybroker:latest"
services: [_]: smtp?: image: "mirror.example.com/smtp-relay:latest"
services: [_]: mtls?: ghostunnel: image: "mirror.example.com/ghostunnel:latest"
```

### What a service gets

- **A user and a network.** A Linux user and group named after the service, with its uid, lingering; a network namespace with a macvlan on `network`, declared in `networks` as `<name>: macvlan: {vlan: 10}`, or `macvlan: {}` for the link untagged, its MAC derived from the uid (uid 2004 → `b2:3f:d8:00:20:04`), configured by DHCP. A network or DHCP unit change restarts that unit, which re-creates the macvlan inside the same namespace; the pod keeps running. Without a `network`, the pod is on podman's default network instead, in a namespace of its own reaching out through the host, its `ports` (1024 and up) published on the host's address; on a network declared `host: {}`, it shares the host's own namespace, as a VPN client like Tailscale needs. Both refuse `https`, `mtls`, `edge.wireguard` and `credentials`, which need a macvlan, and `hl.#Lab` refuses two services publishing one port on a host.
- **A pod.** `.pod`, `.container` and `.volume` quadlets in the user's manager. Containers default to `user: "10001"`, `caps.drop: ["ALL"]`, `noNewPrivileges` and `autoUpdate: "registry"` with `Pull=newer`; a container opts out of each. Container dependencies (`requires`, `bindsTo`, `upholds`, `after`) name other containers. A container whose app re-reads its config on a signal sets `reloadSignal`, and another listing it in `reloads` has it reloaded each time that one starts. `oneshot` runs once per pod start, like a migration. A container's `quadlet` adds quadlet keys hl doesn't type, by section (`quadlet: Container: ShmSize: "1g"`, a list for a repeated key), after hl's own; a `[Container]` key an option sets is refused. Every quadlet hl renders goes through podman's own quadlet conversion when it renders, at `hl check` too, so an unsupported key or a bad value fails with podman's error. A container's quadlet restarts that container; the pod's and the volumes' restart the pod.
- **Files and secrets.** Data files in `~/.config`, or a directory of it, text or `parts` joining text and secrets, embedded with CUE's `@embed` so a config stays a plain file; they live in `<spec>/<service>/`, as embedded files must sit under the CUE file's directory. A file changing restarts the pod, unless `restart: false` for one the app watches, which it mounts by its directory: hl replaces the file, and a container that mounted the file itself keeps the old one. Podman secrets scoped to the user: a secret, or `parts` joining secrets and text, where a part may be the HMAC of a secret or its bcrypt hash. `derive: {}` asks the key broker, in the pod of the lab's SPIRE server at `https://<identity.server.service>.<identity.domain>:8443`, for a secret derived from the service's SPIFFE ID, which no one stores: a `<svc>-secrets` oneshot outside the pod fetches it, as the service's SVID, into an env file on tmpfs before the pod starts. `credentials`, an extension from `modules/credentials`, are secrets sealed by hand to the host's TPM with `systemd-creds`, as `/etc/credstore.encrypted/<svc>-<name>.cred`: a `<svc>-credentials` system unit decrypts each into `/run/hl/<svc>/credentials` before `<svc>-netns-bind`, through a drop-in, marks the namespace ready, readable by its container's user alone, mapped onto the service's subordinate ids, and mounted read-only. The pod doesn't start without them, and they're never backed up.
- **Backups.** Optional. `backup` holds the named volumes and `~/.config`, skipping `backup.exclude` volumes, and adds a restore unit (see [Restoring and moving services](#restoring-and-moving-services)). Without `backup`, `hl check` and `hl plan` warn of its named volumes; `backup: false` acknowledges a service keeping no backups. It is a concept, from `modules/backup`, which reads the pod once every other facet has extended it, so their volumes are backed up and restored too. `backup.restic`, from `modules/backup/restic`, runs restic every 6 hours into the service's own repository with its own derived password. `backup.restic.report` sends each run's result to Gatus as the external endpoint `backups_<svc>`; services on one host must agree on it. `backup.restic.offsite` copies the repository daily to its folder of a Cloud Storage bucket, as `spiffe://<trust domain>/backup/<svc>` through workload identity federation, forgetting old snapshots on every run and pruning on Sundays.
- **Mesh.** `mesh: {port}` serves the service on a private network of known devices, proxying HTTPS to `port` on localhost. It is a concept, from `modules/mesh`. `mesh.tailscale: {authKey}`, from `modules/mesh/tailscale`, serves it on a Tailscale network as `https://<svc>.<tailnet>.ts.net`, with Tailscale's certificate: a `tailscale` sidecar runs tailscaled in userspace, logs in with `authKey` (a podman secret) only when the node in its volume isn't, and `tailscale serve` proxies HTTPS to the port. It needs nothing inbound, so it works on podman's default network; restores carry the node's volume, so a moved service keeps its name. `mesh.tailscale.image` sets the sidecar's image.
- **HTTPS.** `https` adds a proxy terminating TLS for `domains`. It is a concept, from `modules/https`. It proxies to `port` on localhost, or `routes` to other ports; `http3: false` keeps it to HTTP/1.1 and HTTP/2, without advertising HTTP/3, for a service behind an edge carrying TCP alone. `https.timeouts.send` sets how long the proxy lets a write to a client stall before closing the connection, for clients that read ahead and then pause; without it, the proxy's default. `https.auth` puts it behind the lab's single sign-on, `sso: {issuer, kind}` at the top of the spec, whose `issuer` it signs in with unless it names its own; its client authenticated either with a `clientSecret` from a podman secret or, with `clientAssertion: "spiffe"`, with the service's JWT-SVID through the Workload API, for an issuer accepting it (`sso.kind: "pocketid"`); `bypassPaths`, `bypassQuery` and `bypassHeaders` skip it, or `paths` limits it to those paths and the OIDC callback; `setHeaders` injects headers from secrets, and `forwardClaims` the user's ID token claims, removing a client's own copies from every request; `callbackPath` moves the OIDC callback off `/auth/callback`, for a service serving that path itself; `logoutPath` signs the user out, of PocketID too. `https.bearer` puts it behind the same issuer for clients that aren't browsers, such as MCP clients, in place of `auth`: they sign in with the issuer themselves, as one of `clientIDs`, and send an access token for `resource`, which the proxy checks against the issuer's keys, serving the resource's metadata (RFC 9728) so clients find where to sign in, for an issuer issuing JWT access tokens for an API (`sso.kind: "pocketid"`); `forwardClaims` sets headers from the token's claims. `https.caddy`, from `modules/https/caddy`, is a Caddy sidecar with the caddy-pocketid plugin (`pocketid_bearer` needs v0.5.0 or later), its certificates as `https.caddy.acme` says: from Let's Encrypt through a DNS-01 provider, `dns: cloudflare: token` (a podman secret), `dns: cloudflareSTS: {}` (cloudflare-sts, as its `<spiffeID>:acme` profile allows, implying `workloadidentity`) or `dns: generic` (any provider the image has a plugin for, by its Caddy module's name: `env` sets the sidecar's environment from podman secrets, and `options` are the provider block's lines, reading them as `{env.NAME}`), with an optional account `email`; or `internal: {}`, Caddy's own CA. `https.caddy.acme.dns` also sets Caddy's `resolvers`, `propagation_delay` and `propagation_timeout` for its DNS-01 challenges, on a network whose DNS lags behind the zone's; without it, Caddy's defaults. The send timeout is Caddy's `write_idle`, 1 minute by default. `https.caddy.image` sets the sidecar's image.
- **Edge.** `edge` reaches the service from the internet through a host outside the home, with nothing open at home: `edge.domains`, public hostnames served over HTTP, `https.domains` by default with `https`, and `edge.ports`, TCP ports passed through as they are. It is a concept, from `modules/edge`; each implementation refuses what it can't carry. `edge.cloudflared`, from `modules/edge/cloudflared`, adds a cloudflared sidecar carrying HTTP alone: with `token`, the tunnel's token as a podman secret, its hostnames configured in Cloudflare; with `id`, a locally-managed tunnel whose credentials come from cloudflare-sts as the service's SVID, and whose ingress sends each of the edge's domains to the service's `https` proxy, or, without `https`, to its `port`. It needs no macvlan network of its own. `edge.cloudflared.image` sets cloudflared's image.
- **Workload identity.** `workloadidentity` gives the service a SPIFFE ID, `spiffe://<trust domain>/svc/<name>`. It is a concept, from `modules/workloadidentity`; `workloadidentity.dnsNames` adds DNS SANs to the service's SVIDs, for a caller checking the name it dialed. `workloadidentity.spire`, from `modules/workloadidentity/spire`, has the host's SPIRE agent issue them; it renders nothing in the service's bundle, as `spire.#Entries` reads it. A lab sets it once for every service that gets an identity, with `services: [_]: workloadidentity?: spire: {}`. It needs the lab's `identity`, `schema.#SPIRE`: the trust domain, the domain services' names are in, the SPIRE `version` and, for the agents hl adds to hosts using an identity, each arch's `sha256` and the `trustBundleURL` they bootstrap from; each such host's agent attests with the DevID `hl host devid` wrote under `identity.devidDir` (`spire/devid` by default) as `<host>.pem`, `.pub` and `.priv`, which hl reads at load as the host's `identity.devid` unless the spec sets it, and `<host>.next.pem` as `identity.next` while a DevID is replaced.
- **mTLS.** `mtls` has services call one another over mutual TLS, each end authenticated by its SPIFFE ID. It is a concept, from `modules/mtls`, which checks the options and the ports; `mtls.ghostunnel`, from `modules/mtls/ghostunnel`, carries it through ghostunnel sidecars. A ghostunnel server accepts the `callers`' SPIFFE IDs and forwards to `target`; a caller setting `get` gets a server of its own instead, on its own `port`, through which the https proxy passes only a bodiless GET of those paths. One setting `requests` is limited the same way to those methods and paths, a path ending in `*` matching by prefix, with its bodies and queries passed on, unless `query` replaces every request's query string; `dropHeaders` removes headers it may not set. Limited callers setting the same `port` share its server, and must be limited alike: the proxy can't tell them apart, as ghostunnel passes on their requests, not their IDs. A limited caller's own `target` sends its requests to another port of the app's, like a second listener for it alone, and is its `localPort` by default. A caller that is a host's unit rather than a service, such as `logs.journal`'s `journal-upload`, sets `host: {name, unit}`, from which `hl.#Lab` derives its `id`, `spiffe://<trust domain>/host/<name>/<unit>`, and checks that the host's modules register that unit; the host module's registration entry parents it on the host's agent. `mtls.calls` adds a ghostunnel client per callee on `127.0.0.1:<localPort>`, which the pod resolves under the callee's name. `hl.#Lab` wires a call from the callee's side, so `calls: <callee>: {}` is enough: `localPort` is the target the callee forwards it to, the caller's own or the callee's; `address` is the callee's listener for it, its own `port` or the callee's, at the callee's `mtls.dnsName`, `<callee>.<identity.domain>` by default, on a macvlan network, or at its host's address otherwise; and `spiffeID` is the callee's. A caller that is a service gets its `id` the same way. Each can be set instead. A container whose app fetches SVIDs itself sets `workloadAPI`, which mounts the agent's socket and sets `SPIFFE_ENDPOINT_SOCKET`; one whose app reads a token from a file at start sets `jwtSVID`, whose `ExecStartPre=` runs the host's `jwt-svid` before each start, writing a JWT-SVID for its `audience` to tmpfs, mounted read-only at its `path`.
- **Sidecars from elsewhere,** extensions each adding a field of its own (`modules/smtp`, `modules/matrix`, `modules/oidc`), with the Workload API: `smtp` adds [smtp-relay](https://github.com/pdeslaur/hangar/tree/main/cmd/smtp-relay) on `127.0.0.1:2525`, sending through cloudflare-sts; `matrix` adds [matrix-relay](https://github.com/pdeslaur/hangar/tree/main/cmd/matrix-relay) on `127.0.0.1:8090`, an end-to-end encrypted Matrix session; `oidc` adds [oidc-relay](https://github.com/pdeslaur/hangar/tree/main/cmd/oidc-relay) on `127.0.0.1:8095`, authenticating an app's own OIDC client with the service's JWT-SVID. Each implies `workloadidentity`, and `matrix` adds its call to tuwunel-svid-sts to `mtls.calls`; `image` sets each sidecar's image.
- **Forwarded ports.** `edge.wireguard`, from `modules/edge/wireguard`, receives `edge.ports`, which a `forwarder` host forwards to the service: a root `<svc>-wireguard.service`, bound to the network unit, creates `wg0` inside the namespace, so it dials the forwarder from the service's macvlan, its key generated on the host and never leaving it. Source routing sends back through the tunnel only what came through it; the service's own traffic keeps its network's route. Its peer allows any source, as clients' addresses arrive unchanged, so nftables in the namespace accepts only the forwarded ports on `wg0`. A 25-second keepalive holds a NAT open, and the namespace uses BBR. `hl.#Lab` wires both ends from the lab's `wireguard: {ipv4, ipv6, keys}`: the forwarder names the service in its `ports`, and the service gets `edge.ports`, its tunnel addresses from its uid under the prefixes (`ipv4` defaults to `10.99`; `ipv6` is a unique local /48 of the lab's), and the forwarder as its peer, at the forwarder's `endpoint` and `listenPort`; the forwarder gets its own addresses, the prefixes' first, and the service as a peer. Public keys are `wireguard.keys`, by forwarder host and by service, which hl reads from `wireguard/<name>.pub` under the spec unless the lab sets them, and writes there itself: the agent reports the public half of each key its host generated once applied, and `hl apply` and `hl host apply` write it when it's new or changed, saying so, so the other end gets it on its next apply. A peer without one yet, as before its host first generated it, is forwarded to but not in the tunnel.
- **The rest.** `apparmor`, an extension from `modules/apparmor`, adds rules to a host AppArmor profile through `/etc/apparmor.d/local/`, reloaded when they change, on a host enforcing AppArmor; `timeZone` for every container; `sysctls` and `devices` per container. Pods keep running when their last container exits (`--exit-policy=continue`, not quadlet's `stop`), so `Restart=` brings a lone container back.

Every option that fetches SVIDs implies `workloadidentity` (`facets.cue`). The module checks references when it renders, so `hl check` catches them: container dependencies and `reloads` name other containers, a container's secrets are the service's, `workloadAPI`, `jwtSVID` and client assertions need `workloadidentity`, the sidecars' ports are free in the pod, and no container takes a sidecar's name.

### Fleet-wide data

Some services need the whole fleet: dns01proxy needs an account per host running `lego`, the SPIRE server an entry per service with a SPIFFE ID. CUE computes these with comprehensions over `hosts` and `services` and passes them as options of the instance that renders them, so modules keep seeing only their own options and host: the lab for dns01proxy, from `(hl.#LegoInstances & {"hosts": hosts}).out`, each host's lego instances with their domains and `dns` (`testdata/lab/dns01proxy.cue`), `hl.#Lab` itself for the SPIRE server.

## Platforms

| | `schema.#Debian` | `schema.#Ubuntu` | `schema.#MicroOS` | `schema.#JetKVM` |
|-|---------|-----|---------|----------|
| Architecture | the host's | the host's | the host's | linux/arm/v7 |
| Access | SSH, then sudo | SSH, then sudo | SSH, then sudo | SSH as root (Developer Mode) |
| Init | systemd | systemd | systemd | BusyBox init, `/etc/init.d/S*` scripts |
| Packages | apt | apt | transactional-update, after a reboot | none: binaries ship in the bundle |
| Security module | AppArmor | AppArmor | SELinux | none |
| Network configuration | the host's: `netplan` or `networkmanager` | netplan | NetworkManager | left alone |
| Persistent storage | everything | everything | everything but the read-only root | `/userdata` only; firmware updates replace the root filesystem |
| File transfer | stdin over an exec session | same | same | same; no sftp-server needed |
| Agent state | `/var/lib/hl` | `/var/lib/hl` | `/var/lib/hl` | `/userdata/hl` |
| Services | yes | yes | yes | no |

Platforms are operating systems, not machines: a Raspberry Pi running Ubuntu is `schema.#Ubuntu & {arch: "arm64"}`, one running Raspberry Pi OS `schema.#Debian & {arch: "arm64", netconfig: "networkmanager"}`. A cloud instance is its OS too; a bastion, not the platform, says how it's reached. `#Debian` makes the host name what configures its network, as stock Debian's ifupdown isn't one hl writes for.

`#MicroOS` is openSUSE MicroOS. Its root is read-only and updated in snapshots: packages go into a new snapshot with `transactional-update`, there only once the host boots into it, so an apply that installs one stops after installing, as does one finding a snapshot already waiting (`/run/reboot-needed`): the agent exits with status 75. `hl host add` and `hl host apply` then ask whether to reboot the host; on yes they reboot it, wait for its SSH to answer with a new boot ID, and apply again. Without a terminal to ask on, they stop. The host sets its `arch`.

The platform picks the agent binary, its state directory and the agent's init driver:

- **initd**: `/etc/init.d/<name> start|restart|stop`. "Enabled" is the script existing in `/etc/init.d`; there's no reload step.
- **systemd**: the system manager, plus one user manager per service user.

Because the agent's state lives in `/userdata`, a firmware update that wipes `/etc/init.d` shows up as drift: the manifest lists `S99lego-renew` but the file is gone. `hl host plan` reports it as a restore and `hl host apply console` writes it back.

## Bundle

What the compiler produces for one scope of a host, with secrets and downloads as references:

```go
type Bundle struct {
	Host     string
	Scope    string   // "host" for the host layer, or a service name
	Platform Platform // Arch, StateDir, Init, Sudo
	Packages []string // named for the platform's package manager, installed when missing; never removed
	Users    []User   // name, uid, gid, home, shell, linger; removed only by hl remove --purge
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

type Unit struct {
	Manager       Manager  // {Init, User}; User "" is the system manager
	Name          string
	OnChange      OnChange // Restart, or Start for units whose start re-applies everything
	Enable        bool     // enable at boot; quadlet units are enabled by their [Install]
	IgnoreFailure bool     // log a failed start instead of failing the apply
	Main          bool     // what restarting the scope restarts: a service's pod
}
```

A file with a secret part is sensitive: its contents never appear in logs, diffs or snapshots, where secrets show as `«op://Lab/Secrets/DNS01_PROXY_KEY hmac:console»`. Its diffs compare redacted contents, each secret replaced by `REDACTED`: the CLI sends them with the file, and the agent keeps them in its manifest, so a later plan never reads the file from disk. A file changed on the host gets no diff.

Before sending, the CLI resolves every secret of the host in one call, fetches artifacts into the cache (checked against their checksum, then extracted), and reduces each file to its sha256: the resolved bundle. Contents travel separately as blobs keyed by hash. The scope bounds removals: an apply only removes what its own scope left behind.

## Agent

`hl-agent` is a separate binary from `hl`: no CUE, no 1Password SDK, no SSH client, so it stays small enough for a JetKVM (about 5.4 MB for armv7, a third of it go-tpm and crypto/x509 for `hl-agent devid`). `go generate ./internal/agentbin` builds it for linux/arm64, linux/amd64 and linux/arm/v7, and `hl` embeds all three.

An apply is three exchanges over one SSH connection, however many bundles (the host layer and its services) go to the host:

1. **Agent**: `uname -m` and a check for `<state>/bin/hl-agent-<sha256>`. If it's missing, stream the binary over stdin (`cat > ….tmp`, `chmod`, `mv`) and delete other versions. This needs only `sh` and `cat`. Every command does this first, `hl plan` included: the agent is tooling, not managed state.
2. **Manifest**: `hl-agent manifest` takes the paths of every bundle and returns the last manifest and the sha256, owner and mode on disk of those paths. The CLI uses it to send only blobs whose contents differ.
3. **Apply**: `hl-agent apply` with a tar on stdin: `bundles.json`, the resolved bundles in the order they apply, then `blobs/<sha256>` for all of them. With `sudo`, it runs through `sudo -n`. It returns a JSON report per bundle on stdout and logs JSON lines on stderr, which `hl` relays with the host's name.

`hl-agent apply --dry-run` takes only `bundles.json` and reports what an apply would do. That's `hl plan`, two exchanges.

Reconcile runs under one exclusive lock on the state directory, for all the bundles. Bundles may not share a scope, a user or a path. Every bundle is planned before anything changes, so an error in one leaves all of them unapplied. Each step then runs for every bundle in the order sent, except reloads, which run once per manager across bundles, and units: the host layer's start first, then every service's concurrently, each service's in order, so a slow pod restart doesn't hold up the rest. Steps that don't apply to a platform are skipped:

1. **Packages**: `dpkg-query` or `rpm -qa` once; `apt-get install` the missing ones, or `transactional-update pkg install` them and stop until a reboot. Then **requirements**: each program a bundle requires runs with `--version`, and one older than its minimum, such as podman older than 5.7.0, fails the apply naming both; it is checked at planning, before anything changes, unless a planned package installs it.
2. **Users**: create missing users and groups; a user that exists with another uid or gid fails the apply. Enable lingering if needed and wait for `user@<uid>.service`.
3. **Plan**: compare each directory and file with disk and the manifest:
   - *create* a missing file; *restore* one the manifest lists but that is missing;
   - *update* one whose contents differ (noted "modified on host" when disk also differs from the manifest) or whose owner or mode differ;
   - *adopt* one that already matches but isn't in the manifest, or is another scope's, without writing it;
   - *record* one that already matches but whose manifest entry differs, e.g. the unit it restarts, without writing it;
   - *remove* a manifest entry of the bundle's scope that left the bundle, unless another bundle of the exchange claims it: a file moving scope is handed over.
4. **Dirs**: create and chmod/chown. Missing parents are created 0755 with the directory's owner, so a volume directory under a new user's `~/.local/share/containers` doesn't leave podman's storage owned by root.
5. **Files**: stream every needed blob to `<path>.hl-tmp` next to its target, checking its sha256, so large files never sit in memory. Only once every blob has arrived and matched, set owner and mode and rename into place. A missing or corrupt blob leaves every file untouched.
6. **Removals**: stop units of the scope that left the bundle, disable those enabled at boot, then delete their files. Entries of other scopes are never touched, so a service apply can't remove host files. A bundle that declares nothing removes its whole scope, which the manifest then forgets: that's `hl remove`, which deletes a service's macvlan before the same MAC appears on another host.
7. **Podman secrets**: `podman secret inspect` reads each secret's `hash` label, the value's sha256; `podman secret create --replace` writes a changed one, value on stdin, and its unit restarts. Values are held in memory, never written to disk. A labelled secret its bundle no longer declares is removed once the units have run; one without the label, created by hand, is left alone.
8. **Manifest**: write `manifest.json` (path → sha256, owner, mode, unit, scope; units by scope; users by the scope that declared them) before any unit runs, so a failing unit doesn't leave written files unaccounted for.
9. **Reload**: `daemon-reload` once per manager whose unit, drop-in or quadlet files were written or removed. Then delete the users an empty bundle lists in `RemoveUsers`: `loginctl disable-linger`, stop `user@<uid>.service`, and `userdel -r`. The agent only deletes a user it created for that scope, never a uid below 1000, nor the owner of another scope's file. Then the host's own `podman-user-generator --dryrun` runs as each bundle user, every apply, and a unit it can't convert fails the apply before any unit starts: hl validates quadlets with the podman it links, which may know keys the host's doesn't.
10. **Triggers**: a file may name a command (`apparmor_parser -r <profile>`, `netplan apply`) that runs once, as root, after its contents change and before units; plan lists it as `run`.
11. **Units**: `enable` the units that ask for it, then `restart` a unit whose files changed if its `OnChange` is restart, and `start` it otherwise. Starting is idempotent: systemd ignores a running unit, init scripts check their pid file. A unit `PartOf` another, like a container of a pod, is only ever restarted, when its files changed and its `PartOf` unit's didn't: starting or restarting the pod does the container's too. A bundle marked `HoldMain` leaves its `Main` units, and the units part of them, alone. A unit that fails to start or restart counts as failed only if it isn't active within a minute, while its manager restarts it: hosts apply concurrently, so what it needs, such as a service on another host, may be restarting too. hl gives every container `Restart=always` and `RestartSec=5s`, slower than systemd's start limit of 5 starts in 10s, so it keeps retrying until that's back.

An apply is a no-op when it writes no file and restarts nothing; units are still started. User managers are driven with `systemctl --user -M <user>@.host` and podman with `runuser -u <user>`, locally on the host, so their cost doesn't scale with SSH latency.

The other agent commands:

- `hl-agent status` reports, for each scope, when it was last applied and the state of the units the manifest records for it, asking each manager once. A user manager runs only its service's units, so its other failed units are reported too: quadlet generates container units no bundle declares.
- `hl-agent restart` restarts each scope's `Main` units, concurrently, under the apply lock, waiting for one that fails as an apply does.
- `hl-agent stop` stops them the same way, each scope's in reverse order. They stay stopped until a restart, an apply restarting them, or a reboot.
- `hl-agent run-stopped` stops a scope's `Main` units, starts a unit and waits for it, then starts the `Main` units again unless `KeepStopped`. If the unit fails, they stay stopped.
- `hl-agent devid` makes a DevID key in the TPM, through the kernel's resource manager `/dev/tpmrm0`, and returns its public area, its private part encrypted to the TPM, and a certificate the key signed for itself. It writes nothing on the host.

## CLI

```
hl check                     load and validate the spec, render every host, no network
hl plan    [service...]      render services, dry-run on their hosts, print the diff; all by default
hl apply   <service...>      render and apply services; never touches the host layer
hl status  [service...]      units hl applied to services that aren't active; -a for all
hl logs    <svc>             its journal, units and containers; -f follows, -c one container, --since, -n
hl exec    <svc> -- <cmd>    run a command in its app container; -c picks another
hl restart <svc...>          restart the pod; -c restarts some of its containers
hl stop    <svc...>          stop the pod until restart, an apply restarting it, or a reboot
hl backup  <svc...>          back up its volumes now, with the pod stopped
hl restore <svc> [snapshot]  apply it, then replace its volumes with a backup snapshot
hl move    <svc>             move it, with its data, to the host the spec now places it on
hl remove  <svc>             stop it and delete its files wherever the spec doesn't place it; --from names the hosts

hl host plan   [host...]     the same as plan, for hosts' own layers
hl host add    <host>        first apply of a host's layer
hl host apply  <host...>     apply hosts' layers again
hl host status [host...]     a host's layer and every service on it; -a for all
hl host devid  <host>        make the key its SPIRE agent attests with, in its TPM or on its disk; writes the certificate under the spec
hl host ssh-proxy <host>     connect stdin and stdout to the host's SSH port: ssh's ProxyCommand
```

The top level is services, the unit a spec is mostly made of; commands about hosts are under `hl host`. Keeping the host layer out of `hl apply` means a service deploy can never run `netplan apply`.

- `plan` and `status` take services, `host plan` and `host status` hosts; the spec keeps the names disjoint, so a host given to a service command gets an error naming the host command. Each scope is a separate bundle, planned over its host's one connection, and hosts are planned concurrently.
- `host add` refuses a host whose layer was already applied, and `host apply` one whose layer never was, so the first apply of a host layer is always deliberate.
- `host devid` writes `<host>.pem`, `.pub` and `.priv` under the spec's `identity.devidDir` (`--dir` changes it), or `<host>.next.*` with `--next`, a DevID replacing the host's: once the server has applied it, accepting both agent IDs, rename them to `<host>.*` and apply the host. It prints the certificate's SHA-1 fingerprint, the end of the agent's SPIFFE ID. The key is ECDSA P-256, created under SPIRE's high-range ECC storage root key and bound to the TPM (`fixedTPM`, `fixedParent`), and the certificate names the host and never expires. A new DevID is a new agent ID, so it refuses to overwrite one without `--replace`. On a host whose `identity.attest` is `x509pop`, the host makes an ECDSA P-256 key on its disk instead, `/etc/spire-agent/x509pop/<fingerprint>.key`, readable by root alone, and signs the certificate with it: only `<host>.pem` is written, which hl reads as `identity.x509pop`.
- `remove` plans an empty bundle of the service's scope on every host but the one the spec places it on, and applies it where that changes something; it also cleans up after a service moved by hand. A service removed from the spec, or renamed, keeps running until then. `--purge` also deletes its user, home and volumes; `--dry-run` only plans.
- `logs` runs `journalctl _UID=<uid>` over SSH, since every process of a service runs as its user. `exec` runs `podman exec` through `systemd-run --user -M <svc>@`, without stdin or a terminal, so it runs commands, not shells. `restart -c` restarts containers through their units, which also starts a sidecar that failed. None of them needs the agent, except `restart` without `-c` and `stop`.

`hl` connects with `golang.org/x/crypto/ssh`. Like `ssh`, it takes the agent from `IdentityAgent` in `~/.ssh/config`, falling back to `SSH_AUTH_SOCK`, also where it says `none`, and the user from `User` there when the spec has none. Host keys are checked against `~/.ssh/known_hosts`, offering only the key types listed there for the host. Before a security key (`sk-*`) signs, hl asks to touch it, naming the host, since the agent signs without a word: on a terminal, as a line animated in place below the rest, which `✅ Security key touched` replaces once it signs (or `❌`, red, if it doesn't); elsewhere, as two lines. Logging uses `log/slog` through `clog`, with `internal/console`'s handler: the time, the host a line is about in an aligned column, then the message; levels show as colors, not labels (errors red, warnings bold yellow, debug dim), only on a terminal and without `NO_COLOR`.

### Bastions

A host with no public SSH sets `ssh.bastion`, a provider's managed access service, and `ssh.host` to the address the bastion reaches, such as a private IP. `transport.Dial` then speaks SSH over the connection the provider returns, checking the host's key as it would without one:

```go
// bastions.Bastion
type Bastion interface {
	Dial(ctx context.Context, addr string, auth SSH) (net.Conn, error)
}
```

`auth` holds the agent's keys and a client configuration checking host keys against `~/.ssh/known_hosts`, for a provider reached over SSH itself. Providers live in `bastions/<provider>/`, their CUE options beside their Go code, and register themselves from their `init`, the way modules do; `bastions`'s test checks each provider's options in Go and CUE match. The bastion's own host key must be in `known_hosts` too.

- **`oci`** (`oci.#Bastion & {id, region}`): an OCI Bastion. hl reuses an active port-forwarding session named `hl` to the host's port 22, made with one of the agent's keys and lasting 30 minutes more, or creates one for 3 hours and waits for it, about a minute. The bastion refuses security keys, so a new session gets its own ed25519 key, generated by hl and added to the agent for the session's 3 hours: it never touches the disk, and only logs in to the bastion, the host behind it still checking the agent's own keys. A session's key reaches the bastion host seconds after the session is active, so logging in to a session less than two minutes old is retried every 5 seconds. It logs in to `host.bastion.<region>.oci.oraclecloud.com` as the session and opens a `direct-tcpip` channel to the host. It signs API requests with the session token of `~/.oci/config`'s profile (`profile`, `DEFAULT` by default), which `oci session authenticate` writes; no API key.

`hl host ssh-proxy <host>` gives plain `ssh` the same connection:

```
Host 10.20.0.10
  ProxyCommand hl host ssh-proxy relay
```

Under `IdentityAgent none`, ssh unsets `SSH_AUTH_SOCK` for its `ProxyCommand`, so pass the agent explicitly: `ProxyCommand env SSH_AUTH_SOCK=$HOME/.ssh/agent.sock hl host ssh-proxy relay`.

## Restoring and moving services

### Restore

`hl restore <svc> [snapshot]` puts a service's volumes back from its backups: `latest`, the default, or a snapshot ID. Uses: a corrupted database, a bad upstream image that migrated data, a host that died.

Every backup implementation renders `<svc>-restore@.service`, a system unit template whose instance names the snapshot, and `<svc>-backup.service`, which `hl backup` and `hl move` run (`modules/backup`). As the service user, restic's runs `podman volume create --ignore` for each backed-up volume, as starting the pod would, then `podman unshare restic restore <snapshot>:<volume dir> --tag <svc> --target <volume dir> --delete` for each. Backups are taken inside `podman unshare`, so restoring the same way maps the container's uids onto whatever subuid range this host gives the user. `--delete` removes what the snapshot doesn't hold, such as a SQLite `-wal` file next to a database the snapshot replaces. `latest` is the latest snapshot tagged with the service, from whichever host took it.

`hl restore` applies the service, so its restore unit and volumes match the spec, then runs `hl-agent run-stopped` with the restore unit. If the restore fails, the pod stays stopped: its volumes may be half restored.

Not restored: `backup.exclude` volumes; `~/.config`, which hl writes on every apply; secrets, which come from 1Password or the key broker; and NAS-backed paths, which every host mounts from the same share. A volume added since the snapshot fails the restore.

### Move

Change the host a service is listed under, apply the new host's layer if the service needs something there it lacks, such as its VLAN interface or a NAS mount (`hl host plan` shows it), then run `hl move <svc>`. It finds the one other host the service is on by asking each host whose platform runs systemd, which services need, or only the host `--from` names, and keeps that session for steps 1 and 2, so each host asks for a security key once. In order:

1. **Old host**: `hl-agent run-stopped` with `<svc>-backup.service` and `KeepStopped`: the pod stops, the backup runs, and the pod stays stopped, so databases are consistent and nothing writes after the snapshot.
2. **Old host**: the empty bundle, as `hl remove` sends, which deletes the macvlan before the same MAC appears elsewhere. The user, home and volumes stay, until `hl remove --purge`.
3. **New host**: the service's bundle with `HoldMain`, so the pod doesn't start on empty volumes, then `hl-agent run-stopped` with the restore unit and `latest`, the snapshot from step 1. The pod starts once the restore succeeds.

A service whose volumes backups don't hold skips the backup and the restore. One with named volumes and no backup is refused, as moving would leave them behind; `--discard-data` moves it without them. `--dry-run` plans steps 2 and 3. A failed backup leaves the pod stopped on the old host, and `hl restart` starts it again; a failed restore leaves it stopped on the new host, and `hl restore` retries. The MAC comes from the uid, so the service keeps its DHCP reservation, IP and DNS records; its Caddy volume is restored too, so certificates aren't re-issued.

Once moved, it names what else needs applying. A service with a SPIFFE ID needs the SPIRE server applied: its entries are parented on its host's agent, so the new host's agent has none for it until then. A public key the new host reported in place of another, such as `edge.wireguard`'s, which each host generates, names the hosts whose modules hold the old one, such as a forwarder, which `hl host apply` gives the new one; `hl apply` names them too.

If the old host is unreachable, `--old-host-gone` skips steps 1 and 2 and restores the latest snapshot, at most about 6 hours old: the disaster-recovery path. Once the old host is back, `hl remove` cleans it up.

A move is a command rather than something `hl apply` infers. Applying a service whose host changed would install it fresh on the new host while the old host still runs it: the same MAC twice on the network, empty volumes, and both hosts backing it up under one tag. So `hl apply` and `hl restore` refuse a service never applied on its host that another host has applied, pointing at `hl move`, and `hl plan` warns.

This relies on backups grouping by service, not host: they forget with `restic forget --tag <svc> --group-by tags --prune`, so a service has one history wherever it ran; restores pick by tag only; and volume names derive from the service's name, so they're the same on every host.

## Code layout

```
go.mod                Go module github.com/pdeslaur/hl
cue.go                hl's CUE module, embedded
lab.cue               hl.#Lab
facets.cue            hl.#Service: service.#Service and a field per facet
pod/                  a service's pod, rendered as quadlets
cmd/hl/               CLI (cobra)
cmd/hl-agent/         on-host agent (stdlib flag)
schema/               framework CUE schema
bundle/               Bundle, File, Unit, Platform: what modules build (stdlib only)
modules/              Module, Builder, Facet, Concept, Register, Decode
modules/standard/     the modules hl ships, and the Go/CUE option test
modules/service/      the core service, and podman and netns, which every service host gets
modules/<concept>/    a concept: the options and interface its implementations share
modules/<concept>/<implementation>/
                      an implementation: Go, CUE definitions, templates
bastions/             Bastion, Register, Decode, and the Go/CUE option test
bastions/<provider>/  one provider: Go, CUE definition
internal/spec/        spec structs, CUE loading and validation
internal/compile/     host → bundles by rendering its instances; golden snapshots
internal/wire/        the agent protocol: Resolved, Manifest, Report, tar encoding (stdlib only)
internal/agent/       reconcile, users; initd and systemd drivers
internal/agentbin/    embedded agent builds
internal/transport/   SSH and local command execution
internal/console/     the terminal log handler
internal/secrets/     secret providers (1Password, the environment), HMAC and bcrypt derivation
internal/devid/       DevID keys made in a TPM, self-signed certificates
internal/artifact/    download, checksum, cache
internal/deploy/      materialize, agent install, the exchanges, report printing
testdata/lab/         a made-up homelab the tests compile
```

## Testing

All of it runs with `go test ./...`, without hosts or 1Password:

- **Spec**: the lab in `testdata/lab/` loads; fixtures under `internal/spec/testdata/` must fail (services on an initd host, a domain outside the hosts' pattern, an unknown field, an unknown init system, a service on a host that doesn't exist, a shared uid, a host and service of one name, an mTLS edge declared at one end, a port two services publish on one host, an unknown top-level field).
- **Modules**: every module's options match its CUE definition (see [Loading](#loading)), and the `service` module refuses broken references.
- **Compiler**: one `.txtar` golden snapshot per host and service of `testdata/lab` under `internal/compile/testdata/lab/` (and none left over from removed ones): a compact manifest header and every rendered file, with secrets as placeholders and verbatim static assets referenced by path; plus `TestExamplesCompile` compiling every example in `examples/` without duplicating golden trees. `go test ./internal/compile -update` rewrites the snapshots; review the diff.
- **Agent**: reconcile against a temp directory with init scripts that log their calls: first apply then no changes, dry runs writing nothing, adopting, drift, restoring, mode-only changes, removals within a scope, missing and corrupt blobs, the lock.
- **End to end**: `internal/deploy` drives a real agent, built into a temp directory, over a local transport, with a fake 1Password and a local download server: plan, apply, plan again, a second apply sending no blobs, the agent installed once, a firmware wipe restored, diffs redacting sensitive files.
- **DevID**: against go-tpm-tools' TPM simulator (cgo): the certificate is signed by the TPM key, the key carries its attributes, and the blobs load under a storage root key recreated from the template, as SPIRE's agent loads them.

`testdata/lab/` is a made-up homelab: a JetKVM and two Pis whose services together use every module and service option. The examples replace it as they compile; labs 01 to 03 do. A module or option added to `hl` gets a use there, so its output has a golden snapshot.

What needs a real host: x/crypto/ssh against the JetKVM's dropbear, 1Password desktop auth, and a real TPM.

Also run:

```bash
go vet ./...
go run honnef.co/go/tools/cmd/staticcheck@latest ./...
go run golang.org/x/tools/go/analysis/passes/modernize/cmd/modernize@latest ./...
```

## Limits

- **References between instances are strings.** A file names the unit it restarts, and one instance points at another's path, by string: a typo surfaces at `hl check`, not when CUE evaluates. The `service` module keeps its own links in Go, so this only concerns links between instances.
- **Unit order follows instance names** within a host layer. Fine for init scripts that don't depend on each other; systemd units carry their own ordering.
- **`hl apply <svc>` doesn't require the host layer** to have been applied, though services depend on what it installs (the DHCP script, NAS mounts).
- **CUE is pinned** in `go.mod`, and hl's packages aren't published to a registry: only hl itself resolves them, so `cue export` and `cue vet` don't work on a spec outside this repository.
