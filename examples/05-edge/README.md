# 05: the edge

[04](../04-identity/)'s lab, reachable from the internet: Jellyfin through a cloud instance, Paperless through a Cloudflare tunnel. No service holds a Cloudflare token any more, and backups get an offsite copy. The edge has a file of its own, `edge.cue`.

## Concepts

### A forwarder

In `edge.cue`. A cloud instance forwards port 443 from the internet to Jellyfin over WireGuard, straight into Jellyfin's pod, so clients' addresses arrive unchanged. Video can't go through a Cloudflare tunnel, hence WireGuard. The instance has no public SSH; hl reaches it through the cloud provider's bastion. Each end creates its WireGuard key on its own host, and hl writes the public half to `wireguard/<name>.pub`. The forwarder takes SSH only from the bastion's subnet (`sshFrom`) and HTTPS only from some countries (`allowCountries`). It passes TCP alone, so Jellyfin turns off HTTP/3, which runs over UDP.

```cue
hosts: edge: {
	ssh: bastion: oci.#Bastion & {
		id:     "ocid1.bastion.oc1.iad.example"
		region: "us-ashburn-1"
	}
	modules: "forwarder": wireguard.#Forwarder & {
		endpoint: "203.0.113.10"
		ports: tcp: "443": "jellyfin"
	}
}
```

### A Cloudflare tunnel

In `edge.cue`. Paperless is reached from the internet through a Cloudflare tunnel.

```cue
services: paperless: edge: cloudflared: id: "11111111-1111-4111-8111-111111111111"
```

### cloudflare-sts

A broker that gives a service a short-lived Cloudflare token in exchange for its identity. Paperless's tunnel and every service's certificates use it, so no service holds a Cloudflare token: the defaults no longer name one.

```cue
services: [string]: {
	cloudflareSTS: url: "https://sts.example.com"
	https?: caddy: acme: dns: cloudflareSTS: {}
}
```

### Offsite backups

Each repository is copied daily to a Cloud Storage bucket, which the service reaches with its identity, through workload identity federation. The copy keeps every snapshot of the last year, even if a compromised service adds fake ones to its repository. Older ones are thinned out to monthly, then yearly.

```cue
services: [string]: backup: restic: offsite: {
	bucket:   "lab-backups"
	audience: "//iam.googleapis.com/projects/123456789012/locations/global/workloadIdentityPools/lab/providers/spire"
}
```

## You need

- [04](../04-identity/)'s lab.
- The lab ships stand-in public keys in `wireguard/`; hl replaces them with your hosts' own as they generate their keys.
- An arm64 OCI instance running Ubuntu, and an OCI Bastion.
- cloudflare-sts deployed for the zone, allowing each service the tokens it asks for.
- A Cloud Storage bucket and a workload identity pool trusting SPIRE's OIDC discovery.

## Run

```bash
hl apply jellyfin          # generates its WireGuard key; hl writes wireguard/jellyfin.pub
hl host apply edge         # peers with it
hl apply vaultwarden pocketid homepage paperless   # certificates through cloudflare-sts
```
