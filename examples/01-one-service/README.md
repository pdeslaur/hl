# 01: one service

One Raspberry Pi on a home network, running one service, `whoami`, which answers with the request it got. No VLANs, no TLS, no backups, no secrets, and no host modules: hl adds what the service needs on its host.

The service runs as its own Linux user, in a rootless podman pod with its own network namespace, podman's default. Its port is published on the host's address: `http://pi.example.com:8080`.

## Needs

- A Pi running Raspberry Pi OS, reachable over SSH with a key, as a user with passwordless sudo.

## Run

```bash
hl check
hl host add pi       # the host's layer, the first time
hl plan
hl apply whoami
hl logs whoami -f
```

## What it shows

- **`hl.#Lab`** declares `hosts`, `services` and `networks` and holds the fleet-wide checks: host names and service names are disjoint, uids are unique, every service's host exists, no two services on a host publish the same port. It's closed: a misspelled top-level field is an error.
- **`host:` on the service** places it. Moving it is changing that line and running `hl move`.
- **Podman's default network** when a service names none: its own namespace, `ports` published on the host's address. Ports below 1024 are refused, since rootless podman can't publish them.
- **No backup block**: the service has no volumes, so nothing to back up. A service with volumes and no backup gets a warning from `hl check`.

## Not built yet

- `hl.#Lab` and placement on the service (`DECISIONS.md` 01.1, 01.2).
- Host modules from services' needs: here `netns` isn't needed, as the service has no macvlan (01.3).
- Optional backups and the warning (01.4).
- Network kinds, the default one first (01.5).
