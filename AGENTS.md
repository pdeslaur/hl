# Working on hl

Rules for coding agents and people.

## Where things are

- `cmd/`: the binaries. `hl` is the CLI, `hl-agent` and `hlet` run on hosts, and `dashboard` ships as a container image.
- `*.cue` at the root and `schema/`: the CUE that specs import.
- `modules/` and `bastions/`: each implementation's Go code, next to its CUE definition.
- `cli/`, `bundle/` and `pod/`: hl's commands, the bundle format and a service's pod.
- `internal/`: the rest of the code, such as the spec loader, the compiler and the agent.
- `testdata/lab/` and `examples/`: the labs the tests compile.
- `docs/`: the documentation site, built with Hugo from `docs/content/`, next to `architecture.md` and `operations.md`, which it doesn't publish.

[Code layout](docs/architecture.md#code-layout) lists the folders one by one.

## Build

You need Go, at the version in `go.mod`. To run the checks, you also need git, a C compiler for cgo and the race detector, and OpenSSL's headers (`openssl-dev` on Wolfi and Alpine, `libssl-dev` on Debian and Ubuntu) for the TPM simulator that the `internal/devid` tests compile.

```bash
go generate ./internal/agentbin    # builds the hl-agent and hlet binaries that hl embeds
go install ./cmd/hl
```

Git ignores the generated binaries. Without them hl still compiles, but fails when it needs one. Generate them again after changing the code of `hl-agent` or `hlet`.

## Checks

CI runs these on every pull request. Run them before you push, after `go generate ./internal/agentbin`:

```bash
go test -race ./...
go vet ./...
GOOS=windows CGO_ENABLED=0 go vet ./internal/transport                  # compiles the Windows-only tests
go mod tidy -diff
gofmt -l .                                                              # must print nothing
go run golang.org/x/tools/gopls@v0.24.0 check $(git ls-files '*.go')    # must print nothing
go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...
go run golang.org/x/tools/go/analysis/passes/modernize/cmd/modernize@v0.52.0 ./...
go run golang.org/x/vuln/cmd/govulncheck@v1.9.0 ./...
```

`gofmt -l` and `gopls check` exit zero even when they find a problem, so read their output.

[`.chainguard/ci/go.yaml`](.chainguard/ci/go.yaml) is the source for the checks and the tool versions. When you change it, update this list too. Of the workflows in `.github/workflows/`, only `docs.yaml` runs on pull requests, and the others only publish.

If you changed the site in `docs/`, also build it, with the Hugo version in [`docs.yaml`](.github/workflows/docs.yaml):

```bash
cd docs
hugo --gc --minify    # fails on a broken relref
hugo server           # previews the site at http://localhost:1313/hl/
```

## Conventions

- **Options match in Go and CUE.** When you change a module's or bastion's options, change both its Go struct and its CUE definition. The tests in `modules/standard` and `bastions` compare them. [Writing a module](modules/README.md) covers the rest.
- **Golden snapshots.** When a change alters what hl renders, run `go test ./internal/compile -update`, then check that the diff in `internal/compile/testdata/lab/` is only what you meant.
- **Tests use Go's `testing` package**, with no assertion library. They need no remote hosts and no 1Password access. [Testing](docs/operations.md#testing) says what each package covers.
- **Commits and pull request titles** follow [Conventional Commits](https://www.conventionalcommits.org). release-please writes `CHANGELOG.md` from them, so don't edit it.
