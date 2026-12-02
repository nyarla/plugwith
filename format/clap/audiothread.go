package clap

/*
#include "shim.h"
*/
import "C"

// EnterAudioThread marks the calling OS thread as the plugin's audio thread
// until the returned function is called. It is used by the JACK process
// callback so that start_processing, stop_processing and process all see the
// same thread through clap.thread-check.
func (i *Instance) EnterAudioThread() func() {
	previous := int(C.pw_audio_thread_enter())
	return func() {
		C.pw_audio_thread_leave(C.int(previous))
	}
}
