package vst2

/*
#include "shim.h"
*/
import "C"

import (
	"unsafe"
)

// Effect is the exported, ABI-compatible view of the leading part of the VST2
// AEffect structure. The field order and padding are derived from the C
// CPlugin definition shipped with pipelined.dev/audio/vst2; Effect is only
// returned after the Go and C layouts have been checked at startup.
type Effect struct {
	Magic        int32
	Dispatcher   uintptr
	Process      uintptr
	SetParameter uintptr
	GetParameter uintptr

	NumPrograms int32
	NumParams   int32
	NumInputs   int32
	NumOutputs  int32

	Flags int32

	Reserved1 int64
	Reserved2 int64

	InitialDelay  int32
	RealQualities int32
	OffQualities  int32
	IORatio       float32

	Object unsafe.Pointer
	User   unsafe.Pointer

	UniqueID int32
	Version  int32

	ProcessFloat  uintptr
	ProcessDouble uintptr

	Future [56]byte
}

const effectFieldCount = 23

type effectLayout struct {
	size    int
	offsets [effectFieldCount]uintptr
	valid   bool
}

var effectFields = effectLayout{
	size: int(C.plugwithEffectSizeHostBridge()),
	offsets: [effectFieldCount]uintptr{
		unsafe.Offsetof(Effect{}.Magic),
		unsafe.Offsetof(Effect{}.Dispatcher),
		unsafe.Offsetof(Effect{}.Process),
		unsafe.Offsetof(Effect{}.SetParameter),
		unsafe.Offsetof(Effect{}.GetParameter),
		unsafe.Offsetof(Effect{}.NumPrograms),
		unsafe.Offsetof(Effect{}.NumParams),
		unsafe.Offsetof(Effect{}.NumInputs),
		unsafe.Offsetof(Effect{}.NumOutputs),
		unsafe.Offsetof(Effect{}.Flags),
		unsafe.Offsetof(Effect{}.Reserved1),
		unsafe.Offsetof(Effect{}.Reserved2),
		unsafe.Offsetof(Effect{}.InitialDelay),
		unsafe.Offsetof(Effect{}.RealQualities),
		unsafe.Offsetof(Effect{}.OffQualities),
		unsafe.Offsetof(Effect{}.IORatio),
		unsafe.Offsetof(Effect{}.Object),
		unsafe.Offsetof(Effect{}.User),
		unsafe.Offsetof(Effect{}.UniqueID),
		unsafe.Offsetof(Effect{}.Version),
		unsafe.Offsetof(Effect{}.ProcessFloat),
		unsafe.Offsetof(Effect{}.ProcessDouble),
		unsafe.Offsetof(Effect{}.Future),
	},
}

func init() {
	cOffsets := [effectFieldCount]int32{}
	C.plugwithEffectOffsetsHostBridge((*C.int32_t)(unsafe.Pointer(&cOffsets[0])))
	effectFields.valid = int(unsafe.Sizeof(Effect{})) == effectFields.size
	for i := range cOffsets {
		if effectFields.offsets[i] != uintptr(cOffsets[i]) {
			effectFields.valid = false
			break
		}
	}
}

// EffectAvailable reports whether the Go mirror matches the AEffect layout of
// the C shim on this platform.
func EffectAvailable() bool { return effectFields.valid }

// Effect returns the live AEffect header of the plugin. The returned pointer
// points into memory owned by the plugin and is only valid until Close. Callers
// must not retain it after Close and must synchronize access with the audio
// and editor threads.
func (p *Plugin) Effect() *Effect {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.effectLocked()
}

// EffectHeader returns a copy of the live AEffect header. The copy is safe to
// read after the plugin is closed, unlike the pointer returned by Effect.
func (p *Plugin) EffectHeader() (Effect, bool) {
	if p == nil {
		return Effect{}, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	e := p.effectLocked()
	if e == nil {
		return Effect{}, false
	}
	return *e, true
}

func (p *Plugin) effectLocked() *Effect {
	if p.closed || p.p == nil || !effectFields.valid {
		return nil
	}
	e := (*Effect)(unsafe.Pointer(p.p))
	// The old format/vst2 mirror checked the magic value before exposing
	// any fields. Keep that guard so a plugin that returns a non-AEffect
	// pointer is reported as having no readable header instead of leaking
	// garbage input/output counts into the host.
	if e.Magic != EffectMagic {
		return nil
	}
	return e
}

// NumInputs returns the number of audio inputs declared by the plugin.
func (p *Plugin) NumInputs() int {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	e := p.effectLocked()
	if e == nil || e.NumInputs < 0 {
		return 0
	}
	return int(e.NumInputs)
}

// NumOutputs returns the number of audio outputs declared by the plugin.
func (p *Plugin) NumOutputs() int {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	e := p.effectLocked()
	if e == nil || e.NumOutputs < 0 {
		return 0
	}
	return int(e.NumOutputs)
}

// UniqueID returns the four character VST2 unique identifier.
func (p *Plugin) UniqueID() int32 {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	e := p.effectLocked()
	if e == nil {
		return 0
	}
	return e.UniqueID
}

// Version returns the plugin version from the AEffect header.
func (p *Plugin) Version() int32 {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	e := p.effectLocked()
	if e == nil {
		return 0
	}
	return e.Version
}
