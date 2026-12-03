// Command plugwith-vst2 is a VST2 plugin that hosts one VST2, VST3 or CLAP
// plugin. It is meant to be built as a shared library:
//
//	go build -buildmode=c-shared -o plugwith-vst2.so ./cmd/plugwith-vst2
//
// The inner plugin is selected with PLUGWITH_VST2_PLUGIN or with a sidecar
// .conf file next to the shared library. See the README for the file format.
package main

import (
	"fmt"
	"os"

	"github.com/nyarla/plugwith/runtime/vst2plugin"
)

func init() {
	// Keep the C shim and the VSTPluginMain export in the c-shared build.
	vst2plugin.Link()
}

func main() {
	fmt.Fprintln(os.Stderr, "plugwith-vst2 is a VST2 plugin; build it with:")
	fmt.Fprintln(os.Stderr, "  go build -buildmode=c-shared -o plugwith-vst2.so ./cmd/plugwith-vst2")
}
