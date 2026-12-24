// Command pwnetctl runs the network PoC control client sequence.
package main

import (
	"os"

	"github.com/nyarla/plugwith/runtime/pwnetctl"
)

func main() {
	os.Exit(pwnetctl.Main(os.Args[1:]))
}
