// Command plugwith is a standalone VST2 and CLAP plugin host.
package main

import (
	"os"

	"github.com/nyarla/plugwith/runtime/standalone"
)

func main() {
	os.Exit(standalone.Main(os.Args[1:]))
}
