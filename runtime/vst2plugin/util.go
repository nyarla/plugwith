package vst2plugin

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// copyASCII writes s as a NUL terminated ASCII string to a fixed buffer.
func copyASCII(dst []byte, s string) {
	if len(dst) == 0 {
		return
	}
	w := 0
	for i := 0; i < len(s) && w < len(dst)-1; i++ {
		c := s[i]
		if c < 32 || c > 126 {
			c = '_'
		}
		dst[w] = c
		w++
	}
	dst[w] = 0
}

func midiMessageLength(status byte) int {
	switch {
	case status >= 0xF8:
		return 1
	case status == 0xF6 || status == 0xF7 || status == 0xF9 || status == 0xFD:
		return 1
	case status == 0xF1 || status == 0xF3:
		return 2
	case status == 0xF2:
		return 3
	case status >= 0xF0:
		return 1
	case status >= 0xE0:
		return 3
	case status >= 0xD0:
		return 2
	case status >= 0xC0:
		return 2
	case status >= 0x80:
		return 3
	default:
		return 0
	}
}
