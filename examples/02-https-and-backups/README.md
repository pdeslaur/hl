# 02: HTTPS and backups

One Ubuntu server, `srv01`, running Vaultwarden behind HTTPS on its own LAN address, and `whoami` on a Tailscale network. Both are backed up to a local disk.

## Concepts

### CUE shorthand

From here on, the spec uses what CUE adds to JSON. A chain of keys opens one brace per key, so these two are the same:

```cue
ssh: host: "srv01.example.com"
ssh: {host: "srv01.example.com"}
```

A key may appear more than once, even across files: CUE merges every mention into one value. Two mentions setting the same field to different values, like `uid: 2001` and `uid: 2002`, are an error.

### Platform presets

`schema.#Ubuntu` is a ready-made `platform` for Ubuntu: the fields [01](../01-one-service/) wrote by hand, with netplan managing the network. It leaves `arch` to the host, and `&` merges the two.

```cue
import "github.com/pdeslaur/hl/schema"

hosts: srv01: platform: schema.#Ubuntu & {arch: "amd64"}
```

### Shared defaults

`[string]` is a pattern: it matches every key of `services`, so every service gets this time zone and backup without repeating them. In `*"srv01" | string`, `|` allows either value and `*` marks the one used when the service sets none: Vaultwarden and `whoami` name no `host`, so both run on `srv01`.

```cue
services: [string]: {
	host:     *"srv01" | string
	timeZone: "America/New_York"
	backup: restic: {
		repository: "/srv/backups"
		password: env: "LAB_RESTIC_PASSWORD"
	}
}
```

### A LAN address per service

A macvlan network gives each service on it its own MAC and IP address on the host's Ethernet (`link`), as if it were a machine of its own. `{}` means a macvlan with no options. A service joins it by naming it in `network`. Its MAC comes from its uid (2002 → `b2:3f:d8:00:20:02`), so it never changes, and your router can reserve an address for it: point `vault.example.com` at that address.

```cue
networks: lan: macvlan: {}
hosts: srv01: link: "enp1s0"
services: vaultwarden: network: "lan"
```

### HTTPS

hl adds a Caddy container to the service's pod. Caddy answers on port 443 of the service's address, terminates TLS and forwards to `https.port`, where the app listens. Containers in a pod share `127.0.0.1`, so Vaultwarden listens there (`env` sets a container's environment) and only Caddy reaches it.

Caddy gets a certificate from Let's Encrypt with a DNS challenge: it proves it owns the domain by writing a DNS record with a Cloudflare token. Let's Encrypt never connects to the host, so no port is opened to the internet.

```cue
services: vaultwarden: {
	https: {
		port: 8080
		domains: ["vault.example.com"]
		caddy: acme: {
			email: "admin@example.com"
			dns: cloudflare: token: env: "LAB_CLOUDFLARE_DNS_TOKEN"
		}
	}
	containers: app: env: {
		ROCKET_ADDRESS: "127.0.0.1"
		ROCKET_PORT:    "8080"
	}
}
```

`https` holds what any proxy needs; `caddy` holds what is Caddy's own. `acme.dns` also takes `generic` for any DNS provider Caddy has a plugin for, and `acme: internal: {}` uses Caddy's own certificate authority instead.

### Tailscale

`whoami` joins your Tailscale network as a device of its own, at `https://whoami.<tailnet>.ts.net`, with a certificate from Tailscale, forwarding to `mesh.port`. It publishes no port on the host, so the tailnet is the only way to reach it.

```cue
services: whoami: mesh: {
	port: 8080
	tailscale: authKey: env: "LAB_TAILSCALE_AUTHKEY"
}
```

### Volumes

A named volume, `data`, mounted at `/data` in the container. It outlives the container.

```cue
services: vaultwarden: containers: app: volumes: "/data": "data"
```

### Backups

Every 6 hours, restic backs up each service's volumes and its files in `~/.config` into a repository of its own under `/srv/backups`. Each repository's password is an HMAC of `LAB_RESTIC_PASSWORD` and the service's name, so no service can read another's backups. `hl check` warns about a service with volumes and no backup. The repository is set in the shared defaults above.

### Secrets from the environment

`env: "NAME"` reads a secret from the environment `hl` runs in. It's sent only to the host that needs it.

## You need

- An amd64 machine running Ubuntu Server, reachable over SSH with a key as a user with passwordless sudo, its Ethernet `enp1s0`, a disk mounted at `/srv/backups`.
- A domain on Cloudflare and an API token with `Zone:DNS:Edit` on it.
- A Tailscale network and a reusable auth key.

## Run

```bash
export LAB_CLOUDFLARE_DNS_TOKEN=... LAB_RESTIC_PASSWORD=... LAB_TAILSCALE_AUTHKEY=...
hl host add srv01
hl plan
hl apply whoami vaultwarden
hl backup vaultwarden   # back up now, with the pod stopped
```
