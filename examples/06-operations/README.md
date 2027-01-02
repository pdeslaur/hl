# 06: appliances and operations

[05](../05-edge/)'s lab, with a device that isn't a Linux server, logs from every server, approved images only, and a dashboard. The appliance has a file of its own, `appliances.cue`, and the rest is in `operations.cue`.

## Concepts

### An appliance

In `appliances.cue`. A JetKVM, with no systemd, package manager or SPIRE agent. hl downloads lego's `release` and ships it in the JetKVM's bundle; lego gets the certificate for its web UI. The host modules every other host gets skip it: `[!="kvm"]` matches every key but `kvm`. Without an identity it can't use cloudflare-sts, so it calls `dns01proxy`, on `infra`, the one service holding a Cloudflare token again, with a password allowing its own domains only.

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

In `operations.cue`. The Pi, `srv01` and `srv02` send their journal to VictoriaLogs. Each host's `journal-upload` authenticates with an identity of its own and may only post to one path. VictoriaLogs is a service on `srv01`; its `mtls.callers` are those units. They're allowed the same request, so they share one listener, on port 9443, and every host uploads to the same URL. Its `https` proxy is what limits them to that request.

```cue
hosts: pi: modules: "journal": journal.#Upload & {
	url: "https://victorialogs.example.com:9443/insert/journald"
}
```

### Configuration built from the spec

CUE can compute part of the spec from the rest. `for` repeats a block for each item of a list; a key in parentheses, `(name)`, is computed; `"\(x)"` puts a value in a string. `operations.cue` gives each server the journal module this way:

```cue
for name in ["pi", "srv01", "srv02"] {
	hosts: (name): modules: "journal": journal.#Upload & {
		url: "https://victorialogs.example.com:9443/insert/journald"
	}
}
```

`appliances.cue` goes further: it builds the DNS-01 proxy's `config.toml` with an account for each host whose lego uses the proxy. A file's `parts` join text and secrets, and a secret part can be turned into an HMAC (each host's password) or a bcrypt hash (what the proxy stores).

### Image approval

In `operations.cue`. An approver copies the newest version matching each image's tag to a mirror (`:10` is the newest 10.x.x) and signs it. Containers pull from the mirror, and hosts refuse any image the approver didn't sign, except those listed in `unsigned` for a while, so a broken approver can't block an urgent change.

```cue
images: {
	mirror:    "us-docker.pkg.dev/lab-images/approved"
	publicKey: _ @embed(file=approver.pub, type=text)
}
```

### hlet

In `operations.cue`. A dashboard with a card per service, through a small unprivileged agent on each host. Members of PocketID's `admins` group, which `adminClaims` names, can restart any service from it, or a single container from the service's page, and anyone else who signs in only views; a service's `hlet.actions` changes that, and hosts in `readOnly` show their services without acting on them. The dashboard is a service hl fills in, like the SPIRE server. Its `https.auth` signs users in through Caddy, which passes it the user's name to show and their ID token, which the agent checks before acting. After you add `adminClaims`, or someone to the group, they have to sign out and in again. Its **Sign out** button uses `/logout`: add `https://dash.example.com/` to the logout callback URLs of its client in PocketID, or PocketID asks the user instead of returning them.

```cue
hlet: {
	dashboard: "dashboard"
	adminClaims: groups: "admins"
	readOnly: ["srv02"]
}
services: pocketid: hlet: actions: ["restart"]
services: jellyfin: hlet: actions: ["restart", "stop"]
services: "spire-server": hlet: actions: []
```

## You need

- [05](../05-edge/)'s lab, and a JetKVM in Developer Mode.
- The approver, deployed with hl's OpenTofu module for GCP or AWS, and its public key as `approver.pub`.

## Run

```bash
hl apply dns01proxy               # before the JetKVM's lego needs it
hl host apply kvm
hl host apply pi srv01 srv02    # journal upload, the image policy, hlet
hl apply victorialogs dashboard
```

## Not built yet

The labs record their design choices in [DECISIONS.md](../DECISIONS.md).

- `images`, the approver, its OpenTofu modules (decision 06.2).
- Limited mTLS callers sharing a listener (decision 06.4).
- The platform's `lsm`, which journal's upload follows on MicroOS (decision 01.6).
