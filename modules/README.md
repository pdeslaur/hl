# Writing a module

A module is a Go package under `modules/` that renders part of a host's
bundle: the files, units, users, directories, secrets and packages the agent
applies on the host. Its options are a CUE definition next to its Go code.

There are two kinds of module:

| Kind | What it is | How the spec sets it | Go interface |
|------|------------|----------------------|--------------|
| **Host module** | Something the host itself runs, such as chrony or sshd | An instance under a host's `modules`, with `module: "<id>"` | `modules.Module` |
| **Facet** | A feature of one service, such as HTTPS or backups | A top-level field of a service, such as `https:` | `modules.Facet` |

`service` is itself a host module, and it renders its facets.

## The package

A module's package holds:

- `<name>.go`: the options struct and its methods.
- `<name>.cue`: the options' CUE definition, in a CUE package named like the
  Go package.
- `*.tmpl`: optional templates for the files it writes, embedded with
  `//go:embed *.tmpl` and parsed with `modules.Templates`. A template that
  uses a missing key fails.
- `<name>_test.go`: its tests.

## Options

The CUE definition is the schema: types, defaults, constraints and comments
for the people writing specs. The Go struct mirrors it field by field with
`json` tags, and holds the values after CUE has checked them and filled in
defaults.

- hl decodes options strictly: an option Go doesn't know is an error.
- `TestOptionsMatch` (host modules) and `TestFacetOptionsMatch` (facets) in
  `modules/registry` compare each Go struct with its CUE definition in both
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

1. Write the package. Its CUE definition sets `module: "<id>"`.
2. Add `"<id>": func() modules.Module { return new(pkg.Type) }` to
   `registry.Modules`.

See `modules/chrony` for a small example.

## Facets

A facet is a feature of a service. It implements `modules.Facet`:

```go
Extend(s modules.Service, p *pod.Pod, b *modules.Builder) error
```

- `s` is what the facet knows about its service: its name, UID, host, owner,
  home and `~/.config`, its pod unit, its network namespace, whether it uses
  SPIFFE, its cloudflare-sts broker, and its other facets.
- `p` is the service's pod. `p.Add` adds a container (`*pod.Container`, the
  quadlet keys hl sets), `p.Volume` adds a named volume, and `p.Container`
  finds a container by name. hl renders the pod into quadlet units after
  every facet has run.
- `b` adds anything else, such as config files and secrets. Units a facet
  adds come after the service's own.

To add one:

1. Register it in the package's `init`, under `service.<field>`:

   ```go
   func init() {
       modules.Register("service.tunnel", func() any { return new(Tunnel) })
   }
   ```

2. Add the field to `#Service` in `facets.cue`, typed by the package's
   definition: `tunnel?: cloudflared.#Tunnel`. If the field has the same name
   as the package, import the package under another name, because the field
   would hide the import.
3. Blank-import the package in `modules/registry`.

`TestFacets` checks that `#Service` has a field for each registered facet,
and no others.

See `modules/cloudflared` for an example.

### Optional interfaces

A facet can also implement any of these:

| Interface | Method | Effect |
|-----------|--------|--------|
| `Finisher` | `Finish(s, p, b)` | Runs after every facet's `Extend`, to read the whole pod, as backups read its volumes |
| `Requester` | `Needs() Needs` | Asks the host for a capability, such as restic; hl renders the host modules that provide it |
| `Backer` | `Unbacked(volumes)` | Decides which named volumes the backups leave out; without one, hl warns about every named volume |
| `Proxy` | `Ports()`, `Hostnames()` | Serves the service over HTTPS |
| `Front` | `ClientIPHeader()` | Sits in front of the proxy, such as a tunnel, and passes the client's address in that header |

### Facets working together

Facets don't import one another. A facet finds another by what it does,
with `modules.Find[T](s.Facets)`:

```go
if proxy, ok := modules.Find[modules.Proxy](s.Facets); ok {
    domains = proxy.Hostnames()
}
```

Here the tunnel routes to whatever serves HTTPS, without knowing it is
Caddy. A facet that works with another should also work, or fail with a
clear error, when the other is missing.

Rules between fields go in CUE, in `facets.cue`, such as "a tunnel with an
`id` implies `spiffe`". Values one facet computes for another go through a Go
interface, such as `Proxy`.

## Host capabilities

A module that needs something from its host, such as podman or restic,
implements `Requester`. It asks in hl's terms (`modules.Needs`), not by
naming a host module. hl merges every request on the host and renders the
host modules that provide them for the host's platform.

## Warnings

A host module that implements `Warner` (`Warnings() []string`) reports
options that are valid but likely a mistake. `hl check` and `hl plan` print
them.

## Testing

- Unit-test `Render` or `Extend` with `modules.NewBuilder` over an empty
  bundle, then check what it added.
- The golden tests in `internal/compile` compile the test lab
  (`testdata/lab`) and the examples, and compare every bundle with the files
  under `internal/compile/testdata`. When a module's output changes, run
  `go test ./internal/compile -update`, then check that the diff is only
  what you meant.
