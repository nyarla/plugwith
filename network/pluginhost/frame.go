package pluginhost

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"sync"
)

const (
	// DefaultMaxFrameBytes is the default maximum size of one local IPC JSON
	// line excluding the trailing newline.
	DefaultMaxFrameBytes = 64 << 10
)

var (
	// ErrFrameTooLarge reports a frame that exceeded the configured limit.
	ErrFrameTooLarge = errors.New("pluginhost: frame too large")

	// ErrTruncatedFrame reports EOF before a complete newline-terminated frame.
	ErrTruncatedFrame = errors.New("pluginhost: truncated frame")

	// ErrInvalidFrame reports a frame that cannot be written as one line.
	ErrInvalidFrame = errors.New("pluginhost: invalid frame")
)

// FrameReader reads newline-delimited JSON frames from a stream.
type FrameReader struct {
	r   *bufio.Reader
	max int
}

// NewFrameReader creates a reader for newline-delimited frames. maxBytes <= 0
// uses DefaultMaxFrameBytes.
func NewFrameReader(r io.Reader, maxBytes int) *FrameReader {
	if r == nil {
		r = bytes.NewReader(nil)
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxFrameBytes
	}
	return &FrameReader{r: bufio.NewReader(r), max: maxBytes}
}

// ReadFrame reads one newline-terminated frame. The returned slice excludes
// the trailing LF and an optional CR immediately before LF.
func (fr *FrameReader) ReadFrame() ([]byte, error) {
	if fr == nil || fr.r == nil {
		return nil, io.EOF
	}
	var buf []byte
	for {
		chunk, err := fr.r.ReadSlice('\n')
		if len(chunk) > 0 && chunk[len(chunk)-1] == '\n' {
			data := chunk[:len(chunk)-1]
			if len(buf)+len(data) > fr.max {
				return nil, ErrFrameTooLarge
			}
			buf = append(buf, data...)
			if len(buf) > 0 && buf[len(buf)-1] == '\r' {
				buf = buf[:len(buf)-1]
			}
			return buf, nil
		}
		if len(buf)+len(chunk) > fr.max {
			if errors.Is(err, io.EOF) {
				return nil, ErrFrameTooLarge
			}
			for {
				_, discardErr := fr.r.ReadSlice('\n')
				if errors.Is(discardErr, bufio.ErrBufferFull) {
					continue
				}
				if discardErr == nil || errors.Is(discardErr, io.EOF) {
					return nil, ErrFrameTooLarge
				}
				return nil, discardErr
			}
		}
		if len(chunk) > 0 {
			buf = append(buf, chunk...)
		}
		if err == nil {
			continue
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			if len(buf) == 0 {
				return nil, io.EOF
			}
			return nil, fmt.Errorf("%w: got %d bytes without newline", ErrTruncatedFrame, len(buf))
		}
		return nil, err
	}
}

// FrameWriter writes newline-delimited JSON frames to a stream.
type FrameWriter struct {
	mu  sync.Mutex
	w   *bufio.Writer
	max int
}

// NewFrameWriter creates a writer for newline-delimited frames. maxBytes <= 0
// uses DefaultMaxFrameBytes.
func NewFrameWriter(w io.Writer, maxBytes int) *FrameWriter {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxFrameBytes
	}
	var bw *bufio.Writer
	if w != nil {
		bw = bufio.NewWriter(w)
	}
	return &FrameWriter{w: bw, max: maxBytes}
}

// WriteFrame writes one newline-terminated frame and flushes it.
func (fw *FrameWriter) WriteFrame(data []byte) error {
	if fw == nil || fw.w == nil {
		return errors.New("pluginhost: frame writer is not initialized")
	}
	if len(data) > fw.max {
		return ErrFrameTooLarge
	}
	if bytes.ContainsAny(data, "\r\n") {
		return fmt.Errorf("%w: frame contains a raw line break", ErrInvalidFrame)
	}
	fw.mu.Lock()
	defer fw.mu.Unlock()
	if _, err := fw.w.Write(data); err != nil {
		return err
	}
	if err := fw.w.WriteByte('\n'); err != nil {
		return err
	}
	return fw.w.Flush()
}
