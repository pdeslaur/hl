# Examples

Five example labs. Each is a complete hl spec and adds a few ideas to the one before it, from one service on a Raspberry Pi to a fleet with identities, an internet edge and an appliance. Read them in order; copy any one to start your own.

| Lab | Hosts | New ideas |
|---|---|---|
| [01-one-service](01-one-service/) | one Pi | a host, a service |
| [02-https-and-backups](02-https-and-backups/) | one server | shared defaults, a LAN address per service, HTTPS, Tailscale, backups, secrets |
| [03-two-hosts-vlans](03-two-hosts-vlans/) | two servers | VLANs, a NAS, host modules, 1Password, moving a service |
| [04-identity](04-identity/) | three servers | service identities, mTLS, derived secrets, single sign-on |
| [05-edge](05-edge/) | three servers, a cloud instance, a JetKVM | internet access, an appliance, logs, image approval, a dashboard |

## Reading a lab

A lab is a CUE package: hl reads every `.cue` file in its directory as one spec. The files only make it easier to read:

- `lab.cue`: `hl.#Lab` and what the whole lab shares, like networks, the NAS, identities and sign-in.
- `hosts.cue`: the machines, and what runs on them besides services.
- `services.cue`: the services, and the defaults they share.

01 fits in one file. 05 adds a file per feature.

The CUE you need to read them:

- `services: [string]: {...}` is a pattern: every entry of `services` must match it, so it sets defaults for all of them.
- `*"srv01" | string` is a default: `"srv01"` unless the service says otherwise.
- `https?: ...` applies only to services that set `https` themselves.
- `_ @embed(file=...)` reads a file next to the spec, for a file too long to inline.

## Commands

hl changes two things on a host: the host's own layer (its OS configuration) and each service. They're applied separately.

```bash
hl check                  # validate the spec; no network
hl host add <host>        # apply a host's layer for the first time
hl host plan [host...]    # what applying hosts' layers would change
hl host apply <host...>   # apply hosts' layers
hl plan [service...]      # what applying services would change
hl apply <service...>     # apply services; never touches a host's layer
```

## Status

The labs show a spec as it should look, a little ahead of what hl accepts today. 01 to 03 compile, and hl's tests compare their output with golden snapshots. [DECISIONS.md](DECISIONS.md) records the choices behind the labs, numbered by lab; a lab's "Not built yet" section lists the decisions it waits on.
