// Command terra is a Terraform coding agent for the terminal.
package main

import (
	"os"

	"github.com/SomnaiseResearch/terrafy/internal/cli"
	"github.com/SomnaiseResearch/terrafy/internal/guard"
)

func main() {
	// A shim for terraform, tofu or terragrunt in a shell command: check
	// the call with the session, then run the real binary.
	if len(os.Args) > 2 && os.Args[1] == guard.Arg {
		os.Exit(guard.Run(os.Args[2], os.Args[3:]))
	}
	os.Exit(cli.Execute())
}
