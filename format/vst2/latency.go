package vst2

// normalizeLatencySamples converts the raw AEffect.InitialDelay value to the
// sample count exposed by Info. VST2 does not define a negative latency, and
// some plugins leave the field uninitialised, so a negative value is treated
// as "no latency" instead of leaking a negative number into JSON or the
// wrapper ABI.
func normalizeLatencySamples(samples int) uint32 {
	if samples < 0 {
		return 0
	}
	return uint32(samples)
}

// normalizeTailSamples converts the raw effGetTailSize answer to the sample
// count exposed by Info. A negative answer is invalid and is treated as "no
// tail". VST2 uses 1 for an unknown or unbounded tail; it is mapped to the
// ^uint32(0) sentinel that VST3 (kInfiniteTail) and CLAP (UINT32_MAX) use.
//
// On a 32-bit host, int cannot represent 0xFFFFFFFF as a positive value, and
// lib/vst2 converts the dispatcher's uintptr answer to int. A dispatcher that
// returns 0xFFFFFFFF therefore arrives as -1 and is normalized to "no tail"
// instead of the sentinel. This is a limitation of the int-based VST2 API on
// 32-bit hosts, not of the normalization itself.
func normalizeTailSamples(samples int) uint32 {
	if samples < 0 {
		return 0
	}
	if samples == 1 {
		return ^uint32(0)
	}
	if uint64(samples) > uint64(^uint32(0)) {
		// VST2 has no 64-bit tail type. A value that does not fit in the
		// common uint32 representation is treated like an unbounded tail
		// instead of being truncated to an unrelated small count. A finite
		// tail of exactly UINT32_MAX has the same bits as the sentinel and is
		// indistinguishable from it; that ambiguity is inherent in the
		// common representation.
		return ^uint32(0)
	}
	return uint32(samples)
}
