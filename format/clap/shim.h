#pragma once

#include <stdbool.h>
#include <stdint.h>

#include "clap/entry.h"
#include "clap/plugin.h"
#include "clap/process.h"
#include "clap/factory/plugin-factory.h"
#include "clap/ext/audio-ports.h"
#include "clap/ext/note-ports.h"

// The functions below are the C side of the package. CLAP exposes its API
// through function pointer tables, which Go can not call directly, so every
// call goes through a tiny shim.

// pw_dlopen opens a plugin. dlerror is deliberately never consulted:
// pipelined.dev/audio/vst2 frees the string it returns, which corrupts the
// heap when dlopen or dlsym fails (see format/vst2/preflight.go). Callers should
// run Preflight before reaching this point and report a generic error.
void *pw_dlopen(const char *path);
void pw_dlclose(void *handle);

const clap_plugin_entry_t *pw_entry_from_handle(void *handle);
int pw_entry_init(const clap_plugin_entry_t *entry, const char *path);
void pw_entry_deinit(const clap_plugin_entry_t *entry);
const clap_plugin_factory_t *pw_entry_factory(const clap_plugin_entry_t *entry,
                                              const char *factory_id);

uint32_t pw_factory_plugin_count(const clap_plugin_factory_t *factory);
const clap_plugin_descriptor_t *pw_factory_plugin_descriptor(
	const clap_plugin_factory_t *factory, uint32_t index);

const char *pw_descriptor_feature(const clap_plugin_descriptor_t *descriptor,
                                  uint32_t index);

// ---------------------------------------------------------------------------
// Host, instance lifecycle, ports, events and processing
// ---------------------------------------------------------------------------

// pw_host is the C side of the host object. The plugin receives the embedded
// clap_host_t and the host keeps the request flags the plugin sets from any
// thread.
typedef struct pw_host pw_host;

pw_host *pw_host_new(void);
void pw_host_free(pw_host *host);
const clap_host_t *pw_host_iface(const pw_host *host);

// The take_* functions atomically clear and return one of the host request
// flags. They are called from the main thread.
int pw_host_take_restart(pw_host *host);
int pw_host_take_process(pw_host *host);
int pw_host_take_callback(pw_host *host);

const clap_plugin_t *pw_factory_create_plugin(const clap_plugin_factory_t *factory,
                                             const clap_host_t *host,
                                             const char *plugin_id);

bool pw_plugin_init(const clap_plugin_t *plugin);
void pw_plugin_destroy(const clap_plugin_t *plugin);
bool pw_plugin_activate(const clap_plugin_t *plugin, double sample_rate,
                        uint32_t min_frames, uint32_t max_frames);
void pw_plugin_deactivate(const clap_plugin_t *plugin);
bool pw_plugin_start_processing(const clap_plugin_t *plugin);
void pw_plugin_stop_processing(const clap_plugin_t *plugin);
void pw_plugin_reset(const clap_plugin_t *plugin);
const void *pw_plugin_get_extension(const clap_plugin_t *plugin, const char *id);
void pw_plugin_on_main_thread(const clap_plugin_t *plugin);

uint32_t pw_audio_ports_count(const clap_plugin_t *plugin, bool is_input);
bool pw_audio_ports_get(const clap_plugin_t *plugin, uint32_t index, bool is_input,
                        clap_audio_port_info_t *info);
uint32_t pw_note_ports_count(const clap_plugin_t *plugin, bool is_input);
bool pw_note_ports_get(const clap_plugin_t *plugin, uint32_t index, bool is_input,
                       clap_note_port_info_t *info);
const char *pw_string_or_null(const char *value);

// pw_event_list is a fixed capacity list of deep copied CLAP events. It is
// used both as the input event list handed to the plugin and as the sink the
// plugin pushes output events into.
typedef struct pw_event_list pw_event_list;

pw_event_list *pw_event_list_new(uint32_t capacity);
void pw_event_list_free(pw_event_list *list);
void pw_event_list_clear(pw_event_list *list);
uint32_t pw_event_list_size(const pw_event_list *list);
const clap_event_header_t *pw_event_list_get(const pw_event_list *list, uint32_t index);
int pw_event_list_push_copy(pw_event_list *list, const clap_event_header_t *event);
int pw_event_list_push_midi(pw_event_list *list, uint32_t time, uint16_t port_index,
                            const uint8_t *data, uint32_t size);

const clap_input_events_t *pw_event_list_input(const pw_event_list *list);
const clap_output_events_t *pw_event_list_output(const pw_event_list *list);

// pw_event_midi_size returns the number of bytes the event encodes as MIDI,
// or 0 when the event has no MIDI representation.
uint32_t pw_event_midi_size(const clap_event_header_t *event);
// pw_event_to_midi writes the MIDI encoding of the event into out. It returns
// the number of bytes written, or 0 when the event has no MIDI representation
// or the buffer is too small.
uint32_t pw_event_to_midi(const clap_event_header_t *event, uint8_t *out, uint32_t capacity);

// pw_plugin_process builds the clap_process_t around flat channel buffers and
// calls plugin->process. The channel arrays are laid out per port, matching
// the port counts in in_port_channels and out_port_channels.
int32_t pw_plugin_process(const clap_plugin_t *plugin,
                          int64_t steady_time,
                          uint32_t frames,
                          const clap_event_transport_t *transport,
                          const uint32_t *in_port_channels,
                          const uint32_t *out_port_channels,
                          uint32_t in_port_count,
                          uint32_t out_port_count,
                          float **in_data,
                          float **out_data,
                          pw_event_list *in_events,
                          pw_event_list *out_events);
