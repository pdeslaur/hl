# 02: HTTPS and backups

One Ubuntu server, `srv01`, running Vaultwarden behind HTTPS on its own LAN address, and `whoami` on a Tailscale network. Both are backed up to a local disk.

## Concepts

### Shared defaults

A pattern every service matches. Every service gets this time zone and backup, and runs on `srv01` unless it says otherwise.

```cue
services: [string]: {
	host:     *"srv01" | string
	timeZone: "America/New_York"
	backup: restic: {...}
}
```

### A LAN address per service

A macvlan network gives each service on it its own MAC and IP address on the host's Ethernet (`link`), as if it were a machine of its own. The MAC comes from the uid (2002 → `b2:3f:d8:00:20:02`), so it never changes: reserve an address for it in your router's DHCP and point `vault.example.com` at that address.

```cue
networks: lan: macvlan: {}
hosts: srv01: link: "enp1s0"
services: vaultwarden: network: "lan"
```

### HTTPS

hl adds a Caddy container to the service's pod, which terminates TLS and forwards to `port`. Containers in a pod share `127.0.0.1`, so Vaultwarden listens there and only Caddy reaches it. Caddy gets a certificate from Let's Encrypt with a DNS challenge: it proves it owns the domain by writing a DNS record with a Cloudflare token, so nothing is exposed to the internet.

```cue
services: vaultwarden: https: {
	port: 8080
	domains: ["vault.example.com"]
	caddy: acme: {
		email: "admin@example.com"
		dns: cloudflare: token: env: "LAB_CLOUDFLARE_DNS_TOKEN"
	}
}
```

`https` holds what any proxy needs; `caddy` holds what is Caddy's own. `acme.dns` also takes `cloudflareSTS` (see [05](../05-edge/)), or `generic` for any DNS provider Caddy has a plugin for, and `acme: internal: {}` uses Caddy's own certificate authority instead.

### Tailscale

`whoami` joins your Tailscale network as a device of its own, at `https://whoami.<tailnet>.ts.net`, with a certificate from Tailscale. It publishes no port, so that's the only way to reach it.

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

Every 6 hours, restic backs up each service's volumes and configuration into a repository of its own under `/srv/backups`. Each repository's password is derived from the lab's password and the service's name, so no service can read another's backups. `hl check` warns about a service with volumes and no backup.

```cue
backup: restic: {
	repository: "/srv/backups"
	password: env: "LAB_RESTIC_PASSWORD"
}
```

### Secrets from the environment

`env: "NAME"` reads a secret from the environment `hl` runs in. It's sent only to the host that needs it.

## You need

- An amd64 machine running Ubuntu Server, reachable over SSH with a key as a user with passwordless sudo, its Ethernet `enp1s0`, a disk mounted at `/srv/backups`.
- A domain on Cloudflare and an API token with `Zone:DNS:Edit` on it.
- A Tailscale network and a reusable, tagged auth key.

## Run

```bash
export LAB_CLOUDFLARE_DNS_TOKEN=... LAB_RESTIC_PASSWORD=... LAB_TAILSCALE_AUTHKEY=...
hl host add srv01
hl plan
hl apply whoami vaultwarden
hl backup vaultwarden   # back up now, without waiting
```
