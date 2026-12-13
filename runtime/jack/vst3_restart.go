package jack

import vst3host "github.com/nyarla/plugwith/format/vst3"

// vst3RestartHandling is the per-flag interpretation of one
// IComponentHandler::restartComponent call. The JACK runtime uses it to avoid
// deactivating the plugin for a parameter-only change and to keep the
// IMidiMapping cache in sync.
type vst3RestartHandling struct {
	ReloadComponent    bool
	IOChanged          bool
	ParamValuesChanged bool
	LatencyChanged     bool
	ParamTitlesChanged bool
	MIDICCChanged      bool
	NoteExprChanged    bool
	IOTitlesChanged    bool
	PrefetchChanged    bool
	RoutingChanged     bool
	KeyswitchChanged   bool
	ParamIDMapChanged  bool
}

// allVST3RestartFlags is every flag the SDK defines up to
// kParamIDMappingChanged. Bits outside this mask are logged so a new SDK flag
// is not silently dropped.
const allVST3RestartFlags = vst3host.RestartReloadComponent |
	vst3host.RestartIOChanged |
	vst3host.RestartParamValuesChanged |
	vst3host.RestartLatencyChanged |
	vst3host.RestartParamTitlesChanged |
	vst3host.RestartMIDICCAssignmentChanged |
	vst3host.RestartNoteExpressionChanged |
	vst3host.RestartIOTitlesChanged |
	vst3host.RestartPrefetchableSupportChanged |
	vst3host.RestartRoutingInfoChanged |
	vst3host.RestartKeyswitchChanged |
	vst3host.RestartParamIDMappingChanged

// classifyVST3Restart splits a restartComponent flag word into the actions the
// host has to take. The flags are independent bits, so several actions can be
// requested at once.
func classifyVST3Restart(flags int32) vst3RestartHandling {
	return vst3RestartHandling{
		ReloadComponent:    flags&vst3host.RestartReloadComponent != 0,
		IOChanged:          flags&vst3host.RestartIOChanged != 0,
		ParamValuesChanged: flags&vst3host.RestartParamValuesChanged != 0,
		LatencyChanged:     flags&vst3host.RestartLatencyChanged != 0,
		ParamTitlesChanged: flags&vst3host.RestartParamTitlesChanged != 0,
		MIDICCChanged:      flags&vst3host.RestartMIDICCAssignmentChanged != 0,
		NoteExprChanged:    flags&vst3host.RestartNoteExpressionChanged != 0,
		IOTitlesChanged:    flags&vst3host.RestartIOTitlesChanged != 0,
		PrefetchChanged:    flags&vst3host.RestartPrefetchableSupportChanged != 0,
		RoutingChanged:     flags&vst3host.RestartRoutingInfoChanged != 0,
		KeyswitchChanged:   flags&vst3host.RestartKeyswitchChanged != 0,
		ParamIDMapChanged:  flags&vst3host.RestartParamIDMappingChanged != 0,
	}
}

// needsInfoRefresh reports whether the bus layout, port names or sample
// format support have to be re-read from the component. Latency and tail are
// excluded: they can be refreshed without a deactivation.
func (h vst3RestartHandling) needsInfoRefresh() bool {
	return h.ReloadComponent || h.IOChanged || h.IOTitlesChanged ||
		h.PrefetchChanged || h.RoutingChanged
}

// needsPortsRefresh reports whether the JACK port layout has to be rebuilt.
// The VST3 host cannot keep its outer layout when the component changes its
// audio buses, so these flags have to unregister and register ports.
func (h vst3RestartHandling) needsPortsRefresh() bool {
	return h.ReloadComponent || h.IOChanged || h.RoutingChanged
}

// needsParamRefresh reports whether the cached parameter or program
// descriptors are stale.
func (h vst3RestartHandling) needsParamRefresh() bool {
	return h.ReloadComponent || h.ParamValuesChanged || h.ParamTitlesChanged ||
		h.NoteExprChanged || h.KeyswitchChanged || h.ParamIDMapChanged
}
