# 03: two hosts and VLANs

Two servers, `srv01` (Ubuntu, amd64) and `srv02` (openSUSE MicroOS, arm64), with services split across VLANs, media and backups on a NAS, and secrets in 1Password. With two hosts, each service now names its `host`.

## Concepts

### VLANs

A macvlan network on a tagged VLAN. `dmz` holds what users reach, `apps` the rest, and your router firewalls between them. A host gets a VLAN's interface only if it runs a service on that VLAN; hl adds it with netplan on Ubuntu and NetworkManager on MicroOS.

```cue
networks: {
	dmz: macvlan: vlan:  10
	apps: macvlan: vlan: 60
}
services: jellyfin: network: "dmz"
```

### A NAS

An NFS server and its shares. A volume or backup repository naming a share gets it mounted at `/mnt/nas/<share>` on whichever host runs the service, so Jellyfin's media follows Jellyfin. MicroOS's `/mnt` is read-only, so `srv02` sets how it mounts its shares: under a tmpfs.

```cue
nas: {
	server: "nas.example.com"
	shares: {
		backups: export: "/export/backups"
		media: export:   "/export/media"
	}
}
services: [string]: backup: restic: repository: nfs: share: "backups"
services: jellyfin: containers: app: volumes: "/media": nfs: {share: "media", ro: true}
hosts: srv02: nas: tmpfs: "/mnt"
```

### Host modules

Configuration of the host itself rather than of a service. A module is a schema from one of hl's packages, merged with its options: every host gets chrony for time, and sshd refusing passwords and root logins.

```cue
import (
	"github.com/pdeslaur/hl/modules/time/chrony"
	"github.com/pdeslaur/hl/modules/ssh/sshd"
)

hosts: [string]: modules: {
	time: chrony.#Chrony & {servers: ["time.cloudflare.com", "nts.netnod.se"]}
	ssh: sshd.#SSHD
}
```

### Secrets in 1Password

`op: "op://..."` reads a secret from 1Password instead of the environment. The service declares its secrets; a container lists the ones it gets, by name, in podman's syntax: `type=env` makes it an environment variable.

```cue
services: vaultwarden: {
	secrets: ADMIN_TOKEN: op: "op://Lab/Vaultwarden/admin-token"
	containers: app: secrets: ["ADMIN_TOKEN,type=env"]
}
```

### Defaults for some services

A `?` after a key makes a default apply only to services that set that key themselves: every service with `https` gets this ACME account, and the others don't get `https` at all.

```cue
services: [string]: https?: caddy: acme: {
	email: "admin@example.com"
	dns: cloudflare: token: op: "op://Lab/Cloudflare/dns-token"
}
```

### Moving a service

Change Vaultwarden's `host` to `srv02` and run `hl move vaultwarden`. hl backs it up, removes it from `srv01` and restores it on `srv02`. Its MAC comes from its uid, so it keeps its IP address.

```cue
services: vaultwarden: host: "srv01" // → "srv02"
```

### Proxy and backup options

`https.timeouts.send` is how long the proxy waits for a client to accept data. Jellyfin's clients read ahead, then pause, so it's 5 minutes. `backup.exclude` leaves volumes out of backups, like Jellyfin's cache.

```cue
services: jellyfin: {
	https: timeouts: send: "5m"
	backup: exclude: ["cache"]
}
```

## You need

- [02](../02-https-and-backups/)'s `srv01`, and an arm64 machine running openSUSE MicroOS as `srv02`.
- A switch port to each host carrying VLANs 10 and 60 tagged, the LAN untagged.
- A NAS exporting `/export/backups` and `/export/media` over NFS to both hosts.
- A 1Password account, its desktop app signed in, and `OP_ACCOUNT` set.

## Run

```bash
hl host plan
hl host apply srv01 srv02
hl plan
hl apply whoami vaultwarden jellyfin
# Later, with vaultwarden's host changed to srv02: srv02 has no dmz VLAN
# interface yet, so apply its layer first, then move.
hl host apply srv02
hl move vaultwarden
```
