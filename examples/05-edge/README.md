# 05: the edge, appliances and operations

[04](../04-identity/)'s lab, reached from the internet, with an appliance that isn't a Linux server, logs collected from every host, images installed only once approved, and a dashboard acting on services. The shape of a lab that has grown for a while.

- **A forwarder** (`edge.cue`): a cloud instance with no public SSH, reached through its provider's bastion, forwards Jellyfin's port 443 over WireGuard to Jellyfin's own namespace. Clients' addresses arrive unchanged, and only replies leave the tunnel. Video can't go through Cloudflare, so this is how Jellyfin is public.
- **A Cloudflare tunnel** for Paperless, its credentials from cloudflare-sts as Paperless's SPIFFE ID; certificates come from cloudflare-sts too, rather than a DNS token on every host.
- **Offsite backups**: each repository copied daily to its folder of a Cloud Storage bucket, through workload identity federation.
- **A JetKVM** (`appliances.cue`): BusyBox init, no package manager, a root filesystem replaced by firmware updates. Its certificate comes from lego, shipped in the bundle, through a DNS-01 proxy holding one account per host.
- **Logs** (`operations.cue`): every Pi's journal goes to VictoriaLogs, each uploader holding an SVID of its own, limited to one path.
- **Image approval**: an approver mirrors and signs the newest version matching each image's tag, and hosts reject anything it didn't sign.
- **hlet**: a dashboard with a card per service, restarting or stopping the ones that allow it, through a narrow, unprivileged service on each host.

## Needs

- [04](../04-identity/)'s lab.
- An OCI Ampere instance and an OCI Bastion; a JetKVM in Developer Mode.
- cloudflare-sts deployed for the zone, with a profile per service.
- A Cloud Storage bucket and a workload identity pool trusting SPIRE's OIDC discovery.
- The approver deployed (hl's OpenTofu module), and its public key as `approver.pub`.

## Gaps

- **05.1, forwarder wiring.** Today the spec assigns each forwarded service its tunnel addresses from its uid, gives the forwarder its peers and each service its peer, endpoint and ports: about 50 lines. hl derives both ends from the forwarder's `ports`; the service sets only its public key, once its host made it.
- **05.2, the DNS-01 proxy's accounts.** dns01proxy's config needs an account per host running lego, with the bcrypt hash of a password derived from that host's name, and each lego instance needs the proxy's URL and its account. Is dns01proxy hl's to know, as a lab-level block like `identity`, or the lab's own service, with hl giving it only the list of lego instances and their domains?
- **05.3, cloudflare-sts as one block.** Each service names the broker's URL and its SPIFFE ID today. `cloudflareSTS: url` at the lab's level, and `acme.dns: cloudflareSTS: {}`, `tunnel.id` and `smtp` use it.
- **05.4, image approval.** Not built (see `IMAGE-UPDATES.md` in home-infra). `images` names the mirror and the approver's key; hl renders each host's `policy.json` and `registries.d`, and each quadlet's image as the mirror's. Tags become version constraints, `:10` meaning the newest 10.x.x, which `hl check` validates. `unsigned` is the escape hatch.
- **05.5, hlet.** Not built (see `HLET.md` in home-infra). `hlet` names the dashboard's service and the read-only hosts; each service's `hlet.actions` decides its buttons, `["restart"]` by default. The dashboard's image is hl's, and it compiles the spec into its bundle, which needs hl's compiled view of services as a public package.
- **05.6, a host's unit as an mTLS caller.** A caller that isn't a service spells out its SPIFFE ID today, `spiffe://<trust domain>/host/<host>/<unit>`. `host: {name, unit}` names it, and the entry the identity plane renders for it follows.
