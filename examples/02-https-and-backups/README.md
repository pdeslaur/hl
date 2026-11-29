# 02: HTTPS and backups

One amd64 server running Ubuntu, `srv01`, with Vaultwarden behind HTTPS on an address of its own, `whoami` on a Tailscale network, and both backed up to a USB disk. Still no VLANs, no identity plane, no password manager.

- **A macvlan**: Vaultwarden gets its own MAC on the LAN, derived from its uid (2002 → `b2:3f:d8:00:20:02`), and its address from the router's DHCP. Reserve one for that MAC and point `vault.example.com` at it. hl adds `netns` to the host's layer for it.
- **HTTPS**: a Caddy sidecar in Vaultwarden's pod terminates TLS, its certificate from Let's Encrypt through a DNS-01 challenge with a Cloudflare token limited to the zone's DNS. DNS-01 needs no inbound port: nothing is exposed to the internet.
- **A tailnet**: `whoami` joins a Tailscale network as its own node, reached at `https://whoami.<tailnet>.ts.net` with a certificate from Tailscale.
- **Backups**: restic every 6 hours of each service's volumes and `~/.config`, into its own repository under `/srv/backups`, its password derived from the lab's and the service's name, so no service reads another's backups. hl adds `restic` to the host's layer.
- **Secrets from the environment** `hl` runs in, sent only to the host that needs them.

## Needs

- An amd64 machine running Ubuntu Server, reachable over SSH with a key as a user with passwordless sudo, its Ethernet `enp1s0`, a disk mounted at `/srv/backups`.
- A domain on Cloudflare and an API token with `Zone:DNS:Edit` on it.
- A Tailscale network and a reusable, tagged auth key.

## Run

```bash
export LAB_CLOUDFLARE_DNS_TOKEN=... LAB_RESTIC_PASSWORD=... LAB_TAILSCALE_AUTHKEY=...
hl host add srv01  # netns and restic, which the services now need
hl plan
hl apply whoami vaultwarden
hl backup vaultwarden
```

## What it shows

- **Network kinds**: `networks` declares the macvlan networks; a service naming none keeps podman's default.
- **Neutral `https`**: port, domains, ACME. Caddy renders it; `proxy` picks another renderer, lab-wide or per service.
- **Typed DNS providers**: `cloudflare`, `cloudflareSTS` ([05](../05-edge/)), or `generic: {provider, env}` for any other the sidecar's image has a plugin for. `acme: internal: {}` uses Caddy's own CA instead, with no DNS provider and a root to trust in each browser.
- **Secret providers**: `env` here, `op` (1Password) from [03](../03-two-hosts-vlans/).
- **Defaults** through a pattern constraint over `services`, plain CUE.
- **Sidecar images** are defaults: `sidecars: caddy: "<image>"` points every service at a fork or a mirror.

## Not built yet

- `schema.#Ubuntu` and amd64 hosts: the agent built for linux/amd64 (`DECISIONS.md` 02.6).
- Host modules from services' needs, `netns` and `restic` (01.3).
- Network kinds and `networks: <name>: macvlan` (01.5).
- Secret providers, `env` first (02.1).
- `acme.dns` providers without cloudflare-sts, and Caddy's internal CA (02.2); the sidecar image with `caddy-dns/cloudflare`.
- Neutral `https` and `proxy` (02.2b).
- The `tailnet` service module.
- `sidecars` (02.5).
