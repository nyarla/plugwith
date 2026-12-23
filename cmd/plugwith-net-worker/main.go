// Command plugwith-net-worker runs one network PoC plugin worker process.
package main

import (
	"os"

	"github.com/nyarla/plugwith/network/worker"
)

func main() {
	os.Exit(worker.RunCLI(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
