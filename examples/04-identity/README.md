# 04: an identity plane

[03](../03-two-hosts-vlans/)'s lab, with every workload holding a SPIFFE identity. A third Pi runs the SPIRE server alone; each host's SPIRE agent attests with a DevID key in its TPM; services prove who they are to each other and to the services they call, instead of sharing passwords.

- **SPIRE**: `pi03`, on its own VLAN, runs the SPIRE server and the key broker. Each host runs an agent, attested with the DevID `hl host devid` made in its TPM. Each service setting `spiffe`, or using anything that needs it, gets an entry, `spiffe://lab.example.com/svc/<name>`, selecting its user's systemd manager.
- **mTLS between services**: Homepage shows Jellyfin's status, calling its API through a ghostunnel client in Homepage's pod and a ghostunnel server in Jellyfin's, each checking the other's SPIFFE ID. Jellyfin admits a bodiless `GET` of two paths, nothing else.
- **Derived secrets**: Paperless's secret key and database password are derived by the key broker from Paperless's SPIFFE ID. Nobody stores them; a restore on another host derives the same values.
- **SSO**: PocketID, on its own VLAN, signs users in with passkeys. Homepage and Paperless are behind it, through the Caddy sidecar, each OIDC client authenticated with the service's JWT-SVID instead of a client secret.

## Needs

- [03](../03-two-hosts-vlans/)'s lab, and a third Pi with a TPM (a Pi 5 with a TPM HAT), `pi03`.
- VLANs 30 (`identity`) and 40 (`infra`) on the switch; the firewall letting every VLAN reach `spire-server` on 8081 and 8443, and `pocketid` on 443.

## Run

```bash
hl host devid pi01 && hl host devid pi02 && hl host devid pi03
hl host apply pi01 pi02 pi03
hl apply spire-server
hl apply pocketid homepage jellyfin paperless
```

## Gaps

- **04.1, the identity plane as one block.** SPIRE takes about 200 lines of a spec today: the server as a service, its entries reconciler, the key broker beside it, an agent instance on each host with its release, trust bundle and DevID blobs, `spire.#Entries` computed from `hosts` and `services`, and each service's `keybroker` and `cloudflareSTS` blocks. `identity: hl.#SPIRE` would hold the trust domain, the server's host and release, and render all of it. A lab without `identity` gets no SPIRE, and `hl check` refuses options that need it.
- **04.2, DevIDs from `hl host devid`.** The agent's DevID certificate and blobs are in the spec today as literals. `hl host devid` writes them to `spire/devid/<host>.*` under the spec; `identity` would read them from there, by host name. A rotated DevID needs the old and new IDs during the change, as `agents` lists today: kept as `identity.agents.<host>.next`.
- **04.3, mTLS wiring.** The caller's `calls` needs a local port, the callee's address and SPIFFE ID, which every spec computes from the callee's `mtls` with the same 30 lines today. hl derives them: a call names the callee, and its address is the callee's DNS name, `<name>.<identity.domain>` by default.
- **04.4, SSO as one block.** Each service's `https.auth.issuer` is the spec's own constant today. `sso: hl.#PocketID` names the service running it and its issuer, and `https.auth` needs only the client's ID. Is PocketID the only provider worth naming, or is the block a generic OIDC issuer with PocketID as one kind?
- **04.5, the SPIRE server's own service.** The server, its entries reconciler and the key broker are containers of one service today, written in the spec. Under 04.1 they're rendered by hl, and the lab only places the service. Its images, `spire-entries` and `keybroker`, are ours; are they hl's to ship, or the identity plane's to name?
