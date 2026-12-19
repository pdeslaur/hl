package cli

import "runtime/debug"

// hlModule is the module path of hl, which custom hl binaries depend on.
const hlModule = "github.com/pdeslaur/hl"

// version is hl's version, which release builds set with
// -ldflags=-X=github.com/pdeslaur/hl/cli.version=v1.2.3.
var version string

// Version returns hl's version: the one release builds set, else the one Go
// recorded, from the checkout's tag for hl itself or from go.mod for custom
// hl binaries, which depend on it.
func Version() string {
	if version != "" {
		return version
	}
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	return buildVersion(bi)
}

// buildVersion returns hl's version as bi records it.
func buildVersion(bi *debug.BuildInfo) string {
	if bi.Main.Path == hlModule {
		return bi.Main.Version
	}
	for _, d := range bi.Deps {
		if d.Path != hlModule {
			continue
		}
		if d.Replace != nil {
			d = d.Replace
		}
		return d.Version + " (in " + bi.Main.Path + ")"
	}
	return "unknown"
}
