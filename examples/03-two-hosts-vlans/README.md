# 03: two hosts and VLANs

[02](../02-https-and-backups/)'s lab and a second host, `srv01`, an Ubuntu server. Vaultwarden moves to it, and it runs Jellyfin on a VLAN of its own. Media and backups now come from a NAS, and secrets from 1Password.

## Concepts

### A second host

`srv01` uses another preset, `schema.#Ubuntu`, whose network is always managed by netplan, so it only sets `arch`. Services still run on the Pi unless they name `srv01`.

```cue
hosts: srv01: {
	platform: schema.#Ubuntu & {arch: "amd64"}
	link: "enp1s0"
	ssh: host: "srv01.example.com"
}
```

### Moving a service

Vaultwarden ran on the Pi in 02. Its `host` now names `srv01`, and `hl move vaultwarden` backs it up, removes it from the Pi and restores it on `srv01`. Its MAC comes from its uid and `lan` reaches both hosts, so it keeps its IP address.

```cue
services: vaultwarden: host: "srv01"
```

### VLANs

A macvlan network on a tagged VLAN: `dmz` (10) holds what users reach from outside the home, and your router firewalls it from the rest. A host gets a VLAN's interface only if it runs a service on that VLAN; hl adds it with what the platform's `netconfig` names: netplan on `srv01`.

```cue
networks: dmz: macvlan: vlan: 10
services: jellyfin: network: "dmz"
```

### A NAS

An NFS server and its shares. A volume or backup repository naming a share gets it mounted at `/mnt/nas/<share>` on whichever host runs the service, so Jellyfin's media follows Jellyfin; `ro: true` mounts it read-only. Backups move from the Pi's USB disk to the NAS.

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
```

### Host modules

Configuration of the host itself rather than of a service. A module is a schema from one of hl's packages, merged with its options: every host gets chrony for time, and sshd refusing passwords and root logins. `import ( ... )` imports several packages at once.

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

`op: "op://..."` reads a secret from 1Password; every `env` secret from 02 moves there. A service declares its own secrets, and a container lists the ones it gets, by name, in podman's syntax: `type=env` makes it an environment variable.

```cue
services: vaultwarden: {
	secrets: ADMIN_TOKEN: op: "op://Lab/Vaultwarden/admin-token"
	containers: app: secrets: ["ADMIN_TOKEN,type=env"]
}
```

### Defaults for some services

A `?` after a key makes a default apply only to services that have that key. Vaultwarden and Jellyfin have `https`, so both get this ACME account; `whoami` has none, and the default doesn't give it one.

```cue
services: [string]: https?: caddy: acme: {
	email: "admin@example.com"
	dns: cloudflare: token: op: "op://Lab/Cloudflare/dns-token"
}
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

- 02's Pi, and an amd64 machine running Ubuntu Server as `srv01`, its Ethernet `enp1s0`.
- A switch port to `srv01` carrying VLAN 10 tagged, the LAN untagged.
- A NAS exporting `/export/backups` and `/export/media` over NFS to both hosts.
- A 1Password account, its desktop app signed in, and `OP_ACCOUNT` set.

## Run

```bash
hl host apply srv01
hl host apply pi           # chrony, sshd and the NAS mount
hl move vaultwarden        # from the Pi to srv01, with its data
hl apply whoami jellyfin
```
