package vst2plugin

import (
	"hash/fnv"
	"strconv"
	"strings"

	"github.com/nyarla/plugwith/host"
	"github.com/nyarla/plugwith/lib/vst2"
)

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

// versionNumber converts a dotted version string into the integer VST2 uses
// for the vendor version. Non-numeric versions get a stable non-zero value.
func versionNumber(version string) int32 {
	parts := strings.Split(version, ".")
	var value int32
	for i := 0; i < len(parts) && i < 4; i++ {
		n, err := strconv.Atoi(strings.TrimSpace(parts[i]))
		if err != nil || n < 0 {
			continue
		}
		switch i {
		case 0:
			value += int32(n) * 1000
		case 1:
			value += int32(n) * 10
		case 2:
			value += int32(n)
		case 3:
			value += int32(n)
		}
	}
	if value == 0 {
		value = int32(fnv32(version))
	}
	return value
}

// uniqueIDFor returns a stable VST2 unique ID for formats that do not expose
// one. The value is derived from the plugin identity, so two wrappers for the
// same plugin report the same ID and different plugins do not collide.
func uniqueIDFor(parts ...string) int32 {
	return int32(fnv32(strings.Join(parts, "\x00")))
}

func fnv32(value string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(value))
	return h.Sum32()
}

// vst2Category maps the format-independent plugin kind to a VST2 category.
func vst2Category(kind host.Kind) int32 {
	switch kind {
	case host.KindEffect:
		return int32(vst2.PluginCategoryEffect)
	case host.KindInstrument:
		return int32(vst2.PluginCategorySynth)
	case host.KindAnalysis:
		return int32(vst2.PluginCategoryAnalysis)
	case host.KindMastering:
		return int32(vst2.PluginCategoryMastering)
	case host.KindSpacializer:
		return int32(vst2.PluginCategorySpacializer)
	case host.KindRoomFx:
		return int32(vst2.PluginCategoryRoomFx)
	case host.KindSurroundFx:
		return int32(vst2.PluginCategorySurroundFx)
	case host.KindRestoration:
		return int32(vst2.PluginCategoryRestoration)
	case host.KindOfflineProcess:
		return int32(vst2.PluginCategoryOfflineProcess)
	case host.KindShell:
		return int32(vst2.PluginCategoryShell)
	case host.KindGenerator:
		return int32(vst2.PluginCategoryGenerator)
	default:
		return int32(vst2.PluginCategoryUnknown)
	}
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
