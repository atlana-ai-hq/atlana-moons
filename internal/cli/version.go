package cli

import (
	"runtime/debug"
	"strings"
)

const devVersion = "dev"

// Version is set at build time with -ldflags "-X .../internal/cli.Version=...";
// go install doesn't set it.
var Version = devVersion

// currentVersion is what `moons --version` and `moons doctor` report.
func currentVersion() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return Version
	}
	return resolveVersion(Version, bi.Main.Version)
}

// resolveVersion prefers the stamped version, then the module version Go
// records: v0.12.1 with go install, a pseudo-version in a checkout.
func resolveVersion(stamped, module string) string {
	if stamped != devVersion || module == "" || module == "(devel)" {
		return stamped
	}
	return strings.TrimPrefix(module, "v")
}
