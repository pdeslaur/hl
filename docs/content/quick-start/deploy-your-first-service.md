---
title: Deploy your first service
weight: 1
---

Go from an empty directory to a small web server, `whoami`, running on a host of yours.

## Prerequisites

- An Ubuntu host whose package manager offers a Podman release that `hl` supports. The [minimum version](https://github.com/pdeslaur/hl/blob/main/modules/service/podman/podman.go) is `MinVersion` in the source.
- A user on that host that can run `sudo` without a password.
- An SSH agent on your machine, holding a key that signs in as that user.
- The host's key in `~/.ssh/known_hosts`. Connect once with `ssh` to add it.

## Steps

1. **Install `hl`.** On macOS or Linux, use [Homebrew](https://brew.sh):

   ```bash
   brew install pdeslaur/tap/hl
   ```

   On Windows, download the `.zip` archive for your processor from the [latest release](https://github.com/pdeslaur/hl/releases/latest), extract `hl.exe` and put it on your `PATH`.

2. **Write a spec.** Create `lab.cue` in an empty directory:

   ```cue
   package lab

   import (
   	"github.com/pdeslaur/hl"
   	"github.com/pdeslaur/hl/schema"
   )

   hl.#Lab

   hosts: pi: {
   	platform: schema.#Ubuntu & {arch: "arm64"}
   	ssh: host: "pi.example.com"
   }

   services: whoami: {
   	host: "pi"
   	uid:  2001
   	ports: [8080]
   	containers: app: {
   		image: "docker.io/traefik/whoami:v1"
   		exec:  "--port 8080"
   	}
   }
   ```

   Replace `pi.example.com` with your host's address, and `arm64` with `amd64` if it has an Intel or AMD processor. `hl` signs in as the `User` that `~/.ssh/config` sets for the host, or else as your local username. To use another one, add `ssh: user: "<name>"` to the host.

3. **Check the spec.** This doesn't connect to the host:

   ```bash
   hl check
   ```

   ```text
   pi: 3 files, 0 units
   whoami on pi: 4 files, 3 units
   ```

4. **Set up the host.** This installs what services need, such as Podman. `hl` shows the plan and asks before it changes anything:

   ```bash
   hl host apply pi
   ```

5. **Deploy the service.** `hl` shows the plan and asks again:

   ```bash
   hl apply whoami
   ```

6. **Try it.** `whoami` answers with details of your request:

   ```bash
   curl http://pi.example.com:8080
   ```

   If it doesn't answer, read its logs with `hl logs whoami`.

Next, read [Why hl]({{< relref "/learn/why-hl" >}}), or grow this lab with the [examples](https://github.com/pdeslaur/hl/tree/main/examples).
