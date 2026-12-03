// Command playship manages Android apps on Google Play.
package main

import (
	"os"
	"runtime/debug"

	"github.com/dtkachuk28/Google-Play-Console-CLI/internal/cli"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	os.Exit(cli.Execute(resolveVersion()))
}

// resolveVersion falls back to the module version, so binaries built with
// "go install ...@v1.2.3" report it without ldflags.
func resolveVersion() string {
	if version != "dev" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return version
}
