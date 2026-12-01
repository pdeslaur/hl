# 01: one service

One Raspberry Pi running one service, `whoami`, a small web server that answers with the request it got.

The spec is written in CUE, which reads like JSON here: keys and values, nested in braces, with `//` comments. [02](../02-https-and-backups/) starts using what CUE adds.

## Concepts

### The lab

`hl.#Lab` is hl's schema for a whole spec, imported from hl's CUE package. A name starting with `#` is a schema, not a value. Writing it on a line of its own checks the whole file against it: a misspelled field, two services with the same uid, or a service on a host that doesn't exist is an error.

```cue
import "github.com/pdeslaur/hl"

hl.#Lab
```

### A host

A machine hl manages over SSH, at `ssh.host`, as your SSH user unless `ssh.user` says otherwise. `platform` describes its OS, so hl knows how to configure it: its CPU (`arch`), where hl keeps its state, its init system, whether hl needs `sudo`, its package manager, its security module (`lsm`) and what manages its network.

```cue
hosts: {
	pi: {
		platform: {
			arch:      "arm64"
			stateDir:  "/var/lib/hl"
			init:      "systemd"
			sudo:      true
			packages:  "apt"
			lsm:       "apparmor"
			netconfig: "networkmanager"
		}
		ssh: {
			host: "pi.example.com"
		}
	}
}
```

### A service

One or more containers. `host` names the host it runs on, by its key under `hosts`. `uid` is the Linux user the service runs as, a user of its own, so services can't read each other's files; each service in the lab needs a different one. A container has an `image`, and `exec`, the arguments passed to the image's entrypoint.

```cue
services: {
	whoami: {
		host: "pi"
		uid:  2001
		ports: [8080]
		containers: {
			app: {
				image: "docker.io/traefik/whoami:v1"
				exec:  "--port 8080"
			}
		}
	}
}
```

### A pod

A service's containers run together in a podman pod, rootless: as the service's user, never root. With no `network`, the pod gets podman's default one, and `ports` are published on the host's address: `http://pi.example.com:8080`. Rootless podman can't publish ports below 1024.

hl installs what the service needs on its host, like podman and the service's user; the spec doesn't list it.

## You need

- A Raspberry Pi running Raspberry Pi OS, reachable over SSH with a key, as a user with passwordless sudo.

## Run

```bash
hl check             # validate the spec
hl host add pi       # prepare the host, once
hl plan              # show what applying the service would change
hl apply whoami      # deploy the service; the host's layer is left alone
hl logs whoami -f
```
