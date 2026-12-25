package jack

import (
	"fmt"
	"io"

	"github.com/nyarla/plugwith/logging"
)

// portPlan describes the JACK ports that reflect a plugin's type and declared
// connectivity.
type portPlan struct {
	audioIn  int
	audioOut int
	midiIn   bool
	midiOut  bool

	// audioInSidechain marks the audio input channels that belong to an
	// auxiliary (sidechain) bus. The slice has one entry per input channel
	// and is nil when the bus type is unknown. Channels marked here are
	// registered as sidechain_in_* instead of audio_in_*.
	audioInSidechain []bool
}

// audioInPortName returns the JACK port name for one-based audio input
// channel. Channels in auxiliary input buses get their own sidechain_in_*
// names so a patchbay can tell them apart from the main inputs. The channel
// order itself is unchanged: it is the flat bus order used by the plugin.
func (p portPlan) audioInPortName(channel int) string {
	if channel >= 1 && channel <= len(p.audioInSidechain) && p.audioInSidechain[channel-1] {
		sidechain := 0
		for index := 0; index < channel; index++ {
			if p.audioInSidechain[index] {
				sidechain++
			}
		}
		return fmt.Sprintf("sidechain_in_%d", sidechain)
	}
	return fmt.Sprintf("audio_in_%d", channel)
}

// discardLogger drops every message. The runtime constructors accept a nil
// logger for embedders and tests; using a shared discard logger keeps the
// request handlers and the process callback free of nil checks.
var discardLogger = newDiscardLogger()

func newDiscardLogger() *logging.Logger {
	logger, err := logging.New(logging.Config{Level: logging.LevelDebug, Output: io.Discard})
	if err != nil {
		panic(err)
	}
	return logger
}

// orDiscardLogger returns logger, or discardLogger when it is nil.
func orDiscardLogger(logger *logging.Logger) *logging.Logger {
	if logger != nil {
		return logger
	}
	return discardLogger
}
