// Command plugwith-net-central runs the network PoC central node.
package main

import (
	"os"

	"github.com/nyarla/plugwith/runtime/network-central"
)

func main() {
	os.Exit(networkcentral.Main(os.Args[1:]))
}
