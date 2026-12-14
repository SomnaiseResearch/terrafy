// Command terra is a Terraform coding agent for the terminal.
package main

import (
	"os"

	"github.com/SomnaiseResearch/terra/internal/cli"
)

func main() {
	os.Exit(cli.Execute())
}
