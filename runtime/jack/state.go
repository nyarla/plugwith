package jack

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	claphost "github.com/nyarla/plugwith/format/clap"
	vst2host "github.com/nyarla/plugwith/format/vst2"
	vst3host "github.com/nyarla/plugwith/format/vst3"
)

var jackStateMagic = [8]byte{'P', 'W', 'J', 'A', 'C', 'K', 'S', 0}

const (
	jackStateVersion   uint16 = 1
	maxJACKState              = 64 << 20
	maxJACKStateParts         = 8
	maxJACKStateName          = 64
	maxJACKStateFormat        = 32
)

// jackStatePart is one named component of a plugin state. VST2 stores bank
// and program chunks, VST3 stores component and controller chunks, and CLAP
// stores its clap.state stream.
type jackStatePart struct {
	Name string
	Data []byte
}

// encodeJACKState serializes a format-tagged state for a JACK session. The
// format tag prevents a state file written for one plugin format from being
// applied to another.
func encodeJACKState(format string, parts []jackStatePart) ([]byte, error) {
	if len(format) == 0 || len(format) > maxJACKStateFormat {
		return nil, fmt.Errorf("invalid state format %q", format)
	}
	if len(parts) > maxJACKStateParts {
		return nil, fmt.Errorf("too many state parts (%d)", len(parts))
	}
	var buf bytes.Buffer
	buf.Write(jackStateMagic[:])
	_ = binary.Write(&buf, binary.LittleEndian, jackStateVersion)
	writeJACKStateString(&buf, format, maxJACKStateFormat)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(parts)))
	total := 0
	for _, part := range parts {
		if len(part.Name) == 0 || len(part.Name) > maxJACKStateName {
			return nil, fmt.Errorf("invalid state part name %q", part.Name)
		}
		total += len(part.Data)
		if total > maxJACKState {
			return nil, fmt.Errorf("state is too large (%d bytes)", total)
		}
		writeJACKStateString(&buf, part.Name, maxJACKStateName)
		_ = binary.Write(&buf, binary.LittleEndian, uint32(len(part.Data)))
		buf.Write(part.Data)
	}
	if buf.Len() > maxJACKState {
		return nil, fmt.Errorf("state is too large (%d bytes)", buf.Len())
	}
	return buf.Bytes(), nil
}

func decodeJACKState(data []byte, format string) ([]jackStatePart, error) {
	if len(data) < len(jackStateMagic)+4 {
		return nil, errors.New("state is too short")
	}
	if !bytes.Equal(data[:len(jackStateMagic)], jackStateMagic[:]) {
		return nil, errors.New("state magic does not match")
	}
	reader := bytes.NewReader(data[len(jackStateMagic):])
	var version uint16
	if err := binary.Read(reader, binary.LittleEndian, &version); err != nil {
		return nil, err
	}
	if version != jackStateVersion {
		return nil, fmt.Errorf("unsupported state version %d", version)
	}
	recordedFormat, err := readJACKStateString(reader, maxJACKStateFormat)
	if err != nil {
		return nil, err
	}
	if recordedFormat != format {
		return nil, fmt.Errorf("state format is %q, want %q", recordedFormat, format)
	}
	var count uint32
	if err := binary.Read(reader, binary.LittleEndian, &count); err != nil {
		return nil, err
	}
	if count > maxJACKStateParts {
		return nil, fmt.Errorf("too many state parts (%d)", count)
	}
	parts := make([]jackStatePart, 0, int(count))
	seen := make(map[string]bool, int(count))
	total := 0
	for i := uint32(0); i < count; i++ {
		name, err := readJACKStateString(reader, maxJACKStateName)
		if err != nil {
			return nil, err
		}
		if name == "" || seen[name] {
			return nil, fmt.Errorf("invalid or duplicate state part %q", name)
		}
		seen[name] = true
		var length uint32
		if err := binary.Read(reader, binary.LittleEndian, &length); err != nil {
			return nil, err
		}
		if int(length) > reader.Len() {
			return nil, io.ErrUnexpectedEOF
		}
		total += int(length)
		if total > maxJACKState {
			return nil, fmt.Errorf("state is too large (%d bytes)", total)
		}
		part := jackStatePart{Name: name, Data: make([]byte, int(length))}
		if _, err := io.ReadFull(reader, part.Data); err != nil {
			return nil, err
		}
		parts = append(parts, part)
	}
	if reader.Len() != 0 {
		return nil, errors.New("trailing bytes in state")
	}
	return parts, nil
}

func readJACKState(path, format string) ([]jackStatePart, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Size() > maxJACKState {
		return nil, fmt.Errorf("state file is too large (%d bytes)", info.Size())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return decodeJACKState(data, format)
}

func writeJACKState(path, format string, parts []jackStatePart) error {
	data, err := encodeJACKState(format, parts)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".plugwith-state-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	// Persist the rename as well. Some filesystems do not support directory
	// fsync, so a failure here does not make the state file invalid.
	if directory, err := os.Open(dir); err == nil {
		_ = directory.Sync()
		_ = directory.Close()
	}
	return nil
}

func writeJACKStateString(buf *bytes.Buffer, value string, limit int) {
	if len(value) > limit {
		value = value[:limit]
	}
	_ = binary.Write(buf, binary.LittleEndian, uint32(len(value)))
	buf.WriteString(value)
}

func readJACKStateString(reader *bytes.Reader, limit int) (string, error) {
	var length uint32
	if err := binary.Read(reader, binary.LittleEndian, &length); err != nil {
		return "", err
	}
	if length > uint32(limit) {
		return "", fmt.Errorf("state string is too large (%d bytes)", length)
	}
	buf := make([]byte, int(length))
	if _, err := io.ReadFull(reader, buf); err != nil {
		return "", err
	}
	return string(buf), nil
}

func statePart(parts []jackStatePart, name string) ([]byte, bool) {
	for _, part := range parts {
		if part.Name == name {
			return part.Data, true
		}
	}
	return nil, false
}

// vst2StateParts reads the bank and program chunks. The bank is the complete
// preset bank; the program chunk preserves the currently selected preset.
func vst2StateParts(inst *vst2host.Instance) ([]jackStatePart, error) {
	if inst == nil || inst.Plugin() == nil {
		return nil, errors.New("VST2 instance is closed")
	}
	plugin := inst.Plugin()
	bank := plugin.GetBankData()
	program := plugin.GetProgramData()
	if len(bank) == 0 && len(program) == 0 {
		return nil, errors.New("VST2 plugin exposes no state")
	}
	parts := make([]jackStatePart, 0, 2)
	if len(bank) > 0 {
		parts = append(parts, jackStatePart{Name: "bank", Data: bank})
	}
	if len(program) > 0 {
		parts = append(parts, jackStatePart{Name: "program", Data: program})
	}
	return parts, nil
}

func applyVST2State(inst *vst2host.Instance, parts []jackStatePart) error {
	if inst == nil || inst.Plugin() == nil {
		return errors.New("VST2 instance is closed")
	}
	plugin := inst.Plugin()
	applied := false
	if bank, ok := statePart(parts, "bank"); ok {
		plugin.SetBankData(bank)
		applied = true
	}
	if program, ok := statePart(parts, "program"); ok {
		plugin.SetProgramData(program)
		applied = true
	}
	if !applied {
		return errors.New("state has no VST2 bank or program")
	}
	return nil
}

func vst3StateParts(inst *vst3host.Instance) ([]jackStatePart, error) {
	if inst == nil {
		return nil, errors.New("VST3 instance is closed")
	}
	state, err := inst.State()
	if err != nil {
		return nil, err
	}
	parts := make([]jackStatePart, 0, 2)
	if len(state.Component) > 0 {
		parts = append(parts, jackStatePart{Name: "component", Data: state.Component})
	}
	if len(state.Controller) > 0 {
		parts = append(parts, jackStatePart{Name: "controller", Data: state.Controller})
	}
	return parts, nil
}

func applyVST3State(inst *vst3host.Instance, parts []jackStatePart) error {
	if inst == nil {
		return errors.New("VST3 instance is closed")
	}
	if len(parts) == 0 {
		// A VST3 plugin without component or controller state is valid.
		// format/vst3.SetState skips empty halves, so this is a no-op.
		inst.ClearPendingParameters()
		return nil
	}
	component, hasComponent := statePart(parts, "component")
	controller, hasController := statePart(parts, "controller")
	if !hasComponent && !hasController {
		return errors.New("state has no VST3 component or controller")
	}
	// vst3StateParts never writes an empty part, so an empty named half is a
	// truncated state instead of "no state". Reject it rather than letting
	// format/vst3.SetState skip the half and report success.
	if hasComponent && len(component) == 0 {
		return errors.New("VST3 component state is empty")
	}
	if hasController && len(controller) == 0 {
		return errors.New("VST3 controller state is empty")
	}
	return inst.SetState(vst3host.State{
		Component:  component,
		Controller: controller,
	})
}

func clapStateParts(inst *claphost.Instance) ([]jackStatePart, error) {
	if inst == nil {
		return nil, errors.New("CLAP instance is closed")
	}
	if !inst.HasState() {
		return nil, errors.New("CLAP plugin exposes no state")
	}
	data, err := inst.State()
	if err != nil {
		return nil, err
	}
	return []jackStatePart{{Name: "state", Data: data}}, nil
}

func applyCLAPState(inst *claphost.Instance, parts []jackStatePart) error {
	if inst == nil {
		return errors.New("CLAP instance is closed")
	}
	data, ok := statePart(parts, "state")
	if !ok {
		return errors.New("state has no CLAP stream")
	}
	return inst.SetState(data)
}
