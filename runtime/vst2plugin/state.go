package vst2plugin

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"

	"github.com/nyarla/plugwith/runtime/pluginhost"
)

var stateMagic = [8]byte{'P', 'W', 'V', '2', 'S', 'T', 'A', 0}

const (
	// stateVersionLegacy is the original fixed-layout state format. It is
	// still accepted so projects saved by an older wrapper keep loading.
	stateVersionLegacy uint16 = 1
	// stateVersion is the length-prefixed field format with a checksum.
	stateVersion uint16 = 2
	// stateFlagInnerChunk is only meaningful for stateVersionLegacy. The
	// current format derives HasInner from the chunk length instead (X-16).
	stateFlagInnerChunk uint16 = 1 << 0

	stateHeaderSize = len(stateMagic) + 2 + 2 + 4 + 4
	maxStateString  = 1 << 20
	maxStateChunk   = 64 << 20
	maxStateParams  = 1 << 16
	// maxStatePayload leaves room for the parameter fallback and the display
	// metadata around the maximum inner chunk.
	maxStatePayload = maxStateChunk + (16 << 20)
)

// stateVersion 2 fields. Unknown fields are skipped by their length so a
// newer wrapper can add fields without making the state unreadable here.
const (
	stateFieldPlugin uint16 = iota + 1
	stateFieldPluginID
	stateFieldName
	stateFieldVendor
	stateFieldProduct
	stateFieldInnerChunk
	stateFieldParams
)

const stateParamRecord uint16 = 1

const (
	stateParamFieldID uint16 = iota + 1
	stateParamFieldIndex
	stateParamFieldValue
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
//
// HasInner reports whether InnerChunk is present. It is derived from the
// chunk length on decode so it can not claim an inner state that is not
// actually stored (X-16).
type wrapperState struct {
	Config     config
	InnerChunk []byte
	HasInner   bool
	Params     []stateParam
}

func encodeWrapperState(state wrapperState) []byte {
	payload := encodeStatePayload(state)
	var buf bytes.Buffer
	buf.Grow(stateHeaderSize + len(payload))
	buf.Write(stateMagic[:])
	_ = binary.Write(&buf, binary.LittleEndian, stateVersion)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0)) // reserved flags
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(payload)))
	_ = binary.Write(&buf, binary.LittleEndian, crc32.ChecksumIEEE(payload))
	buf.Write(payload)
	return buf.Bytes()
}

func encodeStatePayload(state wrapperState) []byte {
	var payload bytes.Buffer
	writeStateStringField(&payload, stateFieldPlugin, state.Config.Plugin)
	writeStateStringField(&payload, stateFieldPluginID, state.Config.PluginID)
	writeStateStringField(&payload, stateFieldName, state.Config.Name)
	writeStateStringField(&payload, stateFieldVendor, state.Config.Vendor)
	writeStateStringField(&payload, stateFieldProduct, state.Config.Product)
	writeStateField(&payload, stateFieldInnerChunk, state.InnerChunk)

	var params bytes.Buffer
	for _, param := range state.Params {
		var record bytes.Buffer
		writeStateUint32Field(&record, stateParamFieldID, param.ID)
		writeStateUint32Field(&record, stateParamFieldIndex, param.Index)
		writeStateUint32Field(&record, stateParamFieldValue, math.Float32bits(param.Value))
		writeStateField(&params, stateParamRecord, record.Bytes())
	}
	writeStateField(&payload, stateFieldParams, params.Bytes())
	return payload.Bytes()
}

func decodeWrapperState(data []byte) (wrapperState, error) {
	if len(data) < len(stateMagic)+2 {
		return wrapperState{}, errors.New("state is too short")
	}
	if !bytes.Equal(data[:len(stateMagic)], stateMagic[:]) {
		return wrapperState{}, errors.New("state magic does not match")
	}
	version := binary.LittleEndian.Uint16(data[len(stateMagic):])
	switch version {
	case stateVersionLegacy:
		return decodeWrapperStateLegacy(data)
	case stateVersion:
		return decodeWrapperStateV2(data)
	default:
		return wrapperState{}, fmt.Errorf("unsupported state version %d", version)
	}
}

// decodeWrapperStateLegacy reads a state written by the original fixed-layout
// encoder. It has no checksum and no way to skip unknown fields, so it is only
// kept for projects saved before the current format.
func decodeWrapperStateLegacy(data []byte) (wrapperState, error) {
	var state wrapperState
	reader := bytes.NewReader(data[len(stateMagic)+2:])
	var flags uint16
	if err := binary.Read(reader, binary.LittleEndian, &flags); err != nil {
		return state, err
	}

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
	state.HasInner = len(state.InnerChunk) > 0
	return state, nil
}

func decodeWrapperStateV2(data []byte) (wrapperState, error) {
	var state wrapperState
	if len(data) < stateHeaderSize {
		return state, errors.New("state is too short")
	}
	payloadLength := binary.LittleEndian.Uint32(data[len(stateMagic)+4:])
	checksum := binary.LittleEndian.Uint32(data[len(stateMagic)+8:])
	if payloadLength > maxStatePayload {
		return state, fmt.Errorf("state payload is too large (%d bytes)", payloadLength)
	}
	if uint64(stateHeaderSize)+uint64(payloadLength) != uint64(len(data)) {
		return state, errors.New("state length does not match")
	}
	payload := data[stateHeaderSize:]
	if crc32.ChecksumIEEE(payload) != checksum {
		return state, errors.New("state checksum does not match")
	}

	reader := bytes.NewReader(payload)
	for reader.Len() > 0 {
		field, value, err := readStateField(reader)
		if err != nil {
			return state, err
		}
		switch field {
		case stateFieldPlugin:
			if len(value) > maxStateString {
				return state, fmt.Errorf("state string is too large (%d bytes)", len(value))
			}
			state.Config.Plugin = string(value)
		case stateFieldPluginID:
			if len(value) > maxStateString {
				return state, fmt.Errorf("state string is too large (%d bytes)", len(value))
			}
			state.Config.PluginID = string(value)
		case stateFieldName:
			if len(value) > maxStateString {
				return state, fmt.Errorf("state string is too large (%d bytes)", len(value))
			}
			state.Config.Name = string(value)
		case stateFieldVendor:
			if len(value) > maxStateString {
				return state, fmt.Errorf("state string is too large (%d bytes)", len(value))
			}
			state.Config.Vendor = string(value)
		case stateFieldProduct:
			if len(value) > maxStateString {
				return state, fmt.Errorf("state string is too large (%d bytes)", len(value))
			}
			state.Config.Product = string(value)
		case stateFieldInnerChunk:
			if len(value) > maxStateChunk {
				return state, fmt.Errorf("inner state is too large (%d bytes)", len(value))
			}
			state.InnerChunk = value
		case stateFieldParams:
			params, err := decodeStateParams(value)
			if err != nil {
				return state, err
			}
			state.Params = params
		default:
			// Unknown fields are skipped by readStateField. This is what
			// makes the format forward compatible (X-16).
		}
	}
	state.HasInner = len(state.InnerChunk) > 0
	return state, nil
}

func decodeStateParams(data []byte) ([]stateParam, error) {
	reader := bytes.NewReader(data)
	params := make([]stateParam, 0)
	for reader.Len() > 0 {
		recordType, record, err := readStateField(reader)
		if err != nil {
			return nil, err
		}
		if recordType != stateParamRecord {
			continue
		}
		if len(params) >= maxStateParams {
			return nil, fmt.Errorf("too many parameters in state (%d)", len(params)+1)
		}
		var param stateParam
		recordReader := bytes.NewReader(record)
		for recordReader.Len() > 0 {
			field, value, err := readStateField(recordReader)
			if err != nil {
				return nil, err
			}
			switch field {
			case stateParamFieldID:
				if len(value) != 4 {
					return nil, errors.New("invalid parameter id field")
				}
				param.ID = binary.LittleEndian.Uint32(value)
			case stateParamFieldIndex:
				if len(value) != 4 {
					return nil, errors.New("invalid parameter index field")
				}
				param.Index = binary.LittleEndian.Uint32(value)
			case stateParamFieldValue:
				if len(value) != 4 {
					return nil, errors.New("invalid parameter value field")
				}
				param.Value = math.Float32frombits(binary.LittleEndian.Uint32(value))
			}
		}
		params = append(params, param)
	}
	return params, nil
}

// restoreStateParams applies the parameter fallback to host. Stable IDs win
// over indexes: VST3 and CLAP parameters keep their ID across releases while
// an index can point at a different parameter (X-15). VST2 parameters report
// ID 0 and are restored by index, as the format requires.
func restoreStateParams(host pluginhost.Hosted, params []stateParam) {
	if host == nil || len(params) == 0 {
		return
	}
	count := host.NumParams()
	if count <= 0 {
		return
	}
	var indexes map[uint32]int
	var indexesBuilt bool
	for _, param := range params {
		if param.ID != 0 {
			if !indexesBuilt {
				indexes = parameterIndexesByID(host, count)
				indexesBuilt = true
			}
			if index, ok := indexes[param.ID]; ok {
				host.SetParamValue(index, param.Value)
				continue
			}
		}
		if uint64(param.Index) < uint64(count) {
			host.SetParamValue(int(param.Index), param.Value)
		}
	}
}

// parameterIndexesByID maps stable parameter IDs to indexes. A missing or
// duplicate ID means the format can not identify parameters stably, so the
// whole parameter list falls back to the index space, matching the wrapper's
// outer ParamID mapping (X-15 / V3-12).
func parameterIndexesByID(host pluginhost.Hosted, count int) map[uint32]int {
	indexes := make(map[uint32]int, count)
	for index := 0; index < count; index++ {
		id := host.ParamInfo(index).ID
		if id == 0 {
			return nil
		}
		if _, exists := indexes[id]; exists {
			return nil
		}
		indexes[id] = index
	}
	return indexes
}

func writeStateStringField(buf *bytes.Buffer, field uint16, value string) {
	if len(value) > maxStateString {
		value = value[:maxStateString]
	}
	writeStateField(buf, field, []byte(value))
}

func writeStateField(buf *bytes.Buffer, field uint16, value []byte) {
	_ = binary.Write(buf, binary.LittleEndian, field)
	_ = binary.Write(buf, binary.LittleEndian, uint16(0)) // reserved
	_ = binary.Write(buf, binary.LittleEndian, uint32(len(value)))
	buf.Write(value)
}

func writeStateUint32Field(buf *bytes.Buffer, field uint16, value uint32) {
	var raw [4]byte
	binary.LittleEndian.PutUint32(raw[:], value)
	writeStateField(buf, field, raw[:])
}

func readStateField(reader *bytes.Reader) (uint16, []byte, error) {
	var header [8]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return 0, nil, err
	}
	field := binary.LittleEndian.Uint16(header[0:])
	length := binary.LittleEndian.Uint32(header[4:])
	if uint64(length) > uint64(reader.Len()) {
		return 0, nil, errors.New("state field is truncated")
	}
	value := make([]byte, int(length))
	if _, err := io.ReadFull(reader, value); err != nil {
		return 0, nil, err
	}
	return field, value, nil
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
