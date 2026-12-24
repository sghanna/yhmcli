// Command yhmcli provides a terminal interface to Yahoo Mail.
package main

import (
	"os"

	"github.com/sghanna/yhmcli/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
