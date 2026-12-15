// Package wrapperstate encodes the VST2 and VST3 wrapper state chunks. The two
// formats share the same length-prefixed, checksummed format and differ only
// in their magic and label.
package wrapperstate

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"

	"github.com/nyarla/plugwith/internal/wrapperconfig"
)

// Magic prefixes and codecs for the supported wrapper formats.
var (
	VST2Magic = [8]byte{'P', 'W', 'V', '2', 'S', 'T', 'A', 0}
	VST3Magic = [8]byte{'P', 'W', 'V', '3', 'S', 'T', 'A', 0}
	VST2      = Codec{Magic: VST2Magic, Label: "VST2"}
	VST3      = Codec{Magic: VST3Magic, Label: "VST3"}
)

const (
	// VersionLegacy is the original fixed-layout state format. It is still
	// accepted so projects saved by an older wrapper keep loading.
	VersionLegacy uint16 = 1
	// Version is the length-prefixed field format with a checksum.
	Version uint16 = 2
	// FlagInnerChunk is only meaningful for VersionLegacy. The current
	// format derives HasInner from the chunk length instead (X-16).
	FlagInnerChunk uint16 = 1 << 0

	// HeaderSize is magic + version + flags + payload length + checksum.
	HeaderSize = 8 + 2 + 2 + 4 + 4

	MaxString  = 1 << 20
	MaxChunk   = 64 << 20
	MaxParams  = 1 << 16
	MaxPayload = MaxChunk + (16 << 20)
)

// Version 2 fields. Unknown fields are skipped by their length so a newer
// wrapper can add fields without making the state unreadable here.
const (
	FieldPlugin uint16 = iota + 1
	FieldPluginID
	FieldName
	FieldVendor
	FieldProduct
	FieldInnerChunk
	FieldParams
)

const ParamRecord uint16 = 1

const (
	ParamFieldID uint16 = iota + 1
	ParamFieldIndex
	ParamFieldValue
)

// Param is one normalized parameter value stored as a fallback in the state.
type Param struct {
	ID    uint32
	Index uint32
	Value float32
}

// State records how to find the inner plugin, its complete state when the
// format exposes one, and normalized parameter values as a fallback.
//
// HasInner reports whether InnerChunk is present. It is derived from the chunk
// length on decode so it can not claim an inner state that is not stored.
type State struct {
	Config     wrapperconfig.Config
	InnerChunk []byte
	HasInner   bool
	Params     []Param
}

// Codec encodes and decodes one wrapper state format.
type Codec struct {
	Magic [8]byte
	Label string
}

// Encode serializes state with a version 2 envelope and CRC32 checksum.
func (c Codec) Encode(state State) []byte {
	payload := c.EncodePayload(state)
	var buf bytes.Buffer
	buf.Grow(HeaderSize + len(payload))
	buf.Write(c.Magic[:])
	_ = binary.Write(&buf, binary.LittleEndian, Version)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0)) // reserved flags
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(payload)))
	_ = binary.Write(&buf, binary.LittleEndian, crc32.ChecksumIEEE(payload))
	buf.Write(payload)
	return buf.Bytes()
}

// EncodePayload serializes the version 2 TLV payload without the header.
func (c Codec) EncodePayload(state State) []byte {
	var payload bytes.Buffer
	WriteStringField(&payload, FieldPlugin, state.Config.Plugin)
	WriteStringField(&payload, FieldPluginID, state.Config.PluginID)
	WriteStringField(&payload, FieldName, state.Config.Name)
	WriteStringField(&payload, FieldVendor, state.Config.Vendor)
	WriteStringField(&payload, FieldProduct, state.Config.Product)
	WriteField(&payload, FieldInnerChunk, state.InnerChunk)

	var params bytes.Buffer
	for _, param := range state.Params {
		var record bytes.Buffer
		WriteUint32Field(&record, ParamFieldID, param.ID)
		WriteUint32Field(&record, ParamFieldIndex, param.Index)
		WriteUint32Field(&record, ParamFieldValue, math.Float32bits(param.Value))
		WriteField(&params, ParamRecord, record.Bytes())
	}
	WriteField(&payload, FieldParams, params.Bytes())
	return payload.Bytes()
}

// Decode parses a wrapper state. Both the legacy fixed layout and the current
// length-prefixed format are accepted.
func (c Codec) Decode(data []byte) (State, error) {
	if len(data) < len(c.Magic)+2 {
		return State{}, errors.New("state is too short")
	}
	if !bytes.Equal(data[:len(c.Magic)], c.Magic[:]) {
		return State{}, errors.New("state magic does not match")
	}
	version := binary.LittleEndian.Uint16(data[len(c.Magic):])
	switch version {
	case VersionLegacy:
		return c.decodeLegacy(data)
	case Version:
		return c.decodeV2(data)
	default:
		return State{}, fmt.Errorf("unsupported state version %d", version)
	}
}

// DecodeLegacy reads a state written by the original fixed-layout encoder. It
// has no checksum and no way to skip unknown fields, so it is only kept for
// projects saved before the current format.
func (c Codec) decodeLegacy(data []byte) (State, error) {
	var state State
	reader := bytes.NewReader(data[len(c.Magic)+2:])
	var flags uint16
	if err := binary.Read(reader, binary.LittleEndian, &flags); err != nil {
		return state, err
	}

	var err error
	if state.Config.Plugin, err = ReadString(reader); err != nil {
		return state, err
	}
	if state.Config.PluginID, err = ReadString(reader); err != nil {
		return state, err
	}
	if state.Config.Name, err = ReadString(reader); err != nil {
		return state, err
	}
	if state.Config.Vendor, err = ReadString(reader); err != nil {
		return state, err
	}
	if state.Config.Product, err = ReadString(reader); err != nil {
		return state, err
	}

	var chunkLength uint32
	if err := binary.Read(reader, binary.LittleEndian, &chunkLength); err != nil {
		return state, err
	}
	if chunkLength > MaxChunk {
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
	if paramCount > MaxParams {
		return state, fmt.Errorf("too many parameters in state (%d)", paramCount)
	}
	state.Params = make([]Param, 0, int(paramCount))
	for i := uint32(0); i < paramCount; i++ {
		var param Param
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

func (c Codec) decodeV2(data []byte) (State, error) {
	var state State
	if len(data) < HeaderSize {
		return state, errors.New("state is too short")
	}
	payloadLength := binary.LittleEndian.Uint32(data[len(c.Magic)+4:])
	checksum := binary.LittleEndian.Uint32(data[len(c.Magic)+8:])
	if payloadLength > MaxPayload {
		return state, fmt.Errorf("state payload is too large (%d bytes)", payloadLength)
	}
	if uint64(HeaderSize)+uint64(payloadLength) != uint64(len(data)) {
		return state, errors.New("state length does not match")
	}
	payload := data[HeaderSize:]
	if crc32.ChecksumIEEE(payload) != checksum {
		return state, errors.New("state checksum does not match")
	}

	reader := bytes.NewReader(payload)
	for reader.Len() > 0 {
		field, value, err := ReadField(reader)
		if err != nil {
			return state, err
		}
		switch field {
		case FieldPlugin:
			if len(value) > MaxString {
				return state, fmt.Errorf("state string is too large (%d bytes)", len(value))
			}
			state.Config.Plugin = string(value)
		case FieldPluginID:
			if len(value) > MaxString {
				return state, fmt.Errorf("state string is too large (%d bytes)", len(value))
			}
			state.Config.PluginID = string(value)
		case FieldName:
			if len(value) > MaxString {
				return state, fmt.Errorf("state string is too large (%d bytes)", len(value))
			}
			state.Config.Name = string(value)
		case FieldVendor:
			if len(value) > MaxString {
				return state, fmt.Errorf("state string is too large (%d bytes)", len(value))
			}
			state.Config.Vendor = string(value)
		case FieldProduct:
			if len(value) > MaxString {
				return state, fmt.Errorf("state string is too large (%d bytes)", len(value))
			}
			state.Config.Product = string(value)
		case FieldInnerChunk:
			if len(value) > MaxChunk {
				return state, fmt.Errorf("inner state is too large (%d bytes)", len(value))
			}
			state.InnerChunk = value
		case FieldParams:
			params, err := decodeParams(value)
			if err != nil {
				return state, err
			}
			state.Params = params
		default:
			// Unknown fields are skipped by ReadField. This is what makes
			// the format forward compatible (X-16).
		}
	}
	state.HasInner = len(state.InnerChunk) > 0
	return state, nil
}

func decodeParams(data []byte) ([]Param, error) {
	reader := bytes.NewReader(data)
	params := make([]Param, 0)
	for reader.Len() > 0 {
		recordType, record, err := ReadField(reader)
		if err != nil {
			return nil, err
		}
		if recordType != ParamRecord {
			continue
		}
		if len(params) >= MaxParams {
			return nil, fmt.Errorf("too many parameters in state (%d)", len(params)+1)
		}
		var param Param
		recordReader := bytes.NewReader(record)
		for recordReader.Len() > 0 {
			field, value, err := ReadField(recordReader)
			if err != nil {
				return nil, err
			}
			switch field {
			case ParamFieldID:
				if len(value) != 4 {
					return nil, errors.New("invalid parameter id field")
				}
				param.ID = binary.LittleEndian.Uint32(value)
			case ParamFieldIndex:
				if len(value) != 4 {
					return nil, errors.New("invalid parameter index field")
				}
				param.Index = binary.LittleEndian.Uint32(value)
			case ParamFieldValue:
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

// WriteStringField writes a length-prefixed string field, truncating values
// over MaxString.
func WriteStringField(buf *bytes.Buffer, field uint16, value string) {
	if len(value) > MaxString {
		value = value[:MaxString]
	}
	WriteField(buf, field, []byte(value))
}

// WriteField writes a TLV field with a reserved uint16 and uint32 length.
func WriteField(buf *bytes.Buffer, field uint16, value []byte) {
	_ = binary.Write(buf, binary.LittleEndian, field)
	_ = binary.Write(buf, binary.LittleEndian, uint16(0)) // reserved
	_ = binary.Write(buf, binary.LittleEndian, uint32(len(value)))
	buf.Write(value)
}

// WriteUint32Field writes a TLV field holding a little-endian uint32.
func WriteUint32Field(buf *bytes.Buffer, field uint16, value uint32) {
	var raw [4]byte
	binary.LittleEndian.PutUint32(raw[:], value)
	WriteField(buf, field, raw[:])
}

// ReadField reads one TLV field.
func ReadField(reader *bytes.Reader) (uint16, []byte, error) {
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

// ReadString reads a legacy length-prefixed string.
func ReadString(reader *bytes.Reader) (string, error) {
	var length uint32
	if err := binary.Read(reader, binary.LittleEndian, &length); err != nil {
		return "", err
	}
	if length > MaxString {
		return "", fmt.Errorf("state string is too large (%d bytes)", length)
	}
	buf := make([]byte, int(length))
	if _, err := io.ReadFull(reader, buf); err != nil {
		return "", err
	}
	return string(buf), nil
}
