// Command plugwith-jack-client exposes a VST2 plugin as a JACK client.
package main

import (
	"os"

	"github.com/nyarla/plugwith/runtime/jack"
)

func main() {
	os.Exit(jack.Main(os.Args[1:]))
}
