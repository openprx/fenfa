package main

import (
	"os"

	"github.com/openprx/fenfa/internal/cli"
)

var (
	version = "dev"
	commit  = "none"
)

func main() {
	os.Exit(cli.Execute(version, commit))
}
