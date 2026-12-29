---
title: Why hl
weight: 1
---

General-purpose tools such as Ansible and pyinfra run the same operations on many hosts, one operation at a time, and check each one over SSH. In a homelab, most hosts run different services. They spend most of a deploy waiting for each other.

`hl` starts from the services instead. You declare each service and the host it runs on:

```cue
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

**Your machine does the thinking.** `hl` checks the whole spec and works out every file and systemd unit before it connects to a host. A mistake such as two services with the same `uid` fails before anything changes.

**Hosts don't wait for each other.** `hl` sends each host its whole desired state over one SSH connection, and works on all hosts at the same time. On the host, a small program called `hl-agent` compares that state with what it applied last, and changes only what differs.

**Each service stays separate.** A service has its own Linux user and its own rootless Podman containers. Deploying a service doesn't change the host's own configuration, which has [commands of its own](https://github.com/pdeslaur/hl/blob/main/docs/operations.md#design-notes).

**Secrets stay out of the spec.** The spec refers to a secret in 1Password or in an environment variable. `hl` reads its value when it runs.

To try it, [deploy your first service]({{< relref "/quick-start/deploy-your-first-service" >}}). The [architecture document](https://github.com/pdeslaur/hl/blob/main/docs/architecture.md) covers the design in depth.
