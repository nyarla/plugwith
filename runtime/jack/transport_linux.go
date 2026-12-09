//go:build linux

package jack

/*
#cgo LDFLAGS: -ljack

#include <jack/jack.h>
#include <jack/transport.h>
#include <stdint.h>
#include <string.h>

typedef struct {
	int state;
	uint32_t valid;
	uint32_t frame;
	uint32_t frame_rate;
	int32_t bar;
	int32_t beat;
	int32_t tick;
	float beats_per_bar;
	float beat_type;
	double ticks_per_beat;
	double beats_per_minute;
	double tick_double;
} pw_jack_transport;

static int pw_jack_query_transport(void* client, pw_jack_transport* out)
{
	if (client == NULL || out == NULL)
		return 0;
	jack_position_t pos;
	memset(&pos, 0, sizeof(pos));
	out->state = (int)jack_transport_query((const jack_client_t*)client, &pos);
	out->valid = (uint32_t)pos.valid;
	out->frame = (uint32_t)pos.frame;
	out->frame_rate = (uint32_t)pos.frame_rate;
	out->bar = pos.bar;
	out->beat = pos.beat;
	out->tick = pos.tick;
	out->beats_per_bar = pos.beats_per_bar;
	out->beat_type = pos.beat_type;
	out->ticks_per_beat = pos.ticks_per_beat;
	out->beats_per_minute = pos.beats_per_minute;
	out->tick_double = pos.tick_double;
	return 1;
}

#pragma GCC diagnostic push
#pragma GCC diagnostic ignored "-Wdeprecated-declarations"
static void pw_jack_set_port_latency(void* port, uint32_t latency)
{
	if (port != NULL)
		jack_port_set_latency((jack_port_t*)port, (jack_nframes_t)latency);
}
#pragma GCC diagnostic pop
*/
import "C"

import (
	"reflect"
	"unsafe"

	jacklib "github.com/xthexder/go-jack"
)

// jackClientHandle extracts the jack_client_t from go-jack's Client. The
// binding does not expose a transport query and keeps its handler unexported.
// The field is checked by name so a future binding change disables transport
// instead of passing an arbitrary pointer to JACK.
func jackClientHandle(client *jacklib.Client) unsafe.Pointer {
	if client == nil {
		return nil
	}
	value := reflect.ValueOf(client).Elem()
	if value.Kind() != reflect.Struct {
		return nil
	}
	field := value.FieldByName("handler")
	if !field.IsValid() || field.Kind() != reflect.Ptr || field.IsNil() {
		return nil
	}
	return unsafe.Pointer(field.Pointer())
}

// jackPortHandle is the Port equivalent of jackClientHandle.
func jackPortHandle(port *jacklib.Port) unsafe.Pointer {
	if port == nil {
		return nil
	}
	value := reflect.ValueOf(port).Elem()
	if value.Kind() != reflect.Struct {
		return nil
	}
	field := value.FieldByName("handler")
	if !field.IsValid() || field.Kind() != reflect.Ptr || field.IsNil() {
		return nil
	}
	return unsafe.Pointer(field.Pointer())
}

func queryJACKTransport(client *jacklib.Client) (jackTransport, bool) {
	handle := jackClientHandle(client)
	if handle == nil {
		return jackTransport{}, false
	}
	var raw C.pw_jack_transport
	if C.pw_jack_query_transport(handle, &raw) == 0 {
		return jackTransport{}, false
	}
	return jackTransport{
		State:        int(raw.state),
		Valid:        uint32(raw.valid),
		Frame:        uint32(raw.frame),
		FrameRate:    uint32(raw.frame_rate),
		Bar:          int32(raw.bar),
		Beat:         int32(raw.beat),
		Tick:         int32(raw.tick),
		BeatsPerBar:  float32(raw.beats_per_bar),
		BeatType:     float32(raw.beat_type),
		TicksPerBeat: float64(raw.ticks_per_beat),
		Tempo:        float64(raw.beats_per_minute),
		TickDouble:   float64(raw.tick_double),
	}, true
}

func setJACKPortLatency(port *jacklib.Port, latency uint32) {
	handle := jackPortHandle(port)
	if handle == nil {
		return
	}
	C.pw_jack_set_port_latency(handle, C.uint32_t(latency))
}
