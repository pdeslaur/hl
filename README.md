<p align="center">
  <img src="docs/icon.png" width="128" height="128" alt="hl icon">
</p>

<h1 align="center">hl</h1>

<p align="center">
  <strong>Declarative homelab deployment in CUE and Go.</strong><br>
  Compile a CUE spec locally into scoped bundles and reconcile every host over a single SSH connection.
</p>

<p align="center">
  <a href="https://pdeslaur.github.io/hl/">Docs</a> &middot;
  <a href="#quick-start">Quick Start</a> &middot;
  <a href="examples/">Examples</a> &middot;
  <a href="docs/architecture.md">Architecture</a> &middot;
  <a href="docs/operations.md">Operations &amp; CLI</a> &middot;
  <a href="modules/README.md">Writing Modules</a>
</p>

---

`hl` (short for *homelab*) replaces slow, host-by-host SSH loops with a local compiler and a tiny on-host agent (`hl-agent`). You describe your fleet in CUE—hosts, networks, and rootless Podman services—and `hl` validates everything locally, diffs against each host's manifest, streams only changed blobs, and converges hosts concurrently.

```
 laptop                                          host (as root)
┌────────────────────────────────┐             ┌──────────────────────────────┐
│ CUE spec ──validate──▶ options │   one SSH   │ hl-agent apply               │
│ Go modules render (pure)       │ connection  │  diff against manifest       │
│ Bundle + secret/artifact refs  │  per host   │  stream blobs & atomic write │
│ 1Password / env / downloads ───│ ──────────▶ │  reload & start/restart      │
└────────────────────────────────┘ tar + JSON  └──────────────────────────────┘
```

## Highlights

- **Rootless Podman service model** — Every service runs as its own Linux user with lingering, Podman Quadlets, a dedicated macvlan network (MAC derived from UID), and user-scoped secrets.
- **One SSH connection per host** — Compiles locally and reconciles in three exchanges regardless of how many services a host runs; hosts plan and apply concurrently.
- **Batteries-included service facets** — Compose HTTPS & OIDC SSO (`caddy`), automated local & offsite backups (`restic`), workload identity & mTLS (`spire` + `ghostunnel`), mesh (`tailscale`), and internet ingress (`cloudflared`, WireGuard forwarders).
- **No secrets in the spec** — Secret references resolve at apply time from 1Password or environment variables, or are derived from SPIFFE IDs by a TPM-backed key broker.
- **Beyond Linux servers** — Pluggable platform definitions support Debian, Ubuntu, transactional openSUSE MicroOS (with guided reboots), and BusyBox appliances like JetKVM.
- **Safe service moves & restores** — `hl move <svc>` stops, backs up, removes from the old host, and restores on the new host while keeping its MAC, IP, and TLS certificates.
- **Pluggable Go + CUE architecture** — CUE composes and validates fleet invariants (unique UIDs, port conflicts, mTLS edges); pure Go modules render files and units with golden tests.

## Quick Start

### Install

With [Homebrew](https://brew.sh), on macOS or Linux:

```bash
brew install pdeslaur/tap/hl
```

On Windows, download `hl_<version>_windows_amd64.zip` (or `_arm64`) from the [latest release](https://github.com/pdeslaur/hl/releases/latest), extract `hl.exe`, and put it on your `PATH`. Each release also has `.tar.gz` archives for macOS and Linux, and a `checksums.txt` signed with [cosign](docs/operations.md#verifying-a-release).

To build from source instead, see [Building & installing](docs/operations.md#building--installing).

### Write a spec

Create a `lab.cue` in an empty directory (no `cue.mod` required—`hl` serves its embedded CUE module automatically):

```cue
package lab

import (
	"github.com/pdeslaur/hl"
	"github.com/pdeslaur/hl/schema"
)

hl.#Lab

hosts: pi: {
	platform: schema.#Ubuntu & {arch: "arm64"}
	ssh: host: "pi.example.com"
}

services: whoami: {
	host: "pi"
	uid:  2001
	ports: [8080]
	containers: app: {
		image: "docker.io/traefik/whoami:v1"
		exec:  "--port 8080"
	}
}
```

### Plan and apply

Host layers (OS packages, VLANs, NFS mounts, SPIRE agent) and services are applied separately so a service deploy never triggers host-level changes:

```bash
hl check                 # validate the CUE spec and compile every bundle (offline)
hl host apply pi         # apply the host's own layer
hl plan                  # dry-run diff for all services
hl apply whoami          # show the plan, confirm, deploy the service
hl logs whoami -f        # follow its systemd & container logs
```

## CLI at a Glance

| Command | Description |
|---------|-------------|
| `hl check` | Validate the spec and compile every host/service offline |
| `hl plan [svc...]` | Show what applying services would change |
| `hl apply <svc...>` | Plan, confirm and reconcile services (`-y` skips confirming; never touches the host layer) |
| `hl status [svc...]` | Show inactive service units (`-a` for all) |
| `hl logs <svc>` | Stream a service's journal (`-f`, `-c`, `--since`) |
| `hl exec <svc> -- <cmd>` | Run a command inside a service's container |
| `hl restart` / `stop <svc...>` | Restart or stop service pods |
| `hl backup` / `restore <svc>` | Take a stopped backup or restore volumes from a snapshot |
| `hl move <svc>` | Migrate a service and its data to its new host in the spec |
| `hl remove <svc>` | Clean up a service from hosts where it is no longer placed |
| `hl host plan` / `apply` / `status` | Manage hosts' own OS layers |
| `hl host devid <host>` | Provision a TPM or x509pop identity for a host's SPIRE agent |
| `hl host ssh-proxy <host>` | SSH `ProxyCommand` through configured bastions (e.g. OCI) |

See [docs/operations.md](docs/operations.md) for environment variables (`HL_SPEC`, `OP_ACCOUNT`, `HL_CACHE`), SSH/security-key behavior, bastions, and restore/move runbooks.

## Examples

[`examples/`](examples/) walks a single homelab from one container on a Raspberry Pi to a multi-host setup with SPIFFE identities, mTLS, and internet ingress:

| Lab | Hosts | Concepts introduced |
|-----|-------|---------------------|
| [01-one-service](examples/01-one-service/) | `pi` (Raspberry Pi OS) | One host, one service |
| [02-https-and-backups](examples/02-https-and-backups/) | `pi` | Shared CUE defaults, macvlan IPs, HTTPS, Tailscale, restic backups, secrets |
| [03-two-hosts-vlans](examples/03-two-hosts-vlans/) | + `srv01` (Ubuntu) | Moving services, VLANs, NFS mounts, host modules, 1Password |
| [04-identity](examples/04-identity/) | + `srv02` (MicroOS) | SPIRE identities, mTLS, derived secrets, OIDC SSO |
| [05-edge](examples/05-edge/) | + cloud forwarder | Cloudflare tunnels, WireGuard port forwarding, offsite backups |
| [06-operations](examples/06-operations/) | + JetKVM *(design preview)* | Appliances, centralized logs, image approval, dashboards |

## Documentation

- [**Docs site**](https://pdeslaur.github.io/hl/) — Quick start, why hl, and links to the documents below.
- [**Architecture & Reference**](docs/architecture.md) — CUE/Go split, schema, module catalog, service facets, platforms, bundle format, `hl-agent` reconciliation, code layout, and limits.
- [**Operations & CLI**](docs/operations.md) — Environment variables, full CLI flags, SSH & OCI Bastions, restore/move procedures, and testing.
- [**Writing a Module**](modules/README.md) — Authoring host modules, service facets, extensions, capabilities, and CUE exports.
- [**Working on hl**](AGENTS.md) — Building hl, the checks CI runs, and the repository's conventions.
- [**hl-sample-module**](https://github.com/pdeslaur/hl-sample-module) — A template for modules in a Go module of your own, with a custom `hl` binary.
- [**Example Design Decisions**](examples/DECISIONS.md) — Rationale behind the progressive example labs.

## License

Licensed under the [Apache License 2.0](LICENSE).
