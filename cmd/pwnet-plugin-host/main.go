// Command pwnet-plugin-host runs one network PoC plugin host process.
package main

import (
	"os"

	"github.com/nyarla/plugwith/runtime/pwnet-plugin-host"
)

func main() {
	os.Exit(pwnetpluginhost.Main(os.Args[1:]))
}
