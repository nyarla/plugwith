//go:build !linux

package jack

import jacklib "github.com/xthexder/go-jack"

// The transport and port-latency helpers need JACK's C API, which this
// repository currently integrates on Linux only. The runtimes still process
// audio on other platforms; they simply do not receive JACK transport.
func queryJACKTransport(*jacklib.Client) (jackTransport, bool) {
	return jackTransport{}, false
}

func setJACKPortLatency(*jacklib.Port, uint32) {}
