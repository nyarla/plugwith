package vst3plugin

import (
	"bytes"

	"github.com/nyarla/plugwith/internal/wrapperstate"
	"github.com/nyarla/plugwith/runtime/pluginhost"
)

var stateMagic = wrapperstate.VST3Magic

const (
	stateVersionLegacy  = wrapperstate.VersionLegacy
	stateVersion        = wrapperstate.Version
	stateFlagInnerChunk = wrapperstate.FlagInnerChunk

	stateHeaderSize = wrapperstate.HeaderSize
	maxStateChunk   = wrapperstate.MaxChunk
	maxStateParams  = wrapperstate.MaxParams
	maxStatePayload = wrapperstate.MaxPayload
)

const (
	stateFieldParams = wrapperstate.FieldParams
)

const stateParamRecord = wrapperstate.ParamRecord

const stateParamFieldID = wrapperstate.ParamFieldID

type stateParam = wrapperstate.Param

// wrapperState is the wrapper chunk given to the host. The shared encoder and
// decoder live in internal/wrapperstate (X-10).
type wrapperState = wrapperstate.State

func encodeWrapperState(state wrapperState) []byte {
	return wrapperstate.VST3.Encode(state)
}

func encodeStatePayload(state wrapperState) []byte {
	return wrapperstate.VST3.EncodePayload(state)
}

func decodeWrapperState(data []byte) (wrapperState, error) {
	return wrapperstate.VST3.Decode(data)
}

// restoreStateParams applies the parameter fallback to host.
func restoreStateParams(host pluginhost.Hosted, params []stateParam) {
	pluginhost.RestoreWrapperParams(host, params)
}

func writeStateField(buf *bytes.Buffer, field uint16, value []byte) {
	wrapperstate.WriteField(buf, field, value)
}
