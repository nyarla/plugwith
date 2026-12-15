// Package ascii contains helpers for writing NUL-terminated ASCII strings into
// plugin ABI buffers.
package ascii

// Copy writes src into dst as a NUL-terminated ASCII string. Bytes above 127
// are dropped, matching the VST2 ASCII buffer convention. It never writes more
// than len(dst) bytes and always terminates a non-empty buffer.
func Copy(dst []byte, src string) {
	if len(dst) == 0 {
		return
	}
	w := 0
	for i := 0; i < len(src) && w < len(dst)-1; i++ {
		if src[i] > 127 {
			continue
		}
		dst[w] = src[i]
		w++
	}
	dst[w] = 0
}

// CopyPrintable writes src into dst as a NUL-terminated ASCII string,
// replacing bytes outside printable ASCII (32..126) with '_'. It never writes
// more than len(dst) bytes and always terminates a non-empty buffer.
func CopyPrintable(dst []byte, src string) {
	if len(dst) == 0 {
		return
	}
	w := 0
	for i := 0; i < len(src) && w < len(dst)-1; i++ {
		c := src[i]
		if c < 32 || c > 126 {
			c = '_'
		}
		dst[w] = c
		w++
	}
	dst[w] = 0
}
