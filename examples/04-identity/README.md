# 04: an identity plane

[03](../03-two-hosts-vlans/)'s lab, with every workload holding a SPIFFE identity. A third Pi runs the SPIRE server alone; each host's SPIRE agent attests to it; services prove who they are to each other and to the services they call, instead of sharing passwords.

- **SPIRE**: `identity` turns it on. `pi03`, on its own VLAN, runs the SPIRE server and the key broker, a service hl fills in. Each host whose services use an identity gets an agent: `pi02` and `pi03` attest with the DevID `hl host devid` made in their TPMs, `pi01`, a Pi 4 without one, with a key and certificate on disk. Each service using an identity gets `spiffe://lab.example.com/svc/<name>`.
- **mTLS between services**: Homepage shows Jellyfin's status through a ghostunnel client in Homepage's pod and a ghostunnel server in Jellyfin's, each checking the other's SPIFFE ID. Jellyfin admits a bodiless `GET` of two paths, nothing else. Homepage only names the call; hl works out the port, address and ID from Jellyfin's side.
- **Derived secrets**: Paperless's secret key and database password come from the key broker, derived from Paperless's SPIFFE ID. Nobody stores them; a restore on another host derives the same values.
- **SSO**: PocketID, on its own VLAN, signs users in with passkeys. Homepage and Paperless are behind it, each OIDC client authenticated with the service's JWT-SVID instead of a client secret.

## Needs

- [03](../03-two-hosts-vlans/)'s lab, and a third Pi with a TPM (a Pi 5 with a TPM HAT), `pi03`. `pi02` gets a TPM too; `pi01` doesn't need one.
- VLANs 30 (`identity`) and 40 (`infra`) on the switch; the firewall letting every VLAN reach `spire-server` on 8081 and 8443, and `pocketid` on 443.

## Run

```bash
hl host devid pi02 && hl host devid pi03
hl host devid pi01         # x509pop: a key and certificate on disk
hl host apply pi01 pi02 pi03
hl apply spire-server
hl apply pocketid homepage jellyfin paperless
```

## What it shows

- **`identity`**: without it, `spiffe`, `derive`, `mtls`, `calls` and SPIFFE client assertions fail `hl check`.
- **DevIDs by convention** in `spire/devid/`, overridable per host with `hosts.<host>.identity.devid` and as a directory with `identity.devidDir`.
- **`sso`**: a generic OIDC issuer; `kind` enables what an issuer supports beyond OIDC, like PocketID's SPIFFE client assertions. The issuer is an ordinary service.

## Not built yet

- `identity`, the server's service filled in, agents as needs (`DECISIONS.md` 04.1, 04.5).
- DevIDs read by convention, and `x509pop` (04.2). Where the x509pop CA's key lives is still to settle.
- `calls` derived from the callee (04.3).
- `sso`, and `https.auth` neutral across proxies (04.4).
- `keybroker` and `spire-entries` built in this repository (04.5).
