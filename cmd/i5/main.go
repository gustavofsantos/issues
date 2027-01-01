// i5 is an issue tracker for the terminal, shared by you and your agents.
package main

import (
	"os"

	"github.com/gustavofsantos/issues/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:]))
}
