# 05: the edge, appliances and operations

[04](../04-identity/)'s lab, reachable from the internet, with a device that isn't a Linux server, logs from every server, approved images only, and a dashboard. The edge, the appliance and the operations features each have a file: `edge.cue`, `appliances.cue`, `operations.cue`.

## Concepts

### A forwarder

In `edge.cue`. A cloud instance forwards port 443 from the internet to Jellyfin over WireGuard, straight into Jellyfin's pod, so clients' addresses arrive unchanged. Video can't go through a Cloudflare tunnel, hence WireGuard. The instance has no public SSH; hl reaches it through the cloud provider's bastion. Each end creates its WireGuard key on its own host, and hl writes the public half to `wireguard/<name>.pub`.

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
services: paperless: edge: cloudflared: id: "00000000-0000-4000-8000-000000000005"
```

### cloudflare-sts

A broker that gives a service a short-lived Cloudflare token in exchange for its identity. Paperless's tunnel and every service's certificates use it, so services hold no Cloudflare token: only the DNS-01 proxy below does.

```cue
services: [string]: {
	cloudflareSTS: url: "https://sts.example.com"
	https?: caddy: acme: dns: cloudflareSTS: {}
}
```

### Offsite backups

Each repository is copied daily to a Cloud Storage bucket, which the service reaches with its identity, through workload identity federation.

```cue
backup: restic: offsite: {
	bucket:   "lab-backups"
	audience: "//iam.googleapis.com/projects/.../providers/spire"
}
```

### An appliance

In `appliances.cue`. A JetKVM, with no systemd, package manager or SPIRE agent. hl ships it lego, which gets the certificate for its web UI. Without an identity it can't use cloudflare-sts, so it calls `dns01proxy`, a service in the lab holding the Cloudflare token, with a password allowing its own domains only.

```cue
hosts: kvm: {
	platform: schema.#JetKVM
	modules: "lego": lego.#Lego & {
		domains: ["kvm.example.com"]
		dns: generic: {
			provider: "httpreq"
			env: HTTPREQ_ENDPOINT: text: "https://dns01.example.com"
		}
	}
}
```

### Logs

In `operations.cue`. `srv01` to `srv03` send their journal to VictoriaLogs. Each host's `journal-upload` authenticates with an identity of its own and may only post to one path.

```cue
hosts: srv01: modules: "journal": journal.#Upload & {
	url: "https://victorialogs.example.com:9443/insert/journald"
}
```

### Configuration built from the spec

CUE can compute part of the spec from the rest. `for` repeats a block for each item of a list; a key in parentheses, `(name)`, is computed; `"\(x)"` puts a value in a string. `operations.cue` gives each server the journal module this way:

```cue
for name in ["srv01", "srv02", "srv03"] {
	hosts: (name): modules: "journal": journal.#Upload & {
		url: "https://victorialogs.example.com:9443/insert/journald"
	}
}
```

`appliances.cue` goes further: it builds the DNS-01 proxy's `config.toml` with an account for each host whose lego uses the proxy. A file's `parts` join text and secrets, and a secret part can be turned into an HMAC (each host's password) or a bcrypt hash (what the proxy stores).

### Image approval

In `operations.cue`. An approver copies the newest version of each image to a mirror and signs it. Containers pull from the mirror, and hosts refuse any image the approver didn't sign, except those listed in `unsigned`.

```cue
images: {
	mirror:    "us-docker.pkg.dev/lab-images/approved"
	publicKey: _ @embed(file=approver.pub, type=text)
}
```

### hlet

In `operations.cue`. A dashboard with a card per service, through a small unprivileged agent on each host. Any service can be restarted from it; `hlet.actions` changes that per service.

```cue
hlet: dashboard: "dashboard"
services: jellyfin: hlet: actions: ["restart", "stop"]
services: "spire-server": hlet: actions: []
```

## You need

- [04](../04-identity/)'s lab.
- An arm64 OCI instance running Ubuntu, and an OCI Bastion; a JetKVM in Developer Mode.
- cloudflare-sts deployed for the zone, allowing each service the tokens it asks for.
- A Cloud Storage bucket and a workload identity pool trusting SPIRE's OIDC discovery.
- The approver, deployed with hl's OpenTofu module for GCP or AWS, and its public key as `approver.pub`.

## Run

```bash
hl apply jellyfin          # creates its WireGuard key: wireguard/jellyfin.pub
hl host add edge           # peers with it
hl host add kvm
hl host apply srv01 srv02 srv03
hl apply dns01proxy victorialogs dashboard paperless
```

## Not built yet

- `images`, the approver, its OpenTofu modules (05.4).
- `hlet`, the dashboard and `hl-agent snapshot` (05.5).
- The platform's `lsm`, which journal's upload follows on MicroOS (01.6).
