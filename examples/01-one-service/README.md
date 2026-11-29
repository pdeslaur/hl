# 01: one service

One Raspberry Pi on a home network, running one service, `whoami`, which answers with the request it got. No VLANs, no TLS, no backups, no secrets.

The service gets its own Linux user and its own address on the LAN: a macvlan with a MAC derived from its uid (2001 → `b2:3f:d8:00:20:01`), configured by the router's DHCP. Reserve an address for that MAC and name it `whoami` in the router's DNS, and it answers on `http://whoami:8080`.

## Needs

- A Pi running Raspberry Pi OS, reachable over SSH with a key, as a user with passwordless sudo.
- A router handing out addresses by DHCP on the LAN.

## Run

```bash
hl check
hl host add pi       # the host's layer, the first time
hl plan
hl apply whoami
hl logs whoami -f
```

## Gaps

- **01.1, a lab schema.** Today the spec declares `hosts`, `services` and `networks` itself and copies hl's fleet checks (placement, unique uids, disjoint names) into its own `checks.cue`. `hl.#Lab` would hold all three, with the checks, so a lab starts from one line.
- **01.2, placement on the service.** Today a host lists its services. With `host:` on the service, a service lives in one place, "runs on exactly one host" needs no check, and moving it is a one-line change. The cost: a host's services are no longer visible in its own definition.
- **01.3, derived host modules.** A host running services needs `netns` today, declared by hand. hl would add it, and `restic` once a service backs up, from the services placed on the host; options stay settable for the cases that need them (`shims`, `selinux`).
- **01.4, optional backups.** `backup` is required today, with a 1Password password.
- **01.5, a service without a macvlan.** A macvlan needs a router handing out addresses on the host's link, and a host can't reach its own macvlans without a shim. For a first lab, a service could instead publish its ports on the host's address, `network: "host"` with `ports: [8080]`, as plain podman would. It gives up the service's own address, firewall rules by service and DHCP reservations by MAC, which every later lab relies on. Is that a mode hl should have, or should the first lab teach the macvlan?
