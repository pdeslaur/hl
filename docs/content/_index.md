---
title: hl
---

`hl` (short for *homelab*) deploys your homelab from a spec you write in CUE. You describe your hosts and the services they run. `hl` checks the spec on your machine, shows what would change, and applies it to each host over SSH. Each service runs in rootless Podman containers, as a Linux user of its own.

- [Quick start]({{< relref "/quick-start" >}}): install `hl` and deploy a first service.
- [Learn]({{< relref "/learn" >}}): why `hl` exists and what it does.
- [Guides]({{< relref "/guides" >}}): do one task at a time.
- [Reference]({{< relref "/reference" >}}): look up commands and options.
