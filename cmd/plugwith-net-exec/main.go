// Command plugwith-net-exec runs the network PoC execution-node supervisor.
package main

import (
	"os"

	"github.com/nyarla/plugwith/runtime/network-exec"
)

func main() {
	os.Exit(networkexec.Main(os.Args[1:]))
}
