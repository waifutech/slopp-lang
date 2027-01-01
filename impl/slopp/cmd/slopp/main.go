// Command slopp runs Slopp scripts, the REPL and the acceptance tests.
//
// Build a profile with: go build -ldflags "-X main.profile=shell" ./cmd/slopp
package main

import (
	"os"

	"github.com/waifutech/slopp-lang/impl/slopp"
)

// profile is the build's capability profile: none, safe, sandbox or shell.
var profile = "safe"

func main() {
	os.Exit(slopp.Main(profile, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
