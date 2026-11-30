# 03: two hosts and VLANs

Two hosts, an amd64 server running Ubuntu and an arm64 one running openSUSE MicroOS, with services split across VLANs, a NAS for media and backups, and the hosts' own configuration managed too. Secrets move to 1Password.

- **VLANs**: `dmz` (10) for what users reach, `apps` (60) for the rest. The router routes between them and firewalls by VLAN; the hosts stay on the untagged LAN. Each host's link carries the VLANs of the services placed on it: hl adds the interfaces, with `netplan` on Ubuntu and NetworkManager on MicroOS, as the platform says.
- **The NAS**: `nas` names its shares; a volume or a backup repository names its share, and the host running the service mounts it at `/mnt/nas/<share>`. Jellyfin's media share moves with Jellyfin. srv02 mounts its shares under a tmpfs, MicroOS's `/mnt` being read-only.
- **The hosts' own layer**: time from NTS-authenticated servers with chrony, and sshd taking keys alone, on every host through a pattern constraint.
- **Moving a service**: Vaultwarden starts on `srv01`. Changing its `host` to `srv02` and running `hl move vaultwarden` backs it up and stops it on `srv01`, removes it there, and restores it on `srv02` from that backup. Its MAC comes from its uid, so it keeps its address.

## Needs

- [02](../02-https-and-backups/)'s `srv01`, and an arm64 machine running openSUSE MicroOS as `srv02`.
- A switch port to each host carrying VLANs 10 and 60 tagged, the LAN untagged.
- A NAS exporting `/export/backups` and `/export/media` over NFS to both hosts.
- A 1Password account, its desktop app signed in, and `OP_ACCOUNT` set.

## Run

```bash
hl host plan
hl host apply srv01 srv02
hl plan
hl apply whoami vaultwarden jellyfin
# later, with vaultwarden's host changed to srv02:
hl move vaultwarden
```

## What it shows

- **Needs unify**: two services on one host needing the same mount or VLAN get one; a service's need that contradicts the host's own declaration fails `hl check`, naming both.
- **Proxy options under neutral names**: `https.timeouts.send`, Caddy's `write_idle`.

## Not built yet

- VLAN interfaces as a capability, the renderer from the platform (`DECISIONS.md` 03.1).
