# 02: HTTPS and backups

[01](../01-one-service/)'s Pi, now also running Vaultwarden behind HTTPS on its own LAN address. `whoami` moves to a Tailscale network, and both are backed up to a USB disk on the Pi.

## Concepts

### CUE shorthand

From here on, the spec uses what CUE adds to JSON. A chain of keys opens one brace per key, so these two are the same:

```cue
ssh: host: "pi.example.com"
ssh: {host: "pi.example.com"}
```

A key may appear more than once, even across files: CUE merges every mention into one value. Two mentions setting the same field to different values, like `uid: 2001` and `uid: 2002`, are an error.

### Platform presets

`schema.#Debian` is a ready-made `platform` for Debian and Raspberry Pi OS: the fields [01](../01-one-service/) wrote by hand, except `arch` and `netconfig`, which differ from one Debian machine to the next. `&` merges the preset with the host's own fields. `schema.#Ubuntu` and `schema.#MicroOS` come in later labs.

```cue
import "github.com/pdeslaur/hl/schema"

hosts: pi: platform: schema.#Debian & {arch: "arm64", netconfig: "networkmanager"}
```

### Shared defaults

`[string]` is a pattern: it matches every key of `services`, so every service gets this time zone and backup without repeating them. In `*"pi" | string`, `|` means either value is allowed, and `*` marks the one used when the service sets none: Vaultwarden and `whoami` name no `host`, so both run on the Pi.

```cue
services: [string]: {
	host:     *"pi" | string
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
hosts: pi: link: "eth0"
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

`whoami` joins your Tailscale network as a device of its own, at `https://whoami.<tailnet>.ts.net`, with a certificate from Tailscale, forwarding to `mesh.port`. Its `ports` from 01 are gone: it publishes nothing on the Pi, so the tailnet is the only way to reach it.

```cue
services: whoami: mesh: {
	port: 8080
	tailscale: authKey: env: "LAB_TAILSCALE_AUTHKEY"
}
```

Tailscale serves HTTPS on 443, and forwards a connection to any other port to the same port on the pod's localhost. Tailscale's default policy lets every device of yours reach every port. `whoami` listens only on 8080, so this exposes little more than itself over plain HTTP. In other services, it lets peers bypass `https.auth`, `https.bearer` and `mtls`, and reach a database in another container. On a `host` network, it exposes the host's own localhost ports.

To close the other ports, limit the nodes to `tcp:443` in your tailnet policy. For nodes tagged `tag:hl`, whose auth keys carry that tag:

```json
{
  "tagOwners": {"tag:hl": ["autogroup:admin"]},
  "grants": [
    {"src": ["autogroup:member"], "dst": ["tag:hl"], "ip": ["tcp:443"]}
  ]
}
```

Grants add up, so also remove the default one that allows everything, and grant the access your other devices need.

`hl check`, `hl plan` and `hl apply` warn about a service that combines `mesh.tailscale` with `https.auth`, `https.bearer`, `mtls`, several app containers or a `host` network. hl can't see your policy, so the warning stays after you limit the node. It can't see which ports an app opens either, so it doesn't warn about a single container's other ports.

### Volumes

A named volume, `data`, mounted at `/data` in the container. It outlives the container. A key holding `/` is quoted, as in JSON.

```cue
services: vaultwarden: containers: app: volumes: "/data": "data"
```

### Backups

Every 6 hours, hl's default, restic backs up each service's volumes and its files in `~/.config` into a repository of its own under `/srv/backups`, a USB disk on the Pi. Each repository's password is an HMAC of `LAB_RESTIC_PASSWORD` and the service's name, so no service can read another's backups. `hl check` warns about a service with volumes and no backup. The repository is set in the shared defaults above.

### Secrets from the environment

`env: "NAME"` reads a secret from the environment `hl` runs in. hl sends the value only to the host that needs it.

## You need

- 01's Pi, its Ethernet `eth0`, and a USB disk mounted at `/srv/backups`.
- A domain on Cloudflare and an API token with `Zone:DNS:Edit` on it.
- A Tailscale network and a one-use auth key for `whoami`. Give each service a key of its own, so that a leaked key that was already used can't add devices to your tailnet. A node that has to log in again, for example after losing its volume, needs a new key.

## Run

```bash
export LAB_CLOUDFLARE_DNS_TOKEN=... LAB_RESTIC_PASSWORD=... LAB_TAILSCALE_AUTHKEY=...
hl host apply pi        # the macvlan and restic the Pi now needs
hl plan
hl apply whoami vaultwarden
hl backup vaultwarden   # back up now, with the pod stopped
```
