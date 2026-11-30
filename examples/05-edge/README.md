# 05: the edge, appliances and operations

[04](../04-identity/)'s lab, reached from the internet, with an appliance that isn't a Linux server, logs collected from every host, images installed only once approved, and a dashboard acting on services. The shape of a lab that has grown for a while.

- **A forwarder** (`edge.cue`): a cloud instance with no public SSH, reached through its provider's bastion, forwards Jellyfin's port 443 over WireGuard into Jellyfin's own namespace. Clients' addresses arrive unchanged, and only replies leave the tunnel. hl wires both ends from the forwarder's `ports`; each end's key is generated on its host and never leaves it, and hl writes the public half to `wireguard/<name>.pub`.
- **A Cloudflare tunnel** for Paperless, its credentials from cloudflare-sts as Paperless's SPIFFE ID; certificates come from cloudflare-sts too, so no host holds a Cloudflare token.
- **Offsite backups**: each repository copied daily to its folder of a Cloud Storage bucket, through workload identity federation.
- **A JetKVM** (`appliances.cue`): BusyBox init, no package manager, a root filesystem replaced by firmware updates, no SPIRE agent. Its certificate comes from lego, shipped in the bundle, through a DNS-01 proxy holding one account per host, built from the lab's lego instances.
- **Logs** (`operations.cue`): every server's journal goes to VictoriaLogs, each uploader holding an SVID of its own, limited to one path.
- **Image approval**: an approver mirrors and signs the newest version matching each image's tag, and hosts reject anything it didn't sign.
- **hlet**: a dashboard with a card per service, restarting or stopping the ones that allow it, through a narrow, unprivileged service on each host.

## Needs

- [04](../04-identity/)'s lab.
- An arm64 OCI instance running Ubuntu, and an OCI Bastion; a JetKVM in Developer Mode.
- cloudflare-sts deployed for the zone, with a profile per service.
- A Cloud Storage bucket and a workload identity pool trusting SPIRE's OIDC discovery.
- The approver, deployed with hl's OpenTofu module for GCP or AWS, and its public key as `approver.pub`.

## Run

```bash
hl apply jellyfin          # generates its WireGuard key: wireguard/jellyfin.pub
hl host add edge           # peers with it
hl host add kvm
hl host apply srv01 srv02 srv03
hl apply dns01proxy victorialogs dashboard paperless
```

## What it shows

- **Keys and IDs hl writes under the spec**, read back as defaults a spec may override: `wireguard/`, as `spire/devid/` in [04](../04-identity/).
- **cloudflare-sts per service**, set once through a pattern constraint: a lab without it never sees it.
- **lego shares `https.caddy`'s `acme.dns`**: `cloudflareSTS` for a host with an agent, `generic` for anything else, here lego's `httpreq` provider reaching the proxy. The proxy is the lab's own service; `hl.#LegoInstances` gives it the hosts and their domains.
- **A host's unit as an mTLS caller**, named by host and unit.

## Not built yet

- Forwarder wiring and WireGuard key files (`DECISIONS.md` 05.1).
- `lego`'s `acme.dns`, and `hl.#LegoInstances` (05.2).
- `cloudflareSTS` without its `spiffeID` (05.3).
- `images`, the approver, its OpenTofu modules (05.4). See `IMAGE-UPDATES.md` in home-infra.
- `hlet`, the dashboard and `hl-agent snapshot` (05.5). See `HLET.md` in home-infra.
- Callers named by host and unit (05.6).
- The platform's `lsm`, which journal's upload follows on MicroOS (01.6).
