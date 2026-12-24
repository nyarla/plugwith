// Command pwnet-daemon runs the network PoC daemon.
package main

import (
	"os"

	"github.com/nyarla/plugwith/runtime/pwnet-daemon"
)

func main() {
	os.Exit(pwnetdaemon.Main(os.Args[1:]))
}
