# Writing a module

A module is a Go package under `modules/` that renders part of a host's
bundle: the files, units, users, directories, secrets and packages the agent
applies on the host. Its options are a CUE definition next to its Go code.

## Concepts and implementations

Modules are grouped by **concept**, what they do, such as `backup` or
`time`. Each **implementation** of a concept is a tool doing it, such as
`restic` or `chrony`. A module lives at `modules/<concept>/<implementation>`,
and its id is that path with dots: `modules/time/chrony` is `time.chrony`.

There are two kinds of module:

| Kind | What it is | How the spec sets it | Go interface |
|------|------------|----------------------|--------------|
| **Host module** | Something the host itself runs, such as chrony or sshd | An instance under a host's `modules`, with `module: "<id>"` | `modules.Module` |
| **Facet** | A feature of one service, such as HTTPS or backups | A field of a service named for the concept, with a key naming the implementation: `backup: restic: {...}` | `modules.Facet` |

`service` is a host module itself, and it renders its facets. podman and
netns, which every service needs, are part of it, under `modules/service`.

## The package

A module's package holds:

- `<name>.go`: the options struct and its methods.
- `<name>.cue`: the options' CUE definition, in a CUE package with the same
  name as the Go package.
- `*.tmpl` (or `templates/*.tmpl` for modules with several): optional
  templates for the files it writes, embedded with `//go:embed *.tmpl` or
  `//go:embed templates/*.tmpl` and parsed with `modules.Templates`. A template
  that uses a missing key fails.
- `<name>_test.go`: its tests.

A concept's directory, `modules/<concept>`, holds the concept's own package:
the facet's shared options for a facet's concept, or just a `doc.go` for a
host module's.

## Options

The CUE definition is the schema: types, defaults, constraints and comments
for the people writing specs. The Go struct mirrors it field by field with
`json` tags, and holds the values after CUE has checked them and filled in
defaults.

- hl decodes options strictly: an option Go doesn't know is an error.
- `TestOptionsMatch` (host modules) and `TestFacetOptionsMatch` (facets) in
  `modules/standard` compare each Go struct with its CUE definition in both
  directions. Keep both sides in step.
- Secrets are `modules.Secret` (CUE `schema.#Secret`): a reference to a
  provider, never the value. `Secret.Bundle()` gives the agent that
  reference, and the agent resolves it on the host.
- Images are options with defaults, such as `image: *"docker.io/…:latest" |
  schema.#Image`.

## The Builder

Every module adds to the bundle through a `*modules.Builder`:

| Method | Adds |
|--------|------|
| `Package(names...)` | Packages, by Debian name; renamed for openSUSE hosts |
| `User`, `Dir`, `File`, `Secret` | A user, directory, file or podman secret |
| `Template(file, tmpl, name, data)` | A file whose contents are a rendered template |
| `Unit` | A systemd unit, and what to do when its files change |

- **Paths are claimed.** Two instances adding the same path, user, secret or
  unit is an error.
- **Order matters.** The agent runs a bundle's units in the order they were
  added.
- Files the host itself owns use `modules.RootOwner`.

## Host modules

A host module implements `modules.Module`:

```go
Render(h modules.Host, b *modules.Builder) error
```

`modules.Host` holds the host's `Name`, `Platform` (package manager, init,
security module) and `Link`. Branch on `Platform` when distributions differ,
and return an error for a platform the module doesn't support.

To add one:

1. Write the package at `modules/<concept>/<implementation>`. Its CUE
   definition sets `module: "<concept>.<implementation>"`. A new concept's
   directory also gets a `doc.go` saying what the concept is.
2. Register it from the package's `init`:

   ```go
   func init() {
   	modules.Register("time.chrony", func() any { return new(Chrony) })
   }
   ```

   A host module is whatever registers a `modules.Module`, so an id under a
   facet's concept, such as `edge.wireguard.forwarder`, is never taken
   for one of its implementations.
3. Blank-import the package in `modules/standard/standard.go`.

`TestEveryModuleHasADefinition` checks that every registered host module
has a CUE definition, and the reverse.

See `modules/time/chrony` for a small example.

## Facets

A facet is a feature of a service. It implements `modules.Facet`:

```go
Extend(s modules.Service, p *pod.Pod, b *modules.Builder) error
```

- `s` is what the facet knows about its service: its name, UID, host, owner,
  home and `~/.config`, its pod unit, its network namespace, and its other
  facets. Its methods hold the service's conventions, so a facet doesn't
  repeat them: `s.PodmanSecret` and `s.ConfigFile` name a secret and a file
  the pod restarts on, and `s.RequireNamespace` refuses a service without a
  namespace of its own, which only a macvlan network gives it. A sidecar
  mounts a named volume by `pod.VolumeUnit`. A sidecar proving the
  service's SPIFFE ID reaches the Workload API through
  `workloadidentity.Of(s.Facets)`, never through its implementation:
  `WorkloadAPI()` gives the volume to mount and the address
  (`Endpoint.Env()` for SPIFFE's libraries) and `JWTSVID` the command writing
  a JWT-SVID; a sidecar acting through cloudflare-sts uses `cloudflarests.For`.
- `p` is the service's pod. `p.Add` adds a container (`*pod.Container`, the
  quadlet keys hl sets), `p.Volume` adds a named volume, and `p.Container`
  finds a container by name. hl renders the pod into quadlet units after
  every facet has run.
- `b` adds anything else, such as config files and secrets. Units a facet
  adds come after the service's own.

A facet comes in two parts, a concept and its implementations, unless it's
an [extension](#an-extension).

### The concept

`modules/<concept>` defines what every implementation shares:

- A CUE definition of the shared options, such as `#Mesh: {port: int}`.
- A Go type mirroring it, with an `Impl` field (`json:"-"`) holding the
  implementation, registered as `service.<concept>`.
- An `Implementation` interface: what an implementation does, given the
  shared options.

The type implements `modules.Concept` (a `Facet` with `Implementation()
any`). `modules.DecodeConcept` decodes the shared options and the one key
naming a registered implementation; `modules.As` checks that the
implementation implements the interface. `modules/mesh/mesh.go` in full:

```go
func init() {
	modules.Register("service.mesh", func() any { return new(Mesh) })
}

type Mesh struct {
	Port int            `json:"port"`
	Impl Implementation `json:"-"`
}

type Implementation interface {
	Extend(s modules.Service, m *Mesh, p *pod.Pod, b *modules.Builder) error
}

func (m *Mesh) UnmarshalJSON(data []byte) error {
	type plain Mesh
	impl, err := modules.DecodeConcept("mesh", data, (*plain)(m))
	if err != nil {
		return err
	}
	return modules.As(impl, &m.Impl, "mesh")
}

func (m *Mesh) Implementation() any { return m.Impl }

func (m *Mesh) Extend(s modules.Service, p *pod.Pod, b *modules.Builder) error {
	return m.Impl.Extend(s, m, p, b)
}
```

What every implementation does the same way goes in the concept, not in
each implementation: the backup concept checks `backup.exclude` and lists
the volumes, for example, and restic only backs them up.

### An implementation

`modules/<concept>/<implementation>` holds one implementation's own options
and implements the concept's `Implementation`. It registers as
`<concept>.<implementation>`:

```go
func init() {
	modules.Register("mesh.tailscale", func() any { return new(Tailscale) })
}
```

Another implementation, such as `mesh.netbird`, plugs in without changing
the concept or the service.

### Adding a facet

1. Write the concept's package, if the concept is new, and the
   implementation's.
2. In `facets.cue`, add the concept's field to `#Service`, and the
   implementation's key to the concept's definition, optional and quoted:

   ```cue
   #Mesh: {mesh.#Mesh, "tailscale"?: tailscale.#Tailscale}
   ```

   hl requires exactly one key. Quoting the key keeps it from hiding the
   import with the same name.
3. Blank-import both packages in `modules/standard/standard.go`.

`TestFacets` checks that `#Service` has a field for each registered facet,
and no others. `TestFacetOptionsMatch` compares each implementation with
its key.

### An extension

An extension adds a field of its own to services, for a feature with a
single way of doing it, such as a sidecar from elsewhere. It has no
concept or implementation key: the field holds its options, image
included. `modules/credentials`, `modules/cloudflarests`, `modules/apparmor` and
`modules/hlet` are extensions, written the way a module from another Go
module would be (see [Modules from another Go module](#modules-from-another-go-module)).

- Its package's CUE defines `#Extension`, which `facets.cue` embeds in
  `#Service`. It holds the field, optional, and may add to the service's
  other fields when it's set, such as a container, a call in `mtls`, or
  `workloadidentity: {}`. A field it reads, it declares as `_`, which
  brings it into scope:

  ```cue
  #Extension: {
  	oidc?: #OIDC
  	let relay = oidc
  	containers?: _
  	if oidc != _|_ {
  		workloadidentity: {}
  		containers: oidc: {image: relay.image, env: ISSUER: relay.issuer}
  	}
  }
  ```

  An alias like `relay` is needed when a label it adds, here the container
  `oidc`, would hide the field.
- Its Go type mirrors the field and registers as `service.<field>`. Its
  `Extend` adds nothing when the CUE did it all, as it can for the
  example above, or adds to the pod and bundle, as credentials adds its
  decrypting unit. An extension's field may be a map, as credentials is.

To add one, write the package, embed its `#Extension` in `#Service` in
`facets.cue`, and blank-import it in `modules/standard/standard.go`.

### Optional interfaces

A facet, or a concept's implementation, can also implement any of these:

| Interface | Method | Effect |
|-----------|--------|--------|
| `modules.Finisher` | `Finish(s, p, b)` | Runs after every facet's `Extend`, to read the whole pod, as backups read its volumes |
| `modules.Requester` | `Needs() Needs` | Asks the host for something; see [Host needs](#host-needs) |
| `modules.Backer` | `Unbacked(volumes)` | Decides which named volumes no backup holds; without one, hl warns about every named volume |
| `modules.LocalhostExposer` | `LocalhostExposure()` | Says that its peers reach every port on the pod's localhost; hl warns when that bypasses another feature or reaches more than one app |
| `https.Proxy` | `Ports()`, `Hostnames()` | Serves the service over HTTPS |
| `https.Front` | `ClientIPHeader()` | Sits in front of the proxy, such as a tunnel, and passes the client's address in that header |

### Facets working together

Facets don't import one another. A facet finds another by what it does,
with `modules.Find[T](s.Facets)`, which also looks at each concept's
implementation:

```go
if proxy, ok := modules.Find[https.Proxy](s.Facets); ok {
	domains = proxy.Hostnames()
}
```

Here an edge routes to whatever serves HTTPS, without knowing it is Caddy.
A facet that works with another should also work, or fail with a clear
error, when the other is missing.

Rules between fields go in CUE, in `facets.cue`, such as "a tunnel with an
`id` implies `workloadidentity`". A rule reading a field must not read one
that another rule adds to: CUE refuses a condition whose inputs change
after it is read. Values one facet computes for another go through a
Go interface, such as `https.Proxy`.

## Host needs

A module that needs something from its host implements `Requester`, and
returns a `modules.Needs`. A facet's implementation may implement it too:
hl asks both, as `modules.Find` looks into both, so a concept never
forwards its implementation's needs.

- `Podman` and `Macvlan` ask for what every service runs on, which the
  `service` module asks for.
- `SPIFFE` asks for the SPIRE agent; see [Exports](#exports).
- `SPIFFEDelegates` lets a host module get other workloads' SVIDs through
  the SPIRE agent's DelegatedIdentity API. It names the workload the module
  exports and the group of its user, by number, which alone may open the
  API's socket, `/run/spire/admin/api.sock`: give the user a group of its
  own. A host has one delegate at most, and the lab's `identity.version` must
  be 1.15.2 or later.

  ```go
  func (m *Broker) Needs() modules.Needs {
  	return modules.Needs{SPIFFE: true, SPIFFEDelegates: []modules.SPIFFEDelegate{{Workload: "broker", GID: m.UID}}}
  }
  ```

  **Warning:** a delegate can act as every workload registered on its host,
  except admin and downstream ones. Ask only on hosts without sensitive
  services.
- `Shares` asks for the lab's NAS shares, by name, which the host mounts
  under `/mnt/nas` with its own options; a facet implementing `nfs.Sharer`,
  as restic's repository on a share does, asks through the service.
- `Modules` asks for host modules of the facet's own, each by the name it
  renders as: restic's backups ask for `restic`, which installs restic and
  the units reporting each backup's result.

hl merges the requests of a host's services and renders the host modules
providing them; a spec never declares them. A host renders each name once:
requests for the same name must be equal, or the module implements
`modules.Merger` to merge them. Two requests that contradict each other
fail `hl check`, naming both services.

## Exports

What a module publishes to the rest of the lab, beyond its host, it
declares in its CUE definition's `#exports` (`schema.#Exports`). A
definition, it is never one of the options Go decodes, so the Go struct
doesn't mirror it. `hl.#Lab` collects exports from every host's modules and
every service's facets, extensions and their implementations, and
delegated identities and identities for units from the lab's `workloads`
too, without naming the module, so a module from another Go module exports
as hl's own do.

`spiffe` asks for SPIFFE IDs of the module's own, which the SPIRE server
registers. A module exporting them also asks for the host's
SPIRE agent (`Needs.SPIFFE`), and the reverse: `modules/standard` checks the
two agree.

- A host module exports `spiffe: workloads: <name>: <unit>`, getting
  `spiffe://<trust domain>/host/<host>/<name>`, as `logs.journal` does:

  ```cue
  #Upload: {
  	module: "logs.journal"
  	name:   "journal-upload"
  	unit:   "systemd-journal-upload.service"
  	#exports: spiffe: workloads: (name): unit
  }
  ```

- A facet exports `spiffe: units: <name>: {path, unit}` for a system unit
  of the service's own, `<service>-<unit>`, getting `spiffe://<trust
  domain>/<path>/<service>`, as restic's offsite copy does:

  ```cue
  if offsite != _|_ {
  	#exports: schema.#Exports & {spiffe: units: offsite: {path: "backup", unit: "offsite.service"}}
  }
  ```

- A host module or a workload exports `spiffe: delegated: <path>: <name>: {}`
  for what shares one unit, so that SPIRE can't tell it apart, such as the
  agents of an hl-agents fleet. Each gets `spiffe://<trust
  domain>/<path>/<name>`, which only a delegate on SPIRE's DelegatedIdentity
  API can obtain. Several hosts exporting the same path and name share the ID,
  with an entry for each host:

  ```cue
  #Fleet: {
  	module: "agents.fleet"
  	agents: [string]: #Agent
  	let fleet = agents
  	#exports: spiffe: delegated: agent: {for name, _ in fleet {(name): {}}}
  }
  ```

  A path has only lowercase letters, digits and `-`, and isn't `svc`, `host`
  or `spire`. A name has only letters, digits, `.`, `_` and `-`, and isn't `.`
  or `..`. The entry's only selector is `hl-agents:<path>:<name>`, which no
  SPIRE attestor produces, so no process gets the ID from the Workload API.

- A host module or a workload exports `spiffe: identities: <path>: <name>:
  <unit>` for a program that acts for several identities. Each gets
  `spiffe://<trust domain>/<path>/<name>`, which the unit's processes get from
  the Workload API. One unit can have several:

  ```cue
  #Fleet: {
  	module: "agents.fleet"
  	uid:    int
  	agents: [string]: #Agent
  	let fleet = agents
  	#exports: spiffe: identities: agent: {for name, _ in fleet {(name): "user@\(uid).service"}}
  }
  ```

  Paths and names follow the rules of delegated identities, and several hosts
  share an ID the same way. On one host, a path and name can have only one unit.

  **Warning:** any process in the unit can get all of its identities. A
  program whose unit has several must choose the one it wants, or it can use
  the wrong one: it names a JWT-SVID's in the request's `spiffe_id`, and picks
  an X.509-SVID by its SPIFFE ID from the list it receives.

`nas` names the lab's NAS shares a facet uses beyond the service's volumes,
by use, which `hl check` checks the lab's `nas` declares, as restic's
repository on a share does:

```cue
if repository.nfs != _|_ {
	#exports: schema.#Exports & {nas: shares: backup: repository.nfs.share}
}
```

`wireguard` makes a host module a forwarder of the lab's WireGuard
tunnels: it exports the TCP ports it forwards, each to a service by name,
and `hl.#Lab` wires both ends, reading the module's `endpoint` and
`listenPort` and setting its `address`, `peers` and `publicKey`, as
`edge.wireguard.forwarder` does:

```cue
#exports: wireguard: forwards: tcp: ports.tcp
```

`containers` lists the containers a facet adds to the service's pod, each
`<service>-<name>`, with its image and `autoUpdate`, which the lab's
dashboard lists beside the service's own (`hlet.#Spec`), as Caddy's proxy
does:

```cue
#exports: schema.#Exports & {containers: proxy: {"image": image, autoUpdate: "registry"}}
```

A facet adding a container must export it: `internal/compile` checks the
test lab's dashboard lists every container each service's bundle renders.
An implementation naming its containers from the concept's options gets
them from `facets.cue`, as ghostunnel gets `mtls`'s callers and calls.

A module never formats a SPIFFE ID itself: `spire.#ServiceID`, `#HostID`,
`#UnitID` and `#DelegatedID` do, and Go's `spire.Lab.ServiceID` and `HostID`.
A facet's field must be in `hl.#FacetFields` for its exports to be found,
which a test keeps in step with the registered facets.

## Warnings

A service's module that implements `modules.Warner` (`Warnings(h
modules.Host) ([]string, error)`) reports options that are valid but likely
a mistake, for the host it runs on, as the service warns of the volumes of
its finished pod no backup holds, and of a mesh exposing a localhost that
other features rely on. `hl check`, `hl plan` and `hl apply` print them.

## Modules from another Go module

A host module or extension can live outside hl, in a Go module of its own,
built into a custom `hl` binary. It's written as above; what changes is how
hl and the spec find it. [hl-sample-module](https://github.com/pdeslaur/hl-sample-module)
is a working template, with a host module (`motd`) and an extension
(`whoami`).

- **Its CUE is embedded.** The module embeds its `cue.mod/module.cue` and
  `.cue` files and passes them to `hl.RegisterCUE` from an `init`, so a
  spec imports its packages without a CUE registry.
- **A custom binary registers it.** A `main` package blank-imports
  `hl/modules/standard` and the module's packages, then calls `cli.Main()`.
  The built-in bastions come with `cli`, so it doesn't import them.
  To copy `hl-agent` and `hlet` to hosts, it embeds their builds with
  `hl.RegisterAgentBins`.
- **The spec adds its extensions.** In place of an edit to `facets.cue`, the
  spec passes them to `hl.#Lab`, with the fields whose options export
  (`#exports`) in `#ExtraFacetFields`:

  ```cue
  hl.#Lab & {#Extensions: sample.#Extensions, #ExtraFacetFields: sample.#FacetFields}
  ```

  A host module needs no wiring: a host lists it under `modules`.
- **A workload can add commands.** `modules.RegisterWorkload` gives a module
  `hl <command>` with `plan`, `apply`, `status` and `remove`. Its `Commands`
  adds the module's own subcommands to them.

## Testing

- Unit-test `Render` or `Extend` with `modules.NewBuilder` over an empty
  bundle, then check what it added.
- The golden tests in `internal/compile` compile the test lab
  (`testdata/lab`) into one `.txtar` snapshot per host and service under
  `internal/compile/testdata/lab/`, and compile-check every example in
  `examples/`. When a module's output changes, run
  `go test ./internal/compile -update`, then check that the diff is only
  what you meant.
- A module exporting SPIFFE IDs checks them against its `Needs` with
  `moduletest.CheckSPIFFE`, for each shape of its options, as restic's
  tests do with and without an offsite copy:

  ```go
  def := moduletest.Definition(t, ".", "#Restic")
  moduletest.CheckSPIFFE(t, def, `{"repository": "/srv", "password": {"env": "P"}}`, new(Backup))
  ```
