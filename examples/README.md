# Examples

Five labs, each a complete spec, from one service on one Raspberry Pi to a fleet with an identity plane, an edge and appliances. Each builds on the one before it, and each directory stands alone: copy one and change the names.

| Lab | Hosts | Shows |
|---|---|---|
| [01-one-service](01-one-service/) | one Pi | one service, nothing else |
| [02-https-and-backups](02-https-and-backups/) | one amd64 server | a macvlan, HTTPS with ACME, a tailnet, restic to a local disk, secrets from the environment |
| [03-two-hosts-vlans](03-two-hosts-vlans/) | an amd64 and an arm64 server | VLANs, a NAS, host modules, 1Password, moving a service |
| [04-identity](04-identity/) | three servers | SPIRE with and without a TPM, mTLS between services, derived secrets, SSO |
| [05-edge](05-edge/) | three servers, a cloud instance, a JetKVM | a forwarder behind a bastion, a Cloudflare tunnel, journal upload, image approval, hlet |

Every lab compiles in `hl`'s tests, with a golden snapshot of each bundle, and together they use every module and option.

## Decisions

The labs are written as a spec should look, ahead of what hl accepts. [DECISIONS.md](DECISIONS.md) records the choices behind them, numbered by lab; each README lists what it needs that isn't built yet, by those numbers. A lab compiles once its list is empty.
