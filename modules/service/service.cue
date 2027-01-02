package service

import (
	ipnet "net"

	"github.com/pdeslaur/hl/modules/storage/nfs"
	"github.com/pdeslaur/hl/schema"
)

// #Service runs containers in a pod as the service's own user. The pod lives
// in a network namespace with its own macvlan interface on the service's
// network, an optional Caddy sidecar terminates TLS, restic backs up its
// volumes and ~/.config every 6 hours, and podman auto-updates its images.
#Service: {
	module: "service"
	// The service's key in services; also its user and group, which Linux
	// limits to 32 characters: a letter or a digit, then letters, digits, "_",
	// "." and "-".
	name: =~"^[A-Za-z0-9][A-Za-z0-9_.-]{0,31}$"
	// The host it runs on.
	host: string
	// The images of the containers hl adds to its pod.
	sidecars: schema.#Sidecars
	// Also the gid, and the MAC: uid 2004 → b2:3f:d8:00:20:04.
	uid: int & >=1000 & <=9999
	// Name of the network, and its definition. Without one, the pod is on
	// podman's default network, in a namespace of its own, reaching out
	// through the host and reached on the host's address at its ports.
	// https, mtls, wireguard and credentials need a macvlan network. Its name
	// is letters, digits, "_", "." and "-", other than "." and "..".
	network?: _word
	net?:     schema.#Network
	// Ports published on the host's address, on podman's default network:
	// the same port in the pod. Rootless podman can't publish ports below
	// 1024.
	ports?: [...int & >=1024 & <65536]
	// Files in ~/.config by name, e.g. an app's config for a container to
	// mount as "~/.config/<name>": text, or parts joining text and secrets
	// like a podman secret's. A name may be in a directory of ~/.config,
	// "<dir>/<file>", which hl creates, but can't have . or .. segments. A
	// change restarts the pod, unless restart is false: for a file the app
	// watches. It must then mount the directory, not the file: hl replaces a
	// file, and a container that mounted it keeps the old one. executable makes
	// it 0755, for a script the container runs, rather than 0644.
	files: [=~"^([A-Za-z0-9._-]+/)?[A-Za-z0-9._-]+$" & !~"(^|/)\\.\\.?(/|$)"]: string | #File
	// Podman secrets of the service's user by name, for containers to list in
	// their secrets. A change restarts the pod.
	secrets: [Name=(=~"^[A-Za-z0-9_-]+$")]: #PodmanSecret & {_key: Name}

	// The pod's DNS servers, in order, rather than the host's: for a network
	// whose gateway answers DNS badly, such as one it routes through a VPN.
	// The pod's containers all use them, sidecars included.
	dns?: [...(string & ipnet.IP)] & [_, ...]

	// Every container's TZ, sidecars included, e.g. "America/Los_Angeles".
	// Containers don't set TZ themselves.
	timeZone?: string
	if timeZone != _|_ {
		containers: [_word]: env: TZ?: _|_
	}
	// By name: letters, digits, "_", "." and "-", other than "." and "..".
	containers: [_word]: #Container
}

// _word is the name of a network or a container, which units and paths hold.
_word: =~"^[A-Za-z0-9_.-]+$" & !~"^\\.\\.?$"

// #PodmanSecret is a 1Password field, a value joining fields and text, e.g.
// parts: [{op: "op://Lab/Secrets/X/KEY"}, {text: ": "}, {op: "op://Lab/Secrets/X/SECRET"}], or a secret the key
// broker derives (see #Derive). A value joins derived secrets with text only,
// never with 1Password fields.
// #File is a file's text, or its parts, whether a change restarts the pod,
// and whether it is executable.
#File: {
	text:       string
	restart:    *true | bool
	executable: *false | bool
} | {
	parts: [#SecretPart, ...#SecretPart]
	restart:    *true | bool
	executable: *false | bool
}

#PodmanSecret: schema.#Secret | {parts: [#SecretPart, ...#SecretPart], op?: _|_, env?: _|_} | {
	derive: #Derive
	// Excluded here as well as by closedness, which a secret from a field
	// of hl.#Lab, such as a bundle publisher's, doesn't carry.
	op?:  _|_
	env?: _|_
	// The secret's key in secrets, which a derived secret's name defaults to.
	_key: string
	derive: name: *_key | _
}
#SecretPart: {text: string} | {derive: #Derive} | {
	schema.#Secret

	// Replaces the field with hex(HMAC-SHA256(field, hmac)), as dns01proxy
	// passwords are derived.
	hmac?: string
	// With hmac, replaces the derived password with its bcrypt hash, as
	// dns01proxy's config holds it.
	bcrypt?: true
}

// #Derive is a secret the key broker derives from the service's SPIFFE ID, its
// name and its version, which no one stores: see ARCHITECTURE.md. A
// container lists it as an env secret, which it reads from a file a oneshot
// unit fetches before the pod starts.
#Derive: {
	// Defaults to the secret's key in secrets. Renaming a secret changes its
	// key unless name keeps the old one.
	name: =~"^[A-Za-z0-9_.-]+(/[A-Za-z0-9_.-]+)*$"
	// Raising it changes the secret.
	version:  *1 | int & >=1
	bytes:    *32 | int & >=16 & <=64
	encoding: *"hex" | "base64"
}

#Container: {
	// Fully qualified, so auto-updates know the registry.
	image:       schema.#Image
	entrypoint?: string
	exec?:       string
	user:        *"10001" | string
	group:       *"10001" | string
	caps: {
		drop: *["ALL"] | [...string]
		add: *[] | [...string]
	}
	noNewPrivileges: *true | bool
	// "registry" also pulls a newer image, if there is one, each time the
	// container starts.
	autoUpdate: *"registry" | "local" | "off"
	env: [string]: string
	// Extra mounts, as podman run --mount takes them.
	mounts: *[] | [...string]
	devices: *[] | [...string]
	// Secret= lines, e.g. "TOKEN,type=env"; TOKEN must be one of the service's
	// secrets. A derived secret's variable, its target or else its name, must
	// be a valid name: letters, digits and _, not starting with a digit.
	secrets: *[] | [...string]
	// Kernel parameters for the pod's namespaces, e.g. "net.ipv4.ip_forward=1".
	sysctls: *[] | [...string]
	health?: {
		// Run with /bin/sh -c, or without a shell as a JSON array, e.g.
		// ["/bin/app", "healthcheck"], for images that have none.
		cmd:          string
		interval?:    string
		timeout?:     string
		startPeriod?: string
		retries?:     int & >0
	}
	// When systemd considers the container started; "healthy" waits for the
	// health check.
	notify?: "true" | "false" | "healthy"
	// Runs to completion once each time the pod starts, such as a database
	// migration, rather than being restarted. Containers needing it done
	// list it in requires and after.
	oneshot: *false | bool
	if oneshot {
		notify?: _|_
	}

	// Other containers of the service, by name.
	requires: *[] | [...string]
	bindsTo: *[] | [...string]
	upholds: *[] | [...string]
	after: *[] | [...string]
	// The signal `systemctl reload` sends the container, such as "SIGHUP",
	// for an app that re-reads its config on it without restarting.
	reloadSignal?: =~"^SIG[A-Z0-9]+$"
	// Other containers of the service, each setting reloadSignal, reloaded
	// each time this one starts, once systemd considers it started (see
	// notify): an app re-reading a file this one writes at start. The reload
	// is queued without waiting for it, as they may wait for this one to
	// start; one that isn't running is left alone.
	reloads: *[] | [...string]
	// Gives the container the host SPIRE agent's Workload API, for an app
	// fetching the service's SVIDs itself: the socket's directory, mounted
	// read-only and not relabeled, and SPIFFE_ENDPOINT_SOCKET pointing at
	// it. Needs workloadidentity.
	workloadAPI: *false | bool
	// Writes a JWT-SVID of the service for audience each time the container
	// starts, fetched from the host SPIRE agent before the container is
	// created, and mounts it read-only at path: for an app reading a token
	// from a file at start, which can't fetch it itself. Needs workloadidentity.
	jwtSVID?: {
		audience: =~"^[A-Za-z0-9._:/-]+$"
		// Without ":", which would start the mount's options, whitespace or
		// control characters.
		path: =~"^/[^:\\pZ\\p{Cc}]*$"
	}
	// systemd's TimeoutStartSec, e.g. "5min".
	startTimeout?: string
	// Seconds podman waits for the container to exit after its stop signal
	// before killing it, 10 by default: for an app whose clean shutdown can
	// take longer. Below systemd's 90s stop timeout, which would kill the
	// podman command stopping it.
	stopTimeout?: int & >0 & <90
	// Mount target → a named volume of the service, a path on the host, a
	// path under the service's home as "~/…", or a directory of one of the
	// lab's NAS shares, which the host mounts; ":ro", or ro on a share's
	// directory, mounts it read-only.
	// Volume lines end in :z, asking podman to relabel them for SELinux; false
	// leaves the option off.
	relabel: *true | bool
	volumes: [=~"^/"]: =~"^[a-z0-9-]+(:ro)?$" | =~"^/" | =~"^~/" | {"nfs": nfs.#NFSVolume}
	// Quadlet keys hl doesn't type, by section of the container's unit,
	// such as quadlet: Container: ShmSize: "1g", a list for a repeated key,
	// added after hl's own: podman validates them at hl check. A [Container]
	// key an option above sets is refused.
	quadlet?: [=~"^[A-Z][A-Za-z]*$"]: [=~"^[A-Z][A-Za-z0-9]*$"]: string | [...string]
}
