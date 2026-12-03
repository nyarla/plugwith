package vst2plugin

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

var stateMagic = [8]byte{'P', 'W', 'V', '2', 'S', 'T', 'A', 0}

const (
	stateVersion        uint16 = 1
	stateFlagInnerChunk uint16 = 1 << 0
	maxStateString             = 1 << 20
	maxStateChunk              = 64 << 20
	maxStateParams             = 1 << 16
)

type stateParam struct {
	ID    uint32
	Index uint32
	Value float32
}

// wrapperState is the VST2 chunk the wrapper gives to its host. It records
// how to find the inner plugin, the inner plugin state when the format
// exposes one, and the normalized parameter values as a fallback for VST3 and
// CLAP.
type wrapperState struct {
	Config     config
	InnerChunk []byte
	HasInner   bool
	Params     []stateParam
}

func encodeWrapperState(state wrapperState) []byte {
	var buf bytes.Buffer
	buf.Write(stateMagic[:])
	_ = binary.Write(&buf, binary.LittleEndian, stateVersion)
	flags := uint16(0)
	if state.HasInner {
		flags |= stateFlagInnerChunk
	}
	_ = binary.Write(&buf, binary.LittleEndian, flags)
	writeStateString(&buf, state.Config.Plugin)
	writeStateString(&buf, state.Config.PluginID)
	writeStateString(&buf, state.Config.Name)
	writeStateString(&buf, state.Config.Vendor)
	writeStateString(&buf, state.Config.Product)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(state.InnerChunk)))
	buf.Write(state.InnerChunk)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(state.Params)))
	for _, param := range state.Params {
		_ = binary.Write(&buf, binary.LittleEndian, param.ID)
		_ = binary.Write(&buf, binary.LittleEndian, param.Index)
		_ = binary.Write(&buf, binary.LittleEndian, param.Value)
	}
	return buf.Bytes()
}

func decodeWrapperState(data []byte) (wrapperState, error) {
	var state wrapperState
	if len(data) < len(stateMagic)+4 {
		return state, errors.New("state is too short")
	}
	if !bytes.Equal(data[:len(stateMagic)], stateMagic[:]) {
		return state, errors.New("state magic does not match")
	}
	reader := bytes.NewReader(data[len(stateMagic):])
	var version uint16
	if err := binary.Read(reader, binary.LittleEndian, &version); err != nil {
		return state, err
	}
	if version != stateVersion {
		return state, fmt.Errorf("unsupported state version %d", version)
	}
	var flags uint16
	if err := binary.Read(reader, binary.LittleEndian, &flags); err != nil {
		return state, err
	}
	state.HasInner = flags&stateFlagInnerChunk != 0

	var err error
	if state.Config.Plugin, err = readStateString(reader); err != nil {
		return state, err
	}
	if state.Config.PluginID, err = readStateString(reader); err != nil {
		return state, err
	}
	if state.Config.Name, err = readStateString(reader); err != nil {
		return state, err
	}
	if state.Config.Vendor, err = readStateString(reader); err != nil {
		return state, err
	}
	if state.Config.Product, err = readStateString(reader); err != nil {
		return state, err
	}

	var chunkLength uint32
	if err := binary.Read(reader, binary.LittleEndian, &chunkLength); err != nil {
		return state, err
	}
	if chunkLength > maxStateChunk {
		return state, fmt.Errorf("inner state is too large (%d bytes)", chunkLength)
	}
	state.InnerChunk = make([]byte, int(chunkLength))
	if _, err := io.ReadFull(reader, state.InnerChunk); err != nil {
		return state, err
	}

	var paramCount uint32
	if err := binary.Read(reader, binary.LittleEndian, &paramCount); err != nil {
		return state, err
	}
	if paramCount > maxStateParams {
		return state, fmt.Errorf("too many parameters in state (%d)", paramCount)
	}
	state.Params = make([]stateParam, 0, int(paramCount))
	for i := uint32(0); i < paramCount; i++ {
		var param stateParam
		if err := binary.Read(reader, binary.LittleEndian, &param.ID); err != nil {
			return state, err
		}
		if err := binary.Read(reader, binary.LittleEndian, &param.Index); err != nil {
			return state, err
		}
		if err := binary.Read(reader, binary.LittleEndian, &param.Value); err != nil {
			return state, err
		}
		state.Params = append(state.Params, param)
	}
	if reader.Len() != 0 {
		return state, errors.New("trailing bytes in state")
	}
	return state, nil
}

func writeStateString(buf *bytes.Buffer, value string) {
	if len(value) > maxStateString {
		value = value[:maxStateString]
	}
	_ = binary.Write(buf, binary.LittleEndian, uint32(len(value)))
	buf.WriteString(value)
}

func readStateString(reader *bytes.Reader) (string, error) {
	var length uint32
	if err := binary.Read(reader, binary.LittleEndian, &length); err != nil {
		return "", err
	}
	if length > maxStateString {
		return "", fmt.Errorf("state string is too large (%d bytes)", length)
	}
	buf := make([]byte, int(length))
	if _, err := io.ReadFull(reader, buf); err != nil {
		return "", err
	}
	return string(buf), nil
}
