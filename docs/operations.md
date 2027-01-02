# Operations & CLI Reference

This document covers building `hl`, configuring its environment, day-to-day CLI commands, SSH bastions, restoring and moving services, and running the test suite.

## Building & installing

Releases ship `hl` built for macOS and Linux (`arm64`, `amd64`) and Windows (`amd64`, `arm64`): install it with `brew install pdeslaur/tap/hl`, or from the archives attached to each [release](https://github.com/pdeslaur/hl/releases). `hl --version` prints the version.

To build it yourself, generate the `hl-agent` builds it embeds, for `linux/arm64`, `linux/amd64`, and `linux/arm/v7`, first:

```bash
go generate ./internal/agentbin && go install ./cmd/hl
```

`hl` uses the 1Password Go SDK through the desktop app, which requires cgo on macOS and Linux: build it natively there rather than cross-compiling. On Windows the SDK needs no cgo, so `CGO_ENABLED=0 GOOS=windows go build ./cmd/hl` works from any platform.

### Verifying a release

Each release's `checksums.txt` lists the archives' SHA-256 sums and is signed keylessly by the Release workflow. With [cosign](https://docs.sigstore.dev/cosign/system_config/installation/):

```bash
cosign verify-blob checksums.txt \
    --bundle checksums.txt.sigstore.json \
    --certificate-identity-regexp '^https://github.com/pdeslaur/hl/\.github/workflows/release\.yaml@' \
    --certificate-oidc-issuer https://token.actions.githubusercontent.com
sha256sum --check --ignore-missing checksums.txt
```

## Environment variables

| Variable | Default | Purpose |
|----------|---------|---------|
| `HL_SPEC` | `.` | Path to the spec directory (relative to working directory or absolute). |
| `HL_CACHE` | User cache dir + `/hl` | Downloaded artifacts and extracted embedded CUE module packages. |
| `OP_ACCOUNT` | | 1Password account UUID (`account_uuid` in `op account list --format=json`) or sidebar name. |
| *any* | | Referenced by `{env: "NAME"}` secrets for labs exporting secrets from another manager. Must be set and not empty. |
| `SSH_AUTH_SOCK` | | SSH agent socket when `~/.ssh/config` sets no `IdentityAgent` (or sets `none`). On Windows, without either, `hl` uses the OpenSSH agent's named pipe, `\\.\pipe\openssh-ssh-agent`; either may name another pipe, such as Pageant's. |
| `NO_COLOR` | | Disables ANSI colors in plans, applies, and console logs when set. |

## CLI reference

```
hl check                     load and validate the spec, render every host, no network
hl plan    [service...]      render services, dry-run on their hosts, print the diff; all by default
hl apply   [service...]      plan, ask, then apply services; -y applies without asking; never touches the host layer
hl status  [service...]      units hl applied to services that aren't active; -a for all
hl logs    <svc>             its journal, units and containers; -f follows, -c one container, --since, -n
hl exec    <svc> -- <cmd>    run a command in its app container; -c picks another
hl restart <svc...>          restart the pod; -c restarts specific containers
hl stop    <svc...>          stop the pod until restart, an apply restarting it, or a reboot
hl backup  <svc...>          back up its volumes now, with the pod stopped
hl restore <svc> [snapshot]  apply it, then replace its volumes with a backup snapshot
hl move    <svc>             move it, with its data, to the host the spec now places it on
hl remove  <svc>             stop it and delete its files wherever the spec doesn't place it; --from names hosts

hl host plan   [host...]     same as plan, for hosts' own layers
hl host apply  [host...]     plan, ask, then apply hosts' layers concurrently (every host by default); -y skips asking
hl host status [host...]     a host's layer and every service on it; -a for all
hl host devid  <host>        make the key its SPIRE agent attests with (TPM or disk); writes cert under spec
hl host ssh-proxy <host>     connect stdin/stdout to the host's SSH port (for ssh ProxyCommand)
```

### Design notes

- **Services vs. hosts.** Top-level commands target services; host-layer operations live under `hl host`. Because host and service names are disjoint, passing a host name to a service command returns an error pointing to the `hl host` equivalent. Keeping host layers separate ensures `hl apply <svc>` can never trigger host-level changes like `netplan apply`.
- **One owner per file.** `hl check`, and every command that plans or applies a service, workload or host, refuses a host where two of its services or workloads, or one of them and the host's own layer, add the same file, such as the rules of one AppArmor profile. The error names the host, the file and both owners. The check compiles everything on the host, so a neighbor that doesn't compile stops the command too. After fixing a conflict with the host's layer that was already deployed, run `hl host apply <host>` before `hl apply <svc>`: applied first, the service would remove the file, or empty it if it holds AppArmor rules, until the host is applied.
- **Confirming applies.** `hl apply` and `hl host apply` plan first, print the plan and ask before applying, over the same SSH connections, so a security key asks one touch per host and 1Password one approval. When nothing would change, they say so and stop, so units a no-change apply would have started stay stopped (use `hl restart`). `--yes` (`-y`) applies straight away, as scripts must: without a terminal and without `--yes`, they refuse. The agent applies what it finds at apply time, so anything changed on a host since the plan is reconciled too.
- **Device identity (`hl host devid`).** Writes `<host>.pem`, `.pub`, and `.priv` under `identity.devidDir` (`spire/devid` by default, override with `--dir`), or `<host>.next.*` with `--next` for zero-downtime key rotation. Refuses to overwrite an existing key without `--replace`. On `x509pop` hosts (no TPM), generates an ECDSA P-256 key on disk at `/etc/spire-agent/x509pop/<fingerprint>.key` and writes `<host>.pem` locally. The SPIRE server trusts each host's certificate as a root, so `hl` refuses one that could sign others or that comes with extra data: `hl host devid` before it writes anything, and `hl check` and every command that compiles the SPIRE server's service for the certificates already saved, current or next. Rendering an `x509pop` host also refuses its current certificate if it is malformed or comes with extra data. `hl host devid` also refuses a certificate that names another host or doesn't match its TPM key. Replace a refused certificate with `hl host devid --replace <host>` (and `--next` for the next one), which changes the host's agent ID, then apply the host and the SPIRE server. These checks can't prove that a key really lives in the host's TPM.
- **Cleanup (`hl remove`).** Plans and applies an empty bundle on every host where the service is no longer placed (or those named with `--from`). Pass `--purge` to also delete the service's Linux user, home directory, and volumes; `--dry-run` previews without changing anything. The restic cache in `/var/cache/<service>-restic` stays: delete it by hand to free its space. Files of AppArmor rules in `/etc/apparmor.d/local/` stay, empty, because their profiles may need them to load.
- **Inspection & control.** `logs` runs `journalctl _UID=<uid>` over SSH. `exec` runs `podman exec` through `systemd-run --user -M <svc>@` (non-interactive commands, not TTY shells). `restart -c` restarts individual container units directly.

### SSH & logging

`hl` connects using `golang.org/x/crypto/ssh`, honoring `IdentityAgent` and `User` from `~/.ssh/config` (falling back to `SSH_AUTH_SOCK` and the local user) and verifying host keys against `~/.ssh/known_hosts`. Before a FIDO/security key (`sk-*`) signs, `hl` prompts you to touch the key for that host (with an inline status indicator on terminals).

Logs use `log/slog` via `clog` with aligned host columns and colorized levels (disabled when `NO_COLOR` is set or output is not a terminal).

## Bastions

Hosts without a public SSH endpoint set `ssh.bastion` to a registered provider in `bastions/<provider>/`, and `ssh.host` to the private address the bastion reaches. `transport.Dial` establishes SSH over the connection returned by:

```go
type Bastion interface {
	Dial(ctx context.Context, addr string, auth SSH) (net.Conn, error)
}
```

Both the bastion host key and the target host key are verified against `~/.ssh/known_hosts`.

### OCI Bastion (`oci`)

Configured with `oci.#Bastion & {id, region}` (and optional `profile`, defaulting to `DEFAULT` in `~/.oci/config`, using `oci session authenticate` session tokens—no API key required):

- Reuses an active port-forwarding session named `hl` to port 22 with at least 30 minutes remaining, or creates a new 3-hour session and waits for it to become active.
- Generates an ephemeral in-memory ed25519 key added to the SSH agent for the session's lifetime (since OCI Bastion does not accept FIDO security keys), while the target host still authenticates using your agent's keys.

Use `hl host ssh-proxy <host>` as an SSH `ProxyCommand` for interactive `ssh` sessions:

```sshconfig
Host 10.20.0.10
  ProxyCommand hl host ssh-proxy relay
```

If `~/.ssh/config` sets `IdentityAgent none`, pass `SSH_AUTH_SOCK` explicitly:

```sshconfig
ProxyCommand env SSH_AUTH_SOCK=$HOME/.ssh/agent.sock hl host ssh-proxy relay
```

## Restoring and moving services

### Restore

`hl restore <svc> [snapshot]` restores a service's backed-up volumes from `latest` (default) or a specific snapshot ID.

1. Applies the service bundle so its units and volume definitions match the spec.
2. Runs `hl-agent run-stopped` with `<svc>-restore@<snapshot>.service`, which creates missing podman volumes and restores each inside `podman unshare` with `--delete` (preserving subuid mapping and removing stale files like SQLite `-wal` files).
3. Restarts the pod on success; if restore fails, the pod remains stopped so half-restored state isn't booted.

Not restored: `backup.exclude` volumes, `~/.config` (rewritten by `hl apply`), secrets (resolved from 1Password / env / key broker), and shared NAS mounts.

### Move

To move a service from one host to another:

1. Update `host` for the service in your CUE spec.
2. If the destination host needs new host-layer prerequisites (such as a VLAN or NAS mount shown by `hl host plan`), run `hl host apply <new-host>`. Name the host: without arguments, `hl host apply` applies every host, and the old one may lose a VLAN the service still uses.
3. Run `hl move <svc>` (optionally `--from <old-host>` or `--dry-run`).
4. If `hl host plan <old-host>` shows changes, such as a VLAN no other service there needs, run `hl host apply <old-host>`.

`hl move` executes in three steps:

1. **Old host**: stops the pod and runs `<svc>-backup.service` (`KeepStopped`) so databases flush cleanly with no writes after the snapshot.
2. **Old host**: applies an empty bundle (like `hl remove`), deleting the macvlan before the same UID-derived MAC appears on the new host. The user and local volumes stay on disk until you run `hl remove --purge <svc>`.
3. **New host**: applies the service with `HoldMain`, runs `<svc>-restore@latest.service`, and starts the pod once restored.

Because MAC addresses derive from UID and Caddy's volume is restored, the service keeps its DHCP reservation, IP, DNS records, and TLS certificates. After moving, `hl move` reports any follow-up applies needed (such as re-applying `spire-server` to update SPIFFE parent entries, or re-applying a WireGuard forwarder if the new host generated a new key).

- **Disaster recovery (`--old-host-gone`)**: skips steps 1–2 when the old host is dead and restores the latest backup snapshot (at most ~6 hours old) onto the new host. Clean up the old host with `hl remove` if it returns.
- **Unbacked volumes (`--discard-data`)**: moving a service with named volumes and no backup is refused by default unless `--discard-data` is passed.
- **Safety guard**: `hl apply` and `hl restore` refuse to deploy a service onto a new host if it is still applied on another host, pointing you to `hl move`.

### Removing a VLAN from a host

A host has the VLANs its services in the spec are on, and those its `vlans` names. `hl host apply` deletes the interface of any other VLAN it had added, and `hl host plan` shows it as `ip link delete dev <link>.<vlan>`. A deployed service still on that VLAN then loses its network until it's applied or moved. `hl check` can't warn about it, as it sees only the spec. So apply the host last:

| Change in the spec | Order |
|---|---|
| A service leaves the VLAN for a network its host already has | `hl apply <svc>`, then `hl host apply <host>` |
| A service is removed | `hl remove <svc>`, then `hl host apply <host>` |
| A service moves to another host | the steps in [Move](#move), the old host last |
| A service changes to a VLAN its host doesn't have yet | see below |

In the last case the host has to go first, to add the new VLAN, and the same apply removes the old one: the service is offline until `hl apply <svc>`. To avoid that, keep the old VLAN until the service has left it:

1. Change the service's `network`, and add the old network to the host's `vlans`.
2. Run `hl host apply <host>`, then `hl apply <svc>`.
3. Take the old network out of `vlans`, and run `hl host apply <host>` again.

If deleting an interface fails, the apply reports an error naming it. The next apply doesn't retry, so run `ip link delete dev <link>.<vlan>` on the host as root. Do the same, or reboot, for interfaces left by versions of hl that didn't delete them.

## Testing

The entire test suite runs locally with no remote hosts or 1Password access. Install [what it needs](../AGENTS.md#build), then run:

```bash
go generate ./internal/agentbin
go test -race ./...
```

What it covers:

- **Spec (`internal/spec`)**: loads `testdata/lab/` and verifies negative fixtures in `internal/spec/testdata/` fail validation (services on initd hosts, duplicate UIDs, colliding host/service names, one-sided mTLS edges, host port conflicts, unknown fields).
- **Modules & Bastions (`modules/standard`, `bastions`)**: verifies 1:1 Go struct ↔ CUE schema parity in both directions, facet registration, SPIFFE export/needs consistency, service reference validation, and what the capability providers answer to hosts' requests.
- **Compiler (`internal/compile`)**: compares `testdata/lab/` against compact `.txtar` golden snapshots in `internal/compile/testdata/lab/` (one per host and service, with secrets as placeholders and verbatim static assets referenced by path) and compiles the example labs in `examples/`. Update snapshots with:
  ```bash
  go test ./internal/compile -update
  ```
- **Agent (`internal/agent`)**: tests reconciliation against temporary directories with mock init scripts (initial apply, idempotency, dry-run, adoption, drift/restore, scoped removals, corrupt blobs, locking).
- **End-to-end (`internal/deploy`)**: builds a real `hl-agent` into a temp directory and drives it over a local transport with a fake 1Password provider and local artifact server.
- **DevID (`internal/devid`)**: tests TPM DevID creation and certificate signing against `go-tpm-tools`'s TPM simulator (requires cgo), and that credentials `hl` didn't make are refused.

### Static analysis

CI also runs static analysis on every pull request. [Checks](../AGENTS.md#checks) lists every command, with the tool versions CI uses.
