# Examples

Five labs, each a complete spec, from one service on one Raspberry Pi to a fleet with an identity plane, an edge and appliances. Each builds on the one before it, and each directory stands alone: copy one and change the names.

| Lab | Hosts | Shows |
|---|---|---|
| [01-one-service](01-one-service/) | one Pi | a service on the LAN, nothing else |
| [02-https-and-backups](02-https-and-backups/) | one Pi | HTTPS with ACME, restic to a local disk, secrets without an account |
| [03-two-hosts-vlans](03-two-hosts-vlans/) | two Pis | VLANs, a NAS, host modules, 1Password, moving a service |
| [04-identity](04-identity/) | three Pis | SPIRE, mTLS between services, derived secrets, SSO |
| [05-edge](05-edge/) | three Pis, a VPS, a JetKVM | a forwarder behind a bastion, a Cloudflare tunnel, journal upload, image approval, hlet |

Every lab compiles in `hl`'s tests, with a golden snapshot of each bundle, and together they use every module and option.

## Gaps

The labs are written as a spec should look, ahead of what hl accepts. Each place hl doesn't support yet is marked in the spec:

```cue
// GAP(02.1): what's missing, and the choice to make.
```

and listed in the lab's README. A gap closes when the lab compiles without it.
