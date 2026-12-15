package pluginhost

// maxIntValue is the largest value representable by int on the current
// platform. VST3 and CLAP report latency / tail as uint32, but Hosted returns
// int; on a 32-bit build values above MaxInt32 would otherwise wrap negative.
const maxIntValue = int(^uint(0) >> 1)

// samplesToInt converts a uint32 sample count to the int type used by Hosted.
// Values that do not fit in int (only possible on 32-bit platforms) are
// clamped to MaxInt instead of becoming a negative delay or tail.
func samplesToInt(samples uint32) int {
	if uint64(samples) > uint64(maxIntValue) {
		return maxIntValue
	}
	return int(samples)
}

// optionalLatency converts an optional uint32 latency to Hosted's int form.
func optionalLatency(samples *uint32) (int, bool) {
	if samples == nil {
		return 0, false
	}
	return samplesToInt(*samples), true
}

// optionalTail converts an optional uint32 tail to Hosted's int form and maps
// the shared UINT32_MAX sentinel to InfiniteTail.
func optionalTail(samples *uint32) (int, bool) {
	if samples == nil {
		return 0, false
	}
	if *samples == ^uint32(0) {
		return InfiniteTail, true
	}
	return samplesToInt(*samples), true
}
