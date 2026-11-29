# 02: HTTPS and backups

The Pi from [01](../01-one-service/), now running Vaultwarden behind HTTPS, both services backed up to a USB disk. Still no VLANs, no identity plane, no password manager account.

- **HTTPS**: a Caddy sidecar in Vaultwarden's pod terminates TLS for `vault.example.com`, its certificate from Let's Encrypt through a DNS-01 challenge, with a Cloudflare API token limited to the zone's DNS. The name resolves to the service's LAN address, so nothing is exposed to the internet: DNS-01 needs no inbound port.
- **Backups**: restic every 6 hours of each service's volumes and `~/.config`, into its own repository under `/srv/backups`, each with a password derived from the lab's.
- **Secrets**: the DNS token and the restic password come from the environment `hl` runs in, and are sent only to the host that needs them.

## Needs

- [01](../01-one-service/)'s Pi, with a disk mounted at `/srv/backups`.
- A domain on Cloudflare, an API token with `Zone:DNS:Edit` on it, and `vault.example.com` pointing at Vaultwarden's reserved address.

## Run

```bash
export LAB_CLOUDFLARE_DNS_TOKEN=... LAB_RESTIC_PASSWORD=...
hl plan
hl apply whoami vaultwarden
hl backup vaultwarden
```

## Gaps

- **02.1, secrets without an account.** `#Secret` is a 1Password reference alone. The lab reads the environment, `{env: "NAME"}`. Other candidates: a file outside the spec, `{file: "~/.config/hl/secrets/NAME"}`; or sops, an encrypted file in the repository, decrypted with age or a KMS key. Environment variables are the least code and the easiest to wire into a CI job; a file survives a new shell; sops keeps secrets next to the spec, versioned. Which one, or a provider interface with more than one?
- **02.2, ACME without cloudflare-sts.** `https` gets its certificates through cloudflare-sts today, as the service's SPIFFE ID, so HTTPS needs SPIRE. The lab asks for plain ACME with a DNS provider's token, which the Caddy sidecar's image needs a plugin for (`caddy-dns/cloudflare`); cloudflare-sts stays a choice of `acme.dns` for labs with an identity plane ([04](../04-identity/)). Which DNS providers, and is one image with several plugins acceptable?
- **02.3, defaults for every service.** A spec sets what every service shares with a pattern constraint over `services`, as here. hl could offer `hl.#Lab.defaults` instead, but the pattern is plain CUE and already works: keep it?
- **02.4, the restic password.** The repository's password today is the HMAC of the lab's password with the service's name, so one secret covers every service. Kept; noted because it's the only secret this lab needs per lab rather than per service.
- **02.5, the sidecar's image.** The Caddy sidecar is `ghcr.io/pdeslaur/caddy-sso` today, a constant. Every sidecar image becomes a default a lab may override, for a mirror or a fork.
