package clap

/*
#include "shim.h"
*/
import "C"

// FireTimers runs the plugin timers that are due. It must be called from the
// plugin's main thread. On Linux, clap-juce-extensions dispatches JUCE's
// message queue from on_timer, and DPF/DGL drives its GUI idle loop the same
// way, so skipping this leaves their windows black and unresponsive.
func (i *Instance) FireTimers() {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.host == nil || i.closed {
		return
	}

	var ids [C.PW_MAX_HOST_TIMERS]C.uint32_t
	count := int(C.pw_host_take_due_timers(i.host, &ids[0], C.int(len(ids))))
	for n := 0; n < count; n++ {
		C.pw_plugin_on_timer(i.plugin, ids[n])
	}
}
