// Command plugwith-vst3 is a VST3 plugin that hosts one VST2, VST3 or CLAP
// plugin. It is meant to be built as a shared library:
//
//	go build -buildmode=c-shared -o plugwith-vst3.so ./cmd/plugwith-vst3
//
// The inner plugin is selected with PLUGWITH_VST3_PLUGIN or with a sidecar
// .conf file next to the shared library. See the README for the file format.
package main

import (
	"fmt"
	"os"

	"github.com/nyarla/plugwith/runtime/vst3plugin"
)

func init() {
	// Keep the C++ shim and the GetPluginFactory export in the c-shared
	// build.
	vst3plugin.Link()
}

func main() {
	fmt.Fprintln(os.Stderr, "plugwith-vst3 is a VST3 plugin; build it with:")
	fmt.Fprintln(os.Stderr, "  go build -buildmode=c-shared -o plugwith-vst3.so ./cmd/plugwith-vst3")
}
