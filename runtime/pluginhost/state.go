package pluginhost

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/nyarla/plugwith/internal/wrapperstate"
)

const maxHostedStateSize = 64 << 20

var (
	vst2StateMagic = [8]byte{'P', 'W', 'V', '2', 'H', 'S', 'T', 0}
	vst3StateMagic = [8]byte{'P', 'W', 'V', '3', 'H', 'S', 'T', 0}
)

const hostedStateVersion uint16 = 1

// ErrStateFormat reports that an inner state envelope is not recognised.
// Callers can use it to distinguish a state written by an older wrapper (which
// stored a raw VST2 chunk) from a genuine failure while applying a decoded
// state (V2-08).
var ErrStateFormat = errors.New("inner state format is not recognized")

type hostedVST2State struct {
	Bank    []byte
	Program []byte
}

// encodeVST2State packs the VST2 bank and program chunks into one opaque
// blob so Hosted.State can preserve both halves of the plugin state.
func encodeVST2State(state hostedVST2State) ([]byte, error) {
	if len(state.Bank) > maxHostedStateSize || len(state.Program) > maxHostedStateSize {
		return nil, fmt.Errorf("VST2 state exceeds the %d byte limit", maxHostedStateSize)
	}
	var buf bytes.Buffer
	buf.Write(vst2StateMagic[:])
	_ = binary.Write(&buf, binary.LittleEndian, hostedStateVersion)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(state.Bank)))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(state.Program)))
	buf.Write(state.Bank)
	buf.Write(state.Program)
	return buf.Bytes(), nil
}

func decodeVST2State(data []byte) (hostedVST2State, error) {
	var state hostedVST2State
	reader, err := openHostedState(data, vst2StateMagic, "VST2")
	if err != nil {
		return state, err
	}
	bankLength, err := readHostedStateLength(reader, "VST2 bank")
	if err != nil {
		return state, err
	}
	programLength, err := readHostedStateLength(reader, "VST2 program")
	if err != nil {
		return state, err
	}
	bank, err := readHostedStateData(reader, "VST2 bank", bankLength)
	if err != nil {
		return state, err
	}
	program, err := readHostedStateData(reader, "VST2 program", programLength)
	if err != nil {
		return state, err
	}
	if reader.Len() != 0 {
		return state, errors.New("VST2 state has trailing bytes")
	}
	state.Bank = bank
	state.Program = program
	return state, nil
}

type hostedVST3State struct {
	Component  []byte
	Controller []byte
}

// encodeVST3State packs the component and controller halves into one opaque
// blob. The two lengths make an empty half distinguishable from a missing
// one.
func encodeVST3State(state hostedVST3State) ([]byte, error) {
	if len(state.Component) > maxHostedStateSize || len(state.Controller) > maxHostedStateSize {
		return nil, fmt.Errorf("VST3 state exceeds the %d byte limit", maxHostedStateSize)
	}
	var buf bytes.Buffer
	buf.Write(vst3StateMagic[:])
	_ = binary.Write(&buf, binary.LittleEndian, hostedStateVersion)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(state.Component)))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(state.Controller)))
	buf.Write(state.Component)
	buf.Write(state.Controller)
	return buf.Bytes(), nil
}

func decodeVST3State(data []byte) (hostedVST3State, error) {
	var state hostedVST3State
	reader, err := openHostedState(data, vst3StateMagic, "VST3")
	if err != nil {
		return state, err
	}
	componentLength, err := readHostedStateLength(reader, "VST3 component")
	if err != nil {
		return state, err
	}
	controllerLength, err := readHostedStateLength(reader, "VST3 controller")
	if err != nil {
		return state, err
	}
	component, err := readHostedStateData(reader, "VST3 component", componentLength)
	if err != nil {
		return state, err
	}
	controller, err := readHostedStateData(reader, "VST3 controller", controllerLength)
	if err != nil {
		return state, err
	}
	if reader.Len() != 0 {
		return state, errors.New("VST3 state has trailing bytes")
	}
	state.Component = component
	state.Controller = controller
	return state, nil
}

func openHostedState(data []byte, magic [8]byte, format string) (*bytes.Reader, error) {
	if len(data) < len(magic)+2+8 {
		return nil, fmt.Errorf("%s state is too short", format)
	}
	if !bytes.Equal(data[:len(magic)], magic[:]) {
		return nil, fmt.Errorf("%s state magic does not match", format)
	}
	reader := bytes.NewReader(data[len(magic):])
	var version uint16
	if err := binary.Read(reader, binary.LittleEndian, &version); err != nil {
		return nil, err
	}
	if version != hostedStateVersion {
		return nil, fmt.Errorf("unsupported %s state version %d", format, version)
	}
	return reader, nil
}

func readHostedStateLength(reader *bytes.Reader, name string) (uint32, error) {
	var length uint32
	if err := binary.Read(reader, binary.LittleEndian, &length); err != nil {
		return 0, err
	}
	if length > maxHostedStateSize {
		return 0, fmt.Errorf("%s is too large (%d bytes)", name, length)
	}
	return length, nil
}

func readHostedStateData(reader *bytes.Reader, name string, length uint32) ([]byte, error) {
	if uint64(length) > uint64(reader.Len()) {
		return nil, fmt.Errorf("%s length %d exceeds the remaining state (%d)", name, length, reader.Len())
	}
	data := make([]byte, int(length))
	if _, err := io.ReadFull(reader, data); err != nil {
		return nil, err
	}
	return data, nil
}

// RestoreWrapperParams applies the parameter fallback stored in a wrapper state
// chunk. Stable parameter IDs win over indexes: VST3 and CLAP parameters keep
// their ID across releases while an index can point at a different parameter
// (X-15). VST2 parameters report ID 0 and are restored by index, as the
// format requires.
func RestoreWrapperParams(host Hosted, params []wrapperstate.Param) {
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
func parameterIndexesByID(host Hosted, count int) map[uint32]int {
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
