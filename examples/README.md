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

A lab is a CUE package: every `.cue` file in its directory starts with `package lab`, and hl reads them together as one spec. The files only make it easier to read:

- `lab.cue`: `hl.#Lab` and what the whole lab shares, like networks, the NAS, identities and sign-in.
- `hosts.cue`: the machines, and what runs on them besides services.
- `services.cue`: the services, and the defaults they share.

01 fits in one file, written like JSON. 02 introduces the CUE the others use. 05 adds a file for each group of features: `edge.cue`, `appliances.cue`, `operations.cue`.

## Commands

hl changes two things on a host: the host's own layer (its OS configuration) and each service. They're applied separately.

```bash
hl check                  # validate the spec; no network
hl host add <host>        # apply a host's layer for the first time
hl host plan [host...]    # what applying hosts' layers would change
hl host apply <host...>   # apply hosts' layers
hl plan [service...]      # what applying services would change
hl apply <service...>     # apply services; never touches a host's layer
hl logs <service>         # a service's logs; -f follows
hl backup <service...>    # back up now, with the pod stopped
hl move <service>         # move a service and its data to the host the spec now names
hl host devid <host>      # make the key a host proves its identity with (04)
```

## Status

The labs show a spec as it should look, a little ahead of what hl accepts today. 01 to 03 work, and hl's tests compare their output with golden snapshots; 04 and 05 don't yet. [DECISIONS.md](DECISIONS.md) records the choices behind the labs, numbered by lab; a lab's "Not built yet" section lists the decisions it waits on.
