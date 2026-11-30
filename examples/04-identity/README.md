# 04: an identity plane

[03](../03-two-hosts-vlans/)'s lab, with every workload holding a SPIFFE identity. A third host runs the SPIRE server alone; each host's SPIRE agent attests to it; services prove who they are to each other and to the services they call, instead of sharing passwords.

- **SPIRE**: `identity` turns it on. `srv03`, on its own VLAN, runs the SPIRE server and the key broker, a service hl fills in. Each host whose services use an identity gets an agent: `srv02` and `srv03` attest with the DevID `hl host devid` made in their TPMs, `srv01`, which has none, with a key and certificate on disk. Each service using an identity gets `spiffe://lab.example.com/svc/<name>`.
- **mTLS between services**: Homepage shows Jellyfin's status through a ghostunnel client in Homepage's pod and a ghostunnel server in Jellyfin's, each checking the other's SPIFFE ID. Jellyfin admits a bodiless `GET` of two paths, nothing else. Homepage only names the call; hl works out the port, address and ID from Jellyfin's side.
- **Derived secrets**: Paperless's secret key and database password come from the key broker, derived from Paperless's SPIFFE ID. Nobody stores them; a restore on another host derives the same values.
- **SSO**: PocketID, on its own VLAN, signs users in with passkeys. Homepage and Paperless are behind it, each OIDC client authenticated with the service's JWT-SVID instead of a client secret.

## Needs

- [03](../03-two-hosts-vlans/)'s lab, and a third host, `srv03`, an amd64 machine running MicroOS with a TPM 2.0. `srv02` needs a TPM too; `srv01` doesn't. The CA of their TPMs' endorsement key certificates in `spire/ek.pem`, from the TPM's maker.
- VLANs 30 (`identity`) and 40 (`infra`) on the switch; the firewall letting every VLAN reach `spire-server` on 8081 and 8443, and `pocketid` on 443.
- An S3 bucket for the server's bundle, publicly readable, and a key writing to it in 1Password.

## Run

```bash
hl host devid srv02 && hl host devid srv03
hl host devid srv01         # x509pop: a key and certificate on disk
hl host apply srv01 srv02 srv03
hl apply spire-server
hl apply pocketid homepage jellyfin paperless
```

## What it shows

- **`identity`**: without it, `workloadidentity`, `derive`, `mtls` and SPIFFE client assertions fail `hl check`.
- **The SPIRE server filled in**: its service entry only places it; hl adds the server and its config, the reconciler applying the registration entries, and the key broker, and publishes the bundle agents bootstrap from with `bundlePublisher`.
- **DevIDs by convention** in `spire/devid/`, overridable per host with `hosts.<host>.identity.devid` and as a directory with `identity.devidDir`.
- **`sso`**: a generic OIDC issuer; `kind` enables what an issuer supports beyond OIDC, like PocketID's SPIFFE client assertions. The issuer is an ordinary service.

## Not built yet

- DevIDs read by convention, and `x509pop` (04.2). Where the x509pop CA's key lives is still to settle.
- `mtls.calls` derived from the callee (04.3).
- `sso`, and `https.auth` neutral across proxies (04.4).
- `keybroker` and `spire-entries` built in this repository (04.5).
