// Command plugwith-net-client runs the network PoC client control sequence.
package main

import (
	"os"

	"github.com/nyarla/plugwith/runtime/network-client"
)

func main() {
	os.Exit(networkclient.Main(os.Args[1:]))
}
