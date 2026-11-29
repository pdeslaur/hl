# 03: two hosts and VLANs

Two hosts, a Raspberry Pi OS Pi and a MicroOS Pi, with services split across VLANs, a NAS for media and backups, and the hosts' own configuration managed too. Secrets move to 1Password.

- **VLANs**: `dmz` (10) for what users reach, `apps` (60) for the rest. The router routes between them and firewalls by VLAN; the hosts stay on the untagged LAN. Each host's link carries the VLANs of the services placed on it, as `netplan` on Raspberry Pi OS and NetworkManager on MicroOS.
- **The NAS**: both hosts mount its `backups` share over NFS, and the host running Jellyfin its `media` share, read-only.
- **The hosts' own layer**: time from NTS-authenticated servers with chrony, and sshd taking keys alone.
- **Moving a service**: Vaultwarden starts on `pi01`. Changing its `host` to `pi02` and running `hl move vaultwarden` backs it up and stops it on `pi01`, removes it there, and restores it on `pi02` from that backup. Its MAC comes from its uid, so it keeps its address.

## Needs

- [02](../02-https-and-backups/)'s Pi as `pi01`, and a second Pi running openSUSE MicroOS as `pi02`.
- A switch port to each Pi carrying VLANs 10 and 60 tagged, the LAN untagged.
- A NAS exporting `/export/backups` and `/export/media` over NFS to both hosts.
- A 1Password account, its desktop app signed in, and `OP_ACCOUNT` set.

## Run

```bash
hl host plan
hl host apply pi01 pi02
hl plan
hl apply whoami vaultwarden jellyfin
# later, with vaultwarden's host changed to pi02:
hl move vaultwarden
```

## Gaps

- **03.1, VLAN interfaces from the services.** Today a host declares a `netplan` or `networkmanager` instance whose VLANs a comprehension computes from every network. hl would add one per host, from the networks its services use, picking the module from the platform. A host that needs a VLAN no service of its uses, for a shim or the host's own address, still declares it.
- **03.2, host paths a service needs.** Jellyfin mounts `/mnt/nas/media`, which only exists where the `nfs` module mounts it. Moving Jellyfin to a host without the mount would start it on an empty directory. hl could check that a container's absolute host paths sit under a mount of its host's `nfs` instances, or a path the host declares.
- **03.3, `#Host.cert`.** Every host has `cert: domains` today, for dns01proxy's accounts. It belongs to `lego`'s options, used in [05](../05-edge/), not to every host.
- **03.4, host modules shared by every host.** A pattern constraint over `hosts` adds chrony and sshd to both, as `services` gets its defaults in [02](../02-https-and-backups/). Works today; kept.
