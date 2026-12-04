#pragma once

#include <stdbool.h>
#include <stddef.h>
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

// This header is the C side of the lib/clap package. CLAP exposes its API
// through function pointer tables, which Go cannot call directly, so every
// call goes through a small C function. All exported symbols use the pwclap_
// prefix so this package can be linked together with format/clap (pw_).

// ---------------------------------------------------------------------------
// Loader and factory
// ---------------------------------------------------------------------------

void *pwclap_dlopen(const char *path, char *error_buffer, size_t error_capacity);
const clap_plugin_entry_t *pwclap_dlsym_entry(void *handle, char *error_buffer,
                                              size_t error_capacity);
int pwclap_dlclose(void *handle);

int pwclap_entry_init(const clap_plugin_entry_t *entry, const char *path);
void pwclap_entry_deinit(const clap_plugin_entry_t *entry);
const clap_plugin_factory_t *pwclap_entry_factory(const clap_plugin_entry_t *entry,
                                                  const char *factory_id);

uint32_t pwclap_factory_plugin_count(const clap_plugin_factory_t *factory);
const clap_plugin_descriptor_t *pwclap_factory_plugin_descriptor(
	const clap_plugin_factory_t *factory, uint32_t index);
const char *pwclap_descriptor_feature(const clap_plugin_descriptor_t *descriptor,
                                      uint32_t index);
const clap_plugin_t *pwclap_factory_create_plugin(const clap_plugin_factory_t *factory,
                                                  const clap_host_t *host,
                                                  const char *plugin_id);

// ---------------------------------------------------------------------------
// Host
// ---------------------------------------------------------------------------

typedef struct pwclap_host pwclap_host;

pwclap_host *pwclap_host_new(void);
void pwclap_host_free(pwclap_host *host);
const clap_host_t *pwclap_host_iface(const pwclap_host *host);

int pwclap_host_take_restart(pwclap_host *host);
int pwclap_host_take_process(pwclap_host *host);
int pwclap_host_take_callback(pwclap_host *host);

int pwclap_host_take_gui_resize(pwclap_host *host, uint32_t *width, uint32_t *height);
int pwclap_host_take_gui_show(pwclap_host *host);
int pwclap_host_take_gui_hide(pwclap_host *host);
int pwclap_host_take_gui_closed(pwclap_host *host, bool *was_destroyed);
int pwclap_host_take_gui_resize_hints(pwclap_host *host);

uint32_t pwclap_host_take_param_rescan(pwclap_host *host);
int pwclap_host_take_param_flush(pwclap_host *host);

typedef struct pwclap_param_clear {
	clap_id  id;
	uint32_t flags;
} pwclap_param_clear;

int pwclap_host_take_param_clear(pwclap_host *host, pwclap_param_clear *out, int max);
int pwclap_host_take_state_dirty(pwclap_host *host);
int pwclap_host_take_latency_changed(pwclap_host *host);
int pwclap_host_take_tail_changed(pwclap_host *host);
uint32_t pwclap_host_take_audio_ports_rescan(pwclap_host *host);
uint32_t pwclap_host_take_note_ports_rescan(pwclap_host *host);

#define PWCLAP_MAX_HOST_TIMERS 16
int pwclap_host_take_due_timers(pwclap_host *host, uint32_t *ids, int max);

int pwclap_audio_thread_enter(void);
void pwclap_audio_thread_leave(int previous);
int pwclap_audio_thread_is_active(void);

// ---------------------------------------------------------------------------
// Plugin lifecycle and ports
// ---------------------------------------------------------------------------

bool pwclap_plugin_init(const clap_plugin_t *plugin);
void pwclap_plugin_destroy(const clap_plugin_t *plugin);
bool pwclap_plugin_activate(const clap_plugin_t *plugin, double sample_rate,
                            uint32_t min_frames, uint32_t max_frames);
void pwclap_plugin_deactivate(const clap_plugin_t *plugin);
bool pwclap_plugin_start_processing(const clap_plugin_t *plugin);
void pwclap_plugin_stop_processing(const clap_plugin_t *plugin);
void pwclap_plugin_reset(const clap_plugin_t *plugin);
const void *pwclap_plugin_get_extension(const clap_plugin_t *plugin, const char *id);
void pwclap_plugin_on_main_thread(const clap_plugin_t *plugin);
void pwclap_plugin_on_timer(const clap_plugin_t *plugin, uint32_t timer_id);

uint32_t pwclap_plugin_audio_ports_count(const clap_plugin_t *plugin, bool is_input);
bool pwclap_plugin_audio_ports_get(const clap_plugin_t *plugin, uint32_t index,
                                   bool is_input, clap_audio_port_info_t *info);
uint32_t pwclap_plugin_note_ports_count(const clap_plugin_t *plugin, bool is_input);
bool pwclap_plugin_note_ports_get(const clap_plugin_t *plugin, uint32_t index,
                                  bool is_input, clap_note_port_info_t *info);

uint32_t pwclap_plugin_latency(const clap_plugin_t *plugin);
uint32_t pwclap_plugin_tail(const clap_plugin_t *plugin);
int pwclap_plugin_has_gui(const clap_plugin_t *plugin);

// ---------------------------------------------------------------------------
// Parameters
// ---------------------------------------------------------------------------

typedef struct pwclap_param_info {
	clap_id  id;
	uint32_t flags;
	double   min_value;
	double   max_value;
	double   default_value;
	char     name[CLAP_NAME_SIZE];
	char     module[CLAP_PATH_SIZE];
} pwclap_param_info;

int pwclap_plugin_has_params(const clap_plugin_t *plugin);
uint32_t pwclap_plugin_param_count(const clap_plugin_t *plugin);
bool pwclap_plugin_param_info(const clap_plugin_t *plugin, uint32_t index,
                              pwclap_param_info *info);
bool pwclap_plugin_param_get_value(const clap_plugin_t *plugin, clap_id id,
                                   double *value);
bool pwclap_plugin_param_value_to_text(const clap_plugin_t *plugin, clap_id id,
                                       double value, char *buffer, uint32_t capacity);
bool pwclap_plugin_param_text_to_value(const clap_plugin_t *plugin, clap_id id,
                                       const char *text, double *value);

// ---------------------------------------------------------------------------
// State
// ---------------------------------------------------------------------------

#define PWCLAP_MAX_STATE_SIZE ((size_t)64 * 1024 * 1024)

int pwclap_plugin_has_state(const clap_plugin_t *plugin);
int pwclap_plugin_state_save(const clap_plugin_t *plugin, uint8_t **data, size_t *size);
int pwclap_plugin_state_load(const clap_plugin_t *plugin, const uint8_t *data, size_t size);

// ---------------------------------------------------------------------------
// Transport, events and processing
// ---------------------------------------------------------------------------

typedef struct pwclap_transport {
	uint32_t flags;
	int64_t  song_pos_beats;
	int64_t  song_pos_seconds;
	double   tempo;
	double   tempo_inc;
	int64_t  loop_start_beats;
	int64_t  loop_end_beats;
	int64_t  loop_start_seconds;
	int64_t  loop_end_seconds;
	int64_t  bar_start;
	int32_t  bar_number;
	uint16_t tsig_num;
	uint16_t tsig_denom;
} pwclap_transport;

typedef struct pwclap_event_info {
	uint32_t time;
	uint16_t space_id;
	uint16_t event_type;
	uint32_t flags;
	int32_t  note_id;
	int16_t  port_index;
	int16_t  channel;
	int16_t  key;
	int32_t  expression_id;
	clap_id  param_id;
	double   value;
	uint32_t midi2[4];
	uint32_t data_size;
	pwclap_transport transport;
} pwclap_event_info;

typedef struct pwclap_event_list pwclap_event_list;

bool pwclap_plugin_params_flush(const clap_plugin_t *plugin, pwclap_event_list *in,
                                pwclap_event_list *out);

pwclap_event_list *pwclap_event_list_new(uint32_t capacity);
void pwclap_event_list_free(pwclap_event_list *list);
void pwclap_event_list_clear(pwclap_event_list *list);
uint32_t pwclap_event_list_size(const pwclap_event_list *list);
int pwclap_event_list_get_info(const pwclap_event_list *list, uint32_t index,
                               pwclap_event_info *info);
uint32_t pwclap_event_list_get_data(const pwclap_event_list *list, uint32_t index,
                                    uint8_t *data, uint32_t capacity);
int pwclap_event_list_push(pwclap_event_list *list, const pwclap_event_info *info,
                           const uint8_t *data, uint32_t data_size);
const clap_input_events_t *pwclap_event_list_input(const pwclap_event_list *list);
const clap_output_events_t *pwclap_event_list_output(const pwclap_event_list *list);

int32_t pwclap_plugin_process(const clap_plugin_t *plugin,
                              int64_t steady_time,
                              uint32_t frames,
                              const pwclap_transport *transport,
                              const uint32_t *in_port_channels,
                              const uint32_t *out_port_channels,
                              uint32_t in_port_count,
                              uint32_t out_port_count,
                              float **in_data32,
                              float **out_data32,
                              double **in_data64,
                              double **out_data64,
                              pwclap_event_list *in_events,
                              pwclap_event_list *out_events);

// ---------------------------------------------------------------------------
// GUI
// ---------------------------------------------------------------------------

typedef struct pwclap_gui_resize_hints {
	bool     can_resize_horizontally;
	bool     can_resize_vertically;
	bool     preserve_aspect_ratio;
	uint32_t aspect_ratio_width;
	uint32_t aspect_ratio_height;
} pwclap_gui_resize_hints;

int pwclap_gui_available(const clap_plugin_t *plugin);
bool pwclap_gui_get_preferred_api(const clap_plugin_t *plugin, const char **api,
                                  bool *is_floating);
bool pwclap_gui_is_api_supported(const clap_plugin_t *plugin, const char *api,
                                 bool is_floating);
bool pwclap_gui_create(const clap_plugin_t *plugin, const char *api, bool is_floating);
void pwclap_gui_destroy(const clap_plugin_t *plugin);
bool pwclap_gui_set_scale(const clap_plugin_t *plugin, double scale);
bool pwclap_gui_get_size(const clap_plugin_t *plugin, uint32_t *width, uint32_t *height);
bool pwclap_gui_can_resize(const clap_plugin_t *plugin);
bool pwclap_gui_get_resize_hints(const clap_plugin_t *plugin,
                                 pwclap_gui_resize_hints *hints);
bool pwclap_gui_adjust_size(const clap_plugin_t *plugin, uint32_t *width, uint32_t *height);
bool pwclap_gui_set_size(const clap_plugin_t *plugin, uint32_t width, uint32_t height);
bool pwclap_gui_set_parent(const clap_plugin_t *plugin, const char *api, clap_xwnd window);
bool pwclap_gui_set_transient(const clap_plugin_t *plugin, const char *api,
                              clap_xwnd window);
void pwclap_gui_suggest_title(const clap_plugin_t *plugin, const char *title);
bool pwclap_gui_show(const clap_plugin_t *plugin);
bool pwclap_gui_hide(const clap_plugin_t *plugin);
