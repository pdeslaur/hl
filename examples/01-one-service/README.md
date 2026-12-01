# 01: one service

One Raspberry Pi running one service, `whoami`, a small web server that answers with the request it got.

## Concepts

### The lab

`hl.#Lab` is the schema of a whole spec. Embedding it checks the lab as a whole: a misspelled field, two services with the same uid, or a service on a host that doesn't exist is an error.

```cue
hl.#Lab
```

### A host

A machine hl manages over SSH, at `ssh.host`, as your SSH user unless `ssh.user` says otherwise. `platform` names its OS, its CPU (`arch`) and, on Debian, what manages its network (`netconfig`), so hl knows how to configure it.

```cue
hosts: pi: {
	platform: schema.#Debian & {arch: "arm64", netconfig: "networkmanager"}
	ssh: host: "pi.example.com"
}
```

### A service

One or more containers. `host` names the host it runs on, by its key under `hosts`. `uid` is the Linux user it runs as, its own, so services can't read each other's files. A container has an `image`, and `exec`, the arguments it runs with.

```cue
services: whoami: {
	host: "pi"
	uid:  2001
	containers: app: {
		image: "docker.io/traefik/whoami:v1"
		exec:  "--port 8080"
	}
}
```

### A pod

A service's containers run together in a rootless podman pod. With no `network`, the pod gets podman's default one, and `ports` are published on the host's address: `http://pi.example.com:8080`. Rootless podman can't publish ports below 1024.

```cue
services: whoami: ports: [8080]
```

hl installs what the service needs on its host, like podman and the service's user; the spec doesn't list it.

## You need

- A Raspberry Pi running Raspberry Pi OS, reachable over SSH with a key, as a user with passwordless sudo.

## Run

```bash
hl check             # validate the spec
hl host add pi       # prepare the host, once
hl plan              # show what would change
hl apply whoami      # deploy the service
hl logs whoami -f
```
