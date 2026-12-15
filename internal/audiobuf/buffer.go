// Package audiobuf allocates the planar sample buffers used by the JACK and
// pluginhost runtimes.
package audiobuf

// AllocFloat32 allocates channels slices of frames float32 samples.
func AllocFloat32(channels, frames int) [][]float32 {
	if channels <= 0 {
		return nil
	}
	if frames < 0 {
		frames = 0
	}
	buffers := make([][]float32, channels)
	for ch := range buffers {
		buffers[ch] = make([]float32, frames)
	}
	return buffers
}

// AllocFloat64 allocates channels slices of frames float64 samples.
func AllocFloat64(channels, frames int) [][]float64 {
	if channels <= 0 {
		return nil
	}
	if frames < 0 {
		frames = 0
	}
	buffers := make([][]float64, channels)
	for ch := range buffers {
		buffers[ch] = make([]float64, frames)
	}
	return buffers
}

// ResizeViews resizes the outer channel-view slice to channels while keeping
// the existing backing array when it has enough capacity.
func ResizeViews[T any](views [][]T, channels int) [][]T {
	if channels <= 0 {
		return views[:0]
	}
	if cap(views) < channels {
		return make([][]T, channels)
	}
	return views[:channels]
}
