// Command pwnet-agent runs the network PoC agent.
package main

import (
	"os"

	"github.com/nyarla/plugwith/runtime/pwnet-agent"
)

func main() {
	os.Exit(pwnetagent.Main(os.Args[1:]))
}
