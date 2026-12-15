// Package midi contains MIDI 1.0 utilities shared by the plugin formats and
// the wrapper runtimes.
package midi

// MessageLength returns the number of bytes in a MIDI 1.0 message selected by
// its status byte. Data bytes and undefined system-common status bytes return
// 0. A SysEx start byte (0xF0) is also reported as 0 because SysEx is variable
// length and callers must handle it separately.
func MessageLength(status byte) int {
	switch {
	case status >= 0xF8:
		return 1
	case status == 0xF6 || status == 0xF7:
		return 1
	case status == 0xF1 || status == 0xF3:
		return 2
	case status == 0xF2:
		return 3
	case status >= 0xF0:
		// 0xF0 starts a variable-length SysEx dump; 0xF4 and 0xF5 are
		// undefined system-common status bytes.
		return 0
	case status >= 0xE0:
		return 3
	case status >= 0xC0:
		if status&0xF0 == 0xC0 || status&0xF0 == 0xD0 {
			return 2
		}
		return 3
	case status >= 0x80:
		return 3
	default:
		return 0
	}
}

// ClampData returns at most length bytes of data, or nil when the status byte
// is not a fixed-length MIDI 1.0 message.
func ClampData(data []byte) []byte {
	if len(data) == 0 {
		return nil
	}
	length := MessageLength(data[0])
	if length <= 0 {
		return nil
	}
	if length > len(data) {
		length = len(data)
	}
	return data[:length]
}

// IsSysEx reports whether data starts with the MIDI SysEx status byte.
func IsSysEx(data []byte) bool {
	return len(data) > 0 && data[0] == 0xF0
}
