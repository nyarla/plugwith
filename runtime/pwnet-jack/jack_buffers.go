package pwnetjack

/*
#cgo linux LDFLAGS: -ljack
#cgo darwin LDFLAGS: -ljack
#include <stdlib.h>
#include <jack/jack.h>
#include <jack/midiport.h>

static void* bridge_audio_buffer(void* port, uint32_t nframes) {
	return jack_port_get_buffer((jack_port_t*)port, (jack_nframes_t)nframes);
}

static void* bridge_midi_buffer(void* port, uint32_t nframes) {
	return jack_port_get_buffer((jack_port_t*)port, (jack_nframes_t)nframes);
}

static void bridge_midi_clear_buffer(void* buffer) {
	if (buffer != NULL) {
		jack_midi_clear_buffer(buffer);
	}
}

static uint32_t bridge_midi_event_count_buffer(void* buffer) {
	if (buffer == NULL) {
		return 0;
	}
	return (uint32_t)jack_midi_get_event_count(buffer);
}

static const unsigned char* bridge_midi_event_get_data(void* buffer, uint32_t index, uint32_t* time, uint32_t* size) {
	jack_midi_event_t event;
	if (buffer == NULL || jack_midi_event_get(&event, buffer, index) != 0) {
		return NULL;
	}
	*time = (uint32_t)event.time;
	*size = (uint32_t)event.size;
	return event.buffer;
}

static int bridge_midi_event_write(void* buffer, uint32_t time, const unsigned char* data, uint32_t size) {
	if (buffer == NULL) {
		return -1;
	}
	return jack_midi_event_write(buffer, (jack_nframes_t)time, data, (size_t)size);
}

static int bridge_deactivate(void* client) {
	if (client == NULL) {
		return -1;
	}
	return (int)jack_deactivate((jack_client_t*)client);
}
*/
import "C"

import (
	"errors"
	"unsafe"

	jacklib "github.com/xthexder/go-jack"
)

var (
	errJACKMIDIEmpty             = errors.New("MIDI event data is empty")
	errJACKMIDIBufferUnavailable = errors.New("JACK MIDI output buffer is not available")
	errJACKMIDIWriteFailed       = errors.New("cannot write JACK MIDI event")
)

// go-jack does not expose allocation-free raw MIDI buffer access, so the
// bridge reads and writes JACK buffers through this small cgo shim. The pinned
// go-jack Port struct contains only the jack_port_t pointer, which we extract
// without allocating.
type jackPortHandleLayout struct {
	handle unsafe.Pointer
}

func nativePortHandle(port *jacklib.Port) unsafe.Pointer {
	if port == nil {
		return nil
	}
	return (*jackPortHandleLayout)(unsafe.Pointer(port)).handle
}

func nativeClientHandle(client *jacklib.Client) unsafe.Pointer {
	if client == nil {
		return nil
	}
	return (*jackPortHandleLayout)(unsafe.Pointer(client)).handle
}

func bridgeDeactivate(client *jacklib.Client) int {
	handle := nativeClientHandle(client)
	if handle == nil {
		return -1
	}
	return int(C.bridge_deactivate(handle))
}

func (j *realJackClient) AudioBuffer(port JackPort, nframes uint32) []float32 {
	handle := nativePortHandle(port.native)
	if handle == nil || nframes == 0 {
		return nil
	}
	ptr := C.bridge_audio_buffer(handle, C.uint32_t(nframes))
	if ptr == nil {
		return nil
	}
	return unsafe.Slice((*float32)(ptr), int(nframes))
}

func (j *realJackClient) ClearMIDI(port JackPort, nframes uint32) {
	handle := nativePortHandle(port.native)
	if handle == nil {
		j.midiOutRawBuffer = nil
		return
	}
	buffer := C.bridge_midi_buffer(handle, C.uint32_t(nframes))
	if buffer != nil {
		C.bridge_midi_clear_buffer(buffer)
	}
	j.midiOutRawBuffer = buffer
}

func (j *realJackClient) ReadMIDI(port JackPort, nframes uint32, dst []JackMIDIEvent) (int, int) {
	handle := nativePortHandle(port.native)
	if handle == nil {
		return 0, 0
	}
	buffer := C.bridge_midi_buffer(handle, C.uint32_t(nframes))
	if buffer == nil {
		return 0, 0
	}
	total := int(C.bridge_midi_event_count_buffer(buffer))
	n := total
	if n > len(dst) {
		n = len(dst)
	}
	for i := 0; i < n; i++ {
		var eventTime C.uint32_t
		var eventSize C.uint32_t
		dataPtr := C.bridge_midi_event_get_data(buffer, C.uint32_t(i), &eventTime, &eventSize)
		out := &dst[i]
		out.Time = uint32(eventTime)
		out.Overflow = false
		size := int(eventSize)
		if dataPtr == nil || size == 0 {
			out.Data = out.Data[:0]
			if size > 0 {
				out.Overflow = true
			}
			continue
		}
		if size > cap(out.Data) {
			out.Overflow = true
			out.Data = out.Data[:cap(out.Data)]
			continue
		}
		src := unsafe.Slice((*byte)(unsafe.Pointer(dataPtr)), size)
		buf := out.Data[:size]
		copy(buf, src)
		out.Data = buf
	}
	return n, total
}

func (j *realJackClient) WriteMIDI(port JackPort, frame uint32, data []byte) error {
	if len(data) == 0 {
		return errJACKMIDIEmpty
	}
	if j.midiOutRawBuffer == nil {
		return errJACKMIDIBufferUnavailable
	}
	code := C.bridge_midi_event_write(
		j.midiOutRawBuffer,
		C.uint32_t(frame),
		(*C.uchar)(unsafe.Pointer(&data[0])),
		C.uint32_t(len(data)),
	)
	if code != 0 {
		return errJACKMIDIWriteFailed
	}
	return nil
}
