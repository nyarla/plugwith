// Command pwnet-jack runs the pwnet JACK bridge client.
package main

import (
	"os"

	"github.com/nyarla/plugwith/runtime/pwnet-jack"
)

func main() {
	os.Exit(pwnetjack.Main(os.Args[1:]))
}
