#pragma once

#include <stdbool.h>
#include <stdint.h>

#include "clap/entry.h"
#include "clap/plugin.h"
#include "clap/process.h"
#include "clap/factory/plugin-factory.h"
#include "clap/ext/audio-ports.h"
#include "clap/ext/note-ports.h"
#include "clap/ext/gui.h"
#include "clap/ext/timer-support.h"
#include "clap/ext/thread-check.h"
#include "clap/ext/params.h"
#include "clap/ext/state.h"
#include "clap/ext/latency.h"
#include "clap/ext/tail.h"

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

// GUI host requests. request_resize stores the size and returns true when it
// is plausible; the GUI event loop applies it later.
int pw_host_take_gui_resize(pw_host *host, uint32_t *width, uint32_t *height);
int pw_host_take_gui_show(pw_host *host);
int pw_host_take_gui_hide(pw_host *host);
int pw_host_take_gui_closed(pw_host *host, bool *was_destroyed);

// Host timers. Plugins register periodic timers from the main thread; the
// host calls pw_plugin_on_timer for each due timer from its main loop.
#define PW_MAX_HOST_TIMERS 16
int pw_host_take_due_timers(pw_host *host, uint32_t *ids, int max);

// Audio-thread marker used by clap.thread-check. The JACK process callback
// enters this around the plugin calls; stop_processing is also called from
// that callback, not from the host main thread.
int pw_audio_thread_enter(void);
void pw_audio_thread_leave(int previous);
int pw_audio_thread_is_active(void);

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
void pw_plugin_on_timer(const clap_plugin_t *plugin, uint32_t timer_id);

uint32_t pw_audio_ports_count(const clap_plugin_t *plugin, bool is_input);
bool pw_audio_ports_get(const clap_plugin_t *plugin, uint32_t index, bool is_input,
                        clap_audio_port_info_t *info);
uint32_t pw_note_ports_count(const clap_plugin_t *plugin, bool is_input);
bool pw_note_ports_get(const clap_plugin_t *plugin, uint32_t index, bool is_input,
                       clap_note_port_info_t *info);
const char *pw_string_or_null(const char *value);

// Parameter extension. Values are plain values in [min_value, max_value]; the
// Go layer converts them to the normalized values VST2 uses.
typedef struct pw_clap_param_info {
	clap_id id;
	uint32_t flags;
	double min_value;
	double max_value;
	double default_value;
	char name[CLAP_NAME_SIZE];
	char module[CLAP_PATH_SIZE];
} pw_clap_param_info;

uint32_t pw_plugin_param_count(const clap_plugin_t *plugin);
bool pw_plugin_param_info(const clap_plugin_t *plugin, uint32_t index,
                          pw_clap_param_info *info);
bool pw_plugin_param_get_value(const clap_plugin_t *plugin, clap_id id,
                               double *value);
bool pw_plugin_param_value_to_text(const clap_plugin_t *plugin, clap_id id,
                                   double value, char *buffer, uint32_t capacity);

// GUI extension. The caller passes the windowing API string ("x11") and an
// X11 window id where applicable.
int pw_gui_available(const clap_plugin_t *plugin);
bool pw_gui_get_preferred_api(const clap_plugin_t *plugin, const char **api, bool *is_floating);
bool pw_gui_is_api_supported(const clap_plugin_t *plugin, const char *api, bool is_floating);
bool pw_gui_create(const clap_plugin_t *plugin, const char *api, bool is_floating);
void pw_gui_destroy(const clap_plugin_t *plugin);
bool pw_gui_set_scale(const clap_plugin_t *plugin, double scale);
bool pw_gui_get_size(const clap_plugin_t *plugin, uint32_t *width, uint32_t *height);
bool pw_gui_can_resize(const clap_plugin_t *plugin);
bool pw_gui_adjust_size(const clap_plugin_t *plugin, uint32_t *width, uint32_t *height);
bool pw_gui_set_size(const clap_plugin_t *plugin, uint32_t width, uint32_t height);
bool pw_gui_set_parent(const clap_plugin_t *plugin, const char *api, clap_xwnd window);
bool pw_gui_set_transient(const clap_plugin_t *plugin, const char *api, clap_xwnd window);
void pw_gui_suggest_title(const clap_plugin_t *plugin, const char *title);
bool pw_gui_show(const clap_plugin_t *plugin);
bool pw_gui_hide(const clap_plugin_t *plugin);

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
int pw_event_list_push_param_value(pw_event_list *list, uint32_t time, clap_id param_id,
                                   double value);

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
