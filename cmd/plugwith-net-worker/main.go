// Command plugwith-net-worker runs one network PoC plugin worker process.
package main

import (
	"os"

	"github.com/nyarla/plugwith/runtime/network-worker"
)

func main() {
	os.Exit(networkworker.Main(os.Args[1:]))
}
