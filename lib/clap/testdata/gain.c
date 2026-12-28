/*
 * A native CLAP plugin used by the lib/clap tests.
 *
 * The default build exposes one stereo effect with parameters, state,
 * latency/tail, a timer, X11 GUI callbacks, audio processing and event echo.
 * Compile with the PWCLAP_* macros below for the error and edge-case variants
 * used by the test suite.
 *
 * Build (Linux):
 *   cc -std=c11 -shared -fPIC -Wall -Wextra -Werror \
 *      -I../include -o gain.clap gain.c
 */
#include <math.h>
#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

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

#ifndef PWCLAP_BUNDLED
#define PWCLAP_BUNDLED 0
#endif
#ifndef PWCLAP_FAIL_SECOND
#define PWCLAP_FAIL_SECOND 0
#endif
#ifndef PWCLAP_MULTI_PORT
#define PWCLAP_MULTI_PORT 0
#endif
#ifndef PWCLAP_AUDIO_IN_CHANNELS
#define PWCLAP_AUDIO_IN_CHANNELS 2
#endif
#ifndef PWCLAP_AUDIO_OUT_CHANNELS
#define PWCLAP_AUDIO_OUT_CHANNELS 2
#endif
#ifndef PWCLAP_PARAM_STEP
#define PWCLAP_PARAM_STEP 0
#endif
#ifndef PWCLAP_NO_AUDIO
#define PWCLAP_NO_AUDIO 0
#endif
#ifndef PWCLAP_NO_PARAMS
#define PWCLAP_NO_PARAMS 0
#endif
#ifndef PWCLAP_NO_STATE
#define PWCLAP_NO_STATE 0
#endif
#ifndef PWCLAP_NO_GUI
#define PWCLAP_NO_GUI 0
#endif

#ifndef PWCLAP_NO_VERSION
#define PWCLAP_NO_VERSION 0
#endif
#ifndef PWCLAP_NO_64
#define PWCLAP_NO_64 0
#endif
#ifndef PWCLAP_PARTIAL_64
#define PWCLAP_PARTIAL_64 0
#endif
#ifndef PWCLAP_NO_TIMER
#define PWCLAP_NO_TIMER 0
#endif
#ifndef PWCLAP_BAD_INIT
#define PWCLAP_BAD_INIT 0
#endif
#ifndef PWCLAP_BAD_ENTRY
#define PWCLAP_BAD_ENTRY 0
#endif
#ifndef PWCLAP_BAD_SECOND_DESCRIPTOR
#define PWCLAP_BAD_SECOND_DESCRIPTOR 0
#endif
#ifndef PWCLAP_STATE_FAIL
#define PWCLAP_STATE_FAIL 0
#endif
#ifndef PWCLAP_GUI_SHOW_FAIL
#define PWCLAP_GUI_SHOW_FAIL 0
#endif
#ifndef PWCLAP_GUI_PREFER_FLOATING
#define PWCLAP_GUI_PREFER_FLOATING 0
#endif
#ifndef PWCLAP_GUI_CLOSED_ON_HIDE
#define PWCLAP_GUI_CLOSED_ON_HIDE 0
#endif
#ifndef PWCLAP_GUI_CLOSED_ON_SHOW
#define PWCLAP_GUI_CLOSED_ON_SHOW 0
#endif
#ifndef PWCLAP_GUI_SHOW_FAIL_TIMES
#define PWCLAP_GUI_SHOW_FAIL_TIMES 0
#endif
#ifndef PWCLAP_GUI_CLOSED_DESTROYED
#define PWCLAP_GUI_CLOSED_DESTROYED 0
#endif
#ifndef PWCLAP_GUI_API
/* The windowing API the fixture advertises. Tests build a non-X11 variant to
 * check that format/clap separates clap.gui from X11 editor support (X-26). */
#define PWCLAP_GUI_API CLAP_WINDOW_API_X11
#endif
#ifndef PWCLAP_RETURN_STATUS
#define PWCLAP_RETURN_STATUS CLAP_PROCESS_CONTINUE
#endif
#ifndef PWCLAP_NOTE_DIALECT_CLAP_ONLY
#define PWCLAP_NOTE_DIALECT_CLAP_ONLY 0
#endif
#ifndef PWCLAP_NOTE_ECHO_CLAP_ONLY
#define PWCLAP_NOTE_ECHO_CLAP_ONLY 0
#endif
#ifndef PWCLAP_LONG_NAMES
#define PWCLAP_LONG_NAMES 0
#endif
#ifndef PWCLAP_ENTRY_TRACE
#define PWCLAP_ENTRY_TRACE 0
#endif
#ifndef PWCLAP_PROCESS_ERROR_AFTER
#define PWCLAP_PROCESS_ERROR_AFTER 0
#endif
#ifndef PWCLAP_THREAD_TRACE
#define PWCLAP_THREAD_TRACE 0
#endif

static const char *const gain_features[] = {
	"audio-effect",
	"stereo",
	"utility",
	NULL,
};

#if PWCLAP_BUNDLED
static const char *const synth_features[] = {
	"instrument",
	"synthesizer",
	NULL,
};
#endif

static const char *const gain_name =
#if PWCLAP_LONG_NAMES
	"Gain with a deliberately long display name that still fits in a descriptor";
#else
	"Gain";
#endif

static const char *const gain_vendor =
#if PWCLAP_LONG_NAMES
	"nyarla test vendor with a long name";
#else
	"nyarla";
#endif

static const clap_plugin_descriptor_t gain_descriptor = {
	.clap_version = CLAP_VERSION_INIT,
	.id = "jp.nyarla.plugwith.gain",
	.name = gain_name,
	.vendor = gain_vendor,
	.url = "https://example.com/plugwith",
	.manual_url = "https://example.com/plugwith/manual",
	.support_url = "https://example.com/plugwith/support",
#if PWCLAP_NO_VERSION
	.version = NULL,
#else
	.version = "1.2.3",
#endif
	.description = "plugwith CLAP test plugin",
	.features = gain_features,
};

#if PWCLAP_BUNDLED
static const clap_plugin_descriptor_t synth_descriptor = {
	.clap_version = CLAP_VERSION_INIT,
	.id = "jp.nyarla.plugwith.synth",
	.name = "Synth",
	.vendor = "nyarla",
	.version = "0.1.0",
	.description = "bundled CLAP test instrument",
	.features = synth_features,
};
#endif

typedef struct gain_plugin {
	clap_plugin_t       plugin;
	const clap_host_t  *host;

	double params[11];
	bool   extra_param;
	bool   drop_last_param;
	uint32_t host_flags;
	int      timer_ticks;
	int      main_thread_calls;
	int      process_count;
	double   last_steady_time;
	double   last_tempo;
	uint32_t last_transport_flags;

	clap_id timer_id;
	int     gui_show_failures;
	bool    gui_created;
	bool    gui_floating;
	uint32_t gui_width;
	uint32_t gui_height;
	uintptr_t gui_parent;
	char    title[128];
} gain_plugin;

static gain_plugin *gain_of(const clap_plugin_t *plugin) {
	return (gain_plugin *)plugin->plugin_data;
}

#if PWCLAP_THREAD_TRACE
#include <pthread.h>
// gain_thread_trace appends the OS thread that ran a lifecycle callback and
// what clap.thread-check reported at that moment. Tests use the trace to
// verify that a host keeps every main-thread callback on one OS thread.
static void gain_thread_trace(const char *event, const clap_host_t *host) {
	const char *path = getenv("PWCLAP_THREAD_TRACE");
	if (path == NULL || path[0] == '\0') {
		return;
	}
	int main_ok = -1;
	int audio_ok = -1;
	if (host != NULL && host->get_extension != NULL) {
		const clap_host_thread_check_t *check =
			(const clap_host_thread_check_t *)host->get_extension(
				host, CLAP_EXT_THREAD_CHECK);
		if (check != NULL) {
			if (check->is_main_thread != NULL) {
				main_ok = check->is_main_thread(host) ? 1 : 0;
			}
			if (check->is_audio_thread != NULL) {
				audio_ok = check->is_audio_thread(host) ? 1 : 0;
			}
		}
	}
	FILE *file = fopen(path, "a");
	if (file == NULL) {
		return;
	}
	fprintf(file, "%s %llu %d %d\n", event,
	        (unsigned long long)pthread_self(), main_ok, audio_ok);
	fclose(file);
}
#define GAIN_THREAD_TRACE(event, host) gain_thread_trace((event), (host))
#else
#define GAIN_THREAD_TRACE(event, host) ((void)(event), (void)(host))
#endif

// gain_rejects_rate reports whether PWCLAP_REJECT_SAMPLE_RATE lists the
// sample rate. The value is a comma separated list of rates, so a test can
// make activate fail for the new rate and for the previous-rate fallback.
static bool gain_rejects_rate(double sample_rate) {
	const char *list = getenv("PWCLAP_REJECT_SAMPLE_RATE");
	if (list == NULL || list[0] == '\0') {
		return false;
	}
	const char *cursor = list;
	while (*cursor != '\0') {
		char *end = NULL;
		double rate = strtod(cursor, &end);
		if (end == cursor) {
			break;
		}
		if (rate == sample_rate) {
			return true;
		}
		cursor = end;
		if (*cursor == ',') {
			cursor++;
		}
	}
	return false;
}

#if !PWCLAP_BAD_INIT
static uint32_t gain_host_flags(const clap_host_t *host) {
	uint32_t flags = 0;
	if (host == NULL || host->get_extension == NULL) {
		return flags;
	}
	if (host->get_extension(host, CLAP_EXT_THREAD_CHECK) != NULL) {
		flags |= 1u << 0;
	}
	if (host->get_extension(host, CLAP_EXT_TIMER_SUPPORT) != NULL) {
		flags |= 1u << 3;
	}
	if (host->get_extension(host, CLAP_EXT_PARAMS) != NULL &&
	    host->get_extension(host, CLAP_EXT_STATE) != NULL &&
	    host->get_extension(host, CLAP_EXT_LATENCY) != NULL &&
	    host->get_extension(host, CLAP_EXT_TAIL) != NULL) {
		flags |= 1u << 4;
	}
	if (host->get_extension(host, CLAP_EXT_GUI) != NULL) {
		flags |= 1u << 5;
	}
	if (host->get_extension(host, CLAP_EXT_AUDIO_PORTS) != NULL &&
	    host->get_extension(host, CLAP_EXT_NOTE_PORTS) != NULL) {
		flags |= 1u << 6;
	}
	const clap_host_thread_check_t *thread_check =
		(const clap_host_thread_check_t *)host->get_extension(host, CLAP_EXT_THREAD_CHECK);
	if (thread_check != NULL && thread_check->is_main_thread != NULL &&
	    thread_check->is_main_thread(host)) {
		flags |= 1u << 1;
	}
	return flags;
}
#endif

static void gain_set_defaults(gain_plugin *p) {
	memset(p->params, 0, sizeof(p->params));
	p->params[0] = 0.0;  /* 1: Gain */
	p->params[1] = 0.0;  /* 2: Mode */
	p->params[2] = 0.0;  /* 3: Readonly */
	p->params[3] = 0.0;  /* 4: Bypass */
	p->params[4] = 0.0;  /* 5: Ticks */
	p->params[5] = 0.0;  /* 6: Host flags */
	p->params[6] = 0.0;  /* 7: Steady time */
	p->params[7] = 0.0;  /* 8: Tempo */
	p->params[8] = 0.0;  /* 9: Transport flags */
	p->params[9] = 0.0;  /* 10: Main thread calls */
}

static bool gain_init(const clap_plugin_t *plugin) {
#if PWCLAP_BAD_INIT
	(void)plugin;
	return false;
#else
	gain_plugin *p = gain_of(plugin);
	GAIN_THREAD_TRACE("init", p->host);
	p->host_flags = gain_host_flags(p->host);
#if !PWCLAP_NO_TIMER
	const clap_host_timer_support_t *timer =
		(const clap_host_timer_support_t *)p->host->get_extension(
			p->host, CLAP_EXT_TIMER_SUPPORT);
	if (timer != NULL && timer->register_timer != NULL &&
	    timer->register_timer(p->host, 10, &p->timer_id)) {
		p->host_flags |= 1u << 3;
	}
#endif
	p->params[5] = (double)p->host_flags;
	return true;
#endif
}

static void gain_destroy(const clap_plugin_t *plugin) {
	gain_plugin *p = gain_of(plugin);
	GAIN_THREAD_TRACE("destroy", p->host);
#if !PWCLAP_NO_TIMER
	const clap_host_timer_support_t *timer =
		(const clap_host_timer_support_t *)p->host->get_extension(
			p->host, CLAP_EXT_TIMER_SUPPORT);
	if (timer != NULL && timer->unregister_timer != NULL && p->timer_id != 0) {
		timer->unregister_timer(p->host, p->timer_id);
	}
#endif
	free(p);
}

static bool gain_activate(const clap_plugin_t *plugin, double sample_rate,
                          uint32_t min_frames, uint32_t max_frames) {
	gain_plugin *p = gain_of(plugin);
	const clap_host_t *host = p->host;
	GAIN_THREAD_TRACE("activate", host);
	if (gain_rejects_rate(sample_rate)) {
		return false;
	}
	if (host != NULL && host->get_extension != NULL) {
		const clap_host_params_t *params =
			(const clap_host_params_t *)host->get_extension(host, CLAP_EXT_PARAMS);
		if (params != NULL) {
			if (getenv("PWCLAP_PARAM_EXTRA") != NULL) {
				p->extra_param = true;
				if (params->rescan != NULL) {
					params->rescan(host, CLAP_PARAM_RESCAN_ALL);
				}
			}
			if (params->rescan != NULL) {
				params->rescan(host, CLAP_PARAM_RESCAN_VALUES);
			}
			if (params->clear != NULL) {
				params->clear(host, 2, CLAP_PARAM_CLEAR_ALL);
			}
			if (params->request_flush != NULL) {
				params->request_flush(host);
			}
		}
		const clap_host_state_t *state =
			(const clap_host_state_t *)host->get_extension(host, CLAP_EXT_STATE);
		if (state != NULL && state->mark_dirty != NULL) {
			state->mark_dirty(host);
		}
		const clap_host_latency_t *latency =
			(const clap_host_latency_t *)host->get_extension(host, CLAP_EXT_LATENCY);
		if (latency != NULL && latency->changed != NULL) {
			latency->changed(host);
		}
		const clap_host_audio_ports_t *audio_ports =
			(const clap_host_audio_ports_t *)host->get_extension(host,
			                                                    CLAP_EXT_AUDIO_PORTS);
		if (audio_ports != NULL && audio_ports->rescan != NULL) {
			audio_ports->rescan(host, CLAP_AUDIO_PORTS_RESCAN_NAMES);
		}
		const clap_host_note_ports_t *note_ports =
			(const clap_host_note_ports_t *)host->get_extension(host,
			                                                   CLAP_EXT_NOTE_PORTS);
		if (note_ports != NULL && note_ports->rescan != NULL) {
			note_ports->rescan(host, CLAP_NOTE_PORTS_RESCAN_NAMES);
		}
		if (host->request_process != NULL) {
			host->request_process(host);
		}
		if (host->request_callback != NULL) {
			host->request_callback(host);
		}
		if (host->request_restart != NULL) {
			host->request_restart(host);
		}
	}
	return sample_rate > 0 && min_frames > 0 && max_frames >= min_frames;
}

static void gain_deactivate(const clap_plugin_t *plugin) {
	gain_plugin *p = gain_of(plugin);
	GAIN_THREAD_TRACE("deactivate", p->host);
}

static bool gain_start_processing(const clap_plugin_t *plugin) {
	gain_plugin *p = gain_of(plugin);
	GAIN_THREAD_TRACE("start_processing", p->host);
	return true;
}

static void gain_stop_processing(const clap_plugin_t *plugin) {
	gain_plugin *p = gain_of(plugin);
	GAIN_THREAD_TRACE("stop_processing", p->host);
}

static void gain_reset(const clap_plugin_t *plugin) {
	gain_plugin *p = gain_of(plugin);
	p->process_count = 0;
	p->last_steady_time = 0;
}

/* ------------------------------------------------------------------------- */
/* Parameters                                                                */
/* ------------------------------------------------------------------------- */

#if !PWCLAP_NO_PARAMS
static const char *const gain_param_names[11] = {
	"Gain", "Mode", "Readonly", "Bypass", "Ticks",
	"Host", "Steady", "Tempo", "Transport", "Main",
	"Extra",
};

static const char *const gain_param_modules[11] = {
	"Main", "Main", "Info", "Main", "Info",
	"Info", "Info", "Info", "Info", "Info",
	"Extended",
};

static double gain_param_min(int index) {
	switch (index) {
	case 0: return -20.0;
	case 1: return 0.0;
	case 2: return 0.0;
	case 3: return 0.0;
	case 4: return 0.0;
	case 5: return 0.0;
	case 6: return -1.0e18;
	case 7: return 0.0;
	case 8: return 0.0;
	case 9: return 0.0;
	default: return 0.0;
	}
}

static double gain_param_max(int index) {
	switch (index) {
	case 0: return 20.0;
	case 1: return 2.0;
	case 2: return 1.0;
	case 3: return 1.0;
	case 4: return 1000000.0;
	case 5: return 65535.0;
	case 6: return 1.0e18;
	case 7: return 1000.0;
	case 8: return 255.0;
	case 9: return 1000000.0;
	default: return 1.0;
	}
}

static uint32_t gain_param_flags(int index) {
	switch (index) {
	case 0: return CLAP_PARAM_IS_AUTOMATABLE;
	case 1: return CLAP_PARAM_IS_AUTOMATABLE | CLAP_PARAM_IS_STEPPED | CLAP_PARAM_IS_ENUM;
	case 2: return CLAP_PARAM_IS_READONLY;
	case 3: return CLAP_PARAM_IS_AUTOMATABLE | CLAP_PARAM_IS_STEPPED | CLAP_PARAM_IS_BYPASS;
	case 4: return CLAP_PARAM_IS_READONLY | CLAP_PARAM_IS_STEPPED | CLAP_PARAM_IS_HIDDEN;
	case 5: return CLAP_PARAM_IS_READONLY;
	case 6: return CLAP_PARAM_IS_READONLY;
	case 7: return CLAP_PARAM_IS_READONLY;
	case 8: return CLAP_PARAM_IS_READONLY;
	case 9: return CLAP_PARAM_IS_READONLY | CLAP_PARAM_IS_STEPPED;
	default: return 0;
	}
}

#endif

static double *gain_param_slot(gain_plugin *p, clap_id id) {
	if (id < 1 || id > 11) {
		return NULL;
	}
	return &p->params[id - 1];
}

#if !PWCLAP_NO_PARAMS
static double gain_param_value(gain_plugin *p, clap_id id) {
	switch (id) {
	case 5: return (double)p->timer_ticks;
	case 6: return (double)p->host_flags;
	case 7: return p->last_steady_time;
	case 8: return p->last_tempo;
	case 9: return (double)p->last_transport_flags;
	case 10: return (double)p->main_thread_calls;
	default: {
		double *slot = gain_param_slot(p, id);
		return slot != NULL ? *slot : 0.0;
	}
	}
}

static uint32_t gain_params_count(const clap_plugin_t *plugin) {
	gain_plugin *p = gain_of(plugin);
	GAIN_THREAD_TRACE("params_count", p->host);
	uint32_t count = p->extra_param ? 11 : 10;
	if (p->drop_last_param && count > 0) {
		count--;
	}
	return count;
}

static bool gain_params_get_info(const clap_plugin_t *plugin, uint32_t index,
                                 clap_param_info_t *info) {
	if (info == NULL || index >= gain_params_count(plugin)) {
		return false;
	}
	GAIN_THREAD_TRACE("params_get_info", gain_of(plugin)->host);
	memset(info, 0, sizeof(*info));
	info->id = (clap_id)(index + 1);
	info->flags = gain_param_flags((int)index);
	info->min_value = gain_param_min((int)index);
	info->max_value = gain_param_max((int)index);
	info->default_value = index == 0 || index == 1 || index == 2 || index == 3 ? 0.0
		: gain_param_min((int)index);
	strncpy(info->name, gain_param_names[index], sizeof(info->name) - 1);
	strncpy(info->module, gain_param_modules[index], sizeof(info->module) - 1);
	return true;
}

static bool gain_params_get_value(const clap_plugin_t *plugin, clap_id id,
                                  double *out_value) {
	gain_plugin *p = gain_of(plugin);
	if (out_value == NULL || id < 1 || id > 11) {
		return false;
	}
	GAIN_THREAD_TRACE("params_get_value", p->host);
	*out_value = gain_param_value(p, id);
	return true;
}

static bool gain_params_value_to_text(const clap_plugin_t *plugin, clap_id id,
                                      double value, char *out_buffer,
                                      uint32_t out_buffer_capacity) {
	(void)plugin;
	if (out_buffer == NULL || out_buffer_capacity == 0 || id < 1 || id > 11) {
		return false;
	}
	switch (id) {
	case 1:
		snprintf(out_buffer, out_buffer_capacity, "%+.2f dB", value);
		return true;
	case 2:
		snprintf(out_buffer, out_buffer_capacity, "%s",
		         value >= 1.5 ? "Alternative" : (value >= 0.5 ? "On" : "Off"));
		return true;
	case 3:
		snprintf(out_buffer, out_buffer_capacity, "%s", value >= 0.5 ? "Locked" : "Unlocked");
		return true;
	case 4:
		snprintf(out_buffer, out_buffer_capacity, "%s", value >= 0.5 ? "Bypassed" : "Active");
		return true;
	default:
		snprintf(out_buffer, out_buffer_capacity, "%.0f", value);
		return true;
	}
}

static bool gain_params_text_to_value(const clap_plugin_t *plugin, clap_id id,
                                      const char *text, double *out_value) {
	(void)plugin;
	if (text == NULL || out_value == NULL || id < 1 || id > 11) {
		return false;
	}
	if (id == 2) {
		if (strcmp(text, "Off") == 0) {
			*out_value = 0.0;
			return true;
		}
		if (strcmp(text, "On") == 0) {
			*out_value = 1.0;
			return true;
		}
		if (strcmp(text, "Alternative") == 0) {
			*out_value = 2.0;
			return true;
		}
		return false;
	}
	if (id == 3) {
		*out_value = strcmp(text, "Locked") == 0 ? 1.0 : 0.0;
		return true;
	}
	if (id == 4) {
		*out_value = strcmp(text, "Bypassed") == 0 ? 1.0 : 0.0;
		return true;
	}
	char *end = NULL;
	const double value = strtod(text, &end);
	if (end == text) {
		return false;
	}
	*out_value = value;
	return true;
}

static void gain_params_flush(const clap_plugin_t *plugin,
                              const clap_input_events_t *in,
                              const clap_output_events_t *out) {
	gain_plugin *p = gain_of(plugin);
	if (in != NULL) {
		const uint32_t count = in->size(in);
		for (uint32_t i = 0; i < count; i++) {
			const clap_event_header_t *event = in->get(in, i);
			if (event == NULL) {
				continue;
			}
			if (event->space_id == 0 && event->type == CLAP_EVENT_PARAM_VALUE) {
				const clap_event_param_value_t *param =
					(const clap_event_param_value_t *)event;
				double *slot = gain_param_slot(p, param->param_id);
				if (slot != NULL) {
					*slot = param->value;
				}
			}
			if (out != NULL) {
				out->try_push(out, event);
			}
		}
	}
}

static const clap_plugin_params_t gain_params_ext = {
	.count = gain_params_count,
	.get_info = gain_params_get_info,
	.get_value = gain_params_get_value,
	.value_to_text = gain_params_value_to_text,
	.text_to_value = gain_params_text_to_value,
	.flush = gain_params_flush,
};
#endif

/* ------------------------------------------------------------------------- */
/* Audio ports and note ports                                                */
/* ------------------------------------------------------------------------- */

#if !PWCLAP_NO_AUDIO
static uint32_t gain_audio_ports_count(const clap_plugin_t *plugin, bool is_input) {
	(void)plugin;
#if PWCLAP_MULTI_PORT
	(void)is_input;
	return 2;
#else
	const uint32_t channels = is_input ? PWCLAP_AUDIO_IN_CHANNELS
	                                   : PWCLAP_AUDIO_OUT_CHANNELS;
	return channels > 0 ? 1 : 0;
#endif
}

static bool gain_audio_ports_get(const clap_plugin_t *plugin, uint32_t index,
                                 bool is_input, clap_audio_port_info_t *info) {
	(void)plugin;
	if (info == NULL) {
		return false;
	}
#if PWCLAP_MULTI_PORT
	if (index > 1) {
		return false;
	}
	memset(info, 0, sizeof(*info));
	info->id = (clap_id)((is_input ? 1u : 100u) + index);
	info->channel_count = index == 0 ? 2 : 1;
	info->port_type = index == 0 ? CLAP_PORT_STEREO : CLAP_PORT_MONO;
	info->flags = index == 0 ? CLAP_AUDIO_PORT_IS_MAIN : 0;
	const char *name = index == 0
		? (is_input ? "Input" : "Output")
		: (is_input ? "Mono In" : "Mono Out");
#else
	const uint32_t channels = is_input ? PWCLAP_AUDIO_IN_CHANNELS
	                                   : PWCLAP_AUDIO_OUT_CHANNELS;
	if (index != 0 || channels == 0) {
		return false;
	}
	memset(info, 0, sizeof(*info));
	info->id = (clap_id)(is_input ? 1u : 100u);
	info->channel_count = channels;
	info->port_type = channels == 2 ? CLAP_PORT_STEREO : CLAP_PORT_MONO;
	info->flags = CLAP_AUDIO_PORT_IS_MAIN;
	const char *name = channels == 1
		? (is_input ? "Mono In" : "Mono Out")
		: (is_input ? "Input" : "Output");
#endif
#if !PWCLAP_NO_64
#if PWCLAP_PARTIAL_64
	if (!is_input) {
		info->flags |= CLAP_AUDIO_PORT_SUPPORTS_64BITS;
	}
#else
	info->flags |= CLAP_AUDIO_PORT_SUPPORTS_64BITS;
#endif
#endif
	info->in_place_pair = CLAP_INVALID_ID;
	strncpy(info->name, name, sizeof(info->name) - 1);
	return true;
}

static const clap_plugin_audio_ports_t gain_audio_ports_ext = {
	.count = gain_audio_ports_count,
	.get = gain_audio_ports_get,
};
#endif

static uint32_t gain_note_ports_count(const clap_plugin_t *plugin, bool is_input) {
	(void)plugin;
	(void)is_input;
	return 1;
}

static bool gain_note_ports_get(const clap_plugin_t *plugin, uint32_t index,
                                bool is_input, clap_note_port_info_t *info) {
	(void)plugin;
	if (index != 0 || info == NULL) {
		return false;
	}
	memset(info, 0, sizeof(*info));
	info->id = (clap_id)(is_input ? 10u : 11u);
#if PWCLAP_NOTE_DIALECT_CLAP_ONLY
	info->supported_dialects = CLAP_NOTE_DIALECT_CLAP;
	info->preferred_dialect = CLAP_NOTE_DIALECT_CLAP;
#else
	info->supported_dialects = CLAP_NOTE_DIALECT_CLAP | CLAP_NOTE_DIALECT_MIDI |
	                           CLAP_NOTE_DIALECT_MIDI_MPE | CLAP_NOTE_DIALECT_MIDI2;
	info->preferred_dialect = CLAP_NOTE_DIALECT_MIDI;
#endif
	strncpy(info->name, is_input ? "Note In" : "Note Out", sizeof(info->name) - 1);
	return true;
}

static const clap_plugin_note_ports_t gain_note_ports_ext = {
	.count = gain_note_ports_count,
	.get = gain_note_ports_get,
};

/* ------------------------------------------------------------------------- */
/* State                                                                     */
/* ------------------------------------------------------------------------- */

typedef struct gain_state {
	char     magic[4];
	uint32_t version;
	double   gain;
	double   mode;
	double   readonly;
	double   bypass;
} gain_state;

#if !PWCLAP_NO_STATE
#if !PWCLAP_STATE_FAIL
static void gain_state_write(const clap_ostream_t *stream, const void *data, size_t size) {
	if (stream != NULL && stream->write != NULL) {
		stream->write(stream, data, size);
	}
}

static void gain_state_read(const clap_istream_t *stream, void *data, size_t size) {
	if (stream != NULL && stream->read != NULL) {
		stream->read(stream, data, size);
	}
}

#endif

static bool gain_state_save(const clap_plugin_t *plugin, const clap_ostream_t *stream) {
#if PWCLAP_STATE_FAIL
	(void)plugin;
	(void)stream;
	return false;
#else
	gain_plugin *p = gain_of(plugin);
	gain_state state;
	memcpy(state.magic, "PWC1", 4);
	state.version = 1;
	state.gain = p->params[0];
	state.mode = p->params[1];
	state.readonly = p->params[2];
	state.bypass = p->params[3];
	gain_state_write(stream, &state, sizeof(state));
	return true;
#endif
}

static bool gain_state_load(const clap_plugin_t *plugin, const clap_istream_t *stream) {
#if PWCLAP_STATE_FAIL
	(void)plugin;
	(void)stream;
	return false;
#else
	gain_plugin *p = gain_of(plugin);
	gain_state state;
	memset(&state, 0, sizeof(state));
	gain_state_read(stream, &state, sizeof(state));
	if (memcmp(state.magic, "PWC1", 4) != 0 || state.version != 1) {
		return false;
	}
	p->params[0] = state.gain;
	p->params[1] = state.mode;
	p->params[2] = state.readonly;
	p->params[3] = state.bypass;
	return true;
#endif
}

static const clap_plugin_state_t gain_state_ext = {
	.save = gain_state_save,
	.load = gain_state_load,
};
#endif

static uint32_t gain_latency_get(const clap_plugin_t *plugin) {
	(void)plugin;
	const char *value = getenv("PWCLAP_LATENCY");
	if (value != NULL && value[0] != '\0') {
		return (uint32_t)strtoul(value, NULL, 10);
	}
	return 64;
}

static const clap_plugin_latency_t gain_latency_ext = {
	.get = gain_latency_get,
};

static uint32_t gain_tail_get(const clap_plugin_t *plugin) {
	(void)plugin;
	const char *value = getenv("PWCLAP_TAIL");
	if (value != NULL && value[0] != '\0') {
		return (uint32_t)strtoul(value, NULL, 10);
	}
	return 128;
}

static const clap_plugin_tail_t gain_tail_ext = {
	.get = gain_tail_get,
};

/* ------------------------------------------------------------------------- */
/* GUI                                                                       */
/* ------------------------------------------------------------------------- */

#if !PWCLAP_NO_GUI
static bool gain_gui_is_api_supported(const clap_plugin_t *plugin, const char *api,
                                      bool is_floating) {
	(void)plugin;
	(void)is_floating;
	return api != NULL && strcmp(api, PWCLAP_GUI_API) == 0;
}

static bool gain_gui_get_preferred_api(const clap_plugin_t *plugin, const char **api,
                                       bool *is_floating) {
	(void)plugin;
	if (api == NULL || is_floating == NULL) {
		return false;
	}
	*api = PWCLAP_GUI_API;
#if PWCLAP_GUI_PREFER_FLOATING
	*is_floating = true;
#else
	*is_floating = false;
#endif
	return true;
}

static bool gain_gui_create(const clap_plugin_t *plugin, const char *api, bool is_floating) {
	gain_plugin *p = gain_of(plugin);
	GAIN_THREAD_TRACE("gui_create", p->host);
	if (api == NULL || strcmp(api, PWCLAP_GUI_API) != 0) {
		return false;
	}
	p->gui_created = true;
	p->gui_floating = is_floating;
	p->gui_width = 320;
	p->gui_height = 240;
	return true;
}

static void gain_gui_destroy(const clap_plugin_t *plugin) {
	gain_plugin *p = gain_of(plugin);
	GAIN_THREAD_TRACE("gui_destroy", p->host);
	p->gui_created = false;
	p->gui_parent = 0;
}

static bool gain_gui_set_scale(const clap_plugin_t *plugin, double scale) {
	(void)plugin;
	return scale > 0;
}

static bool gain_gui_get_size(const clap_plugin_t *plugin, uint32_t *width,
                              uint32_t *height) {
	gain_plugin *p = gain_of(plugin);
	GAIN_THREAD_TRACE("gui_get_size", p->host);
	if (width == NULL || height == NULL) {
		return false;
	}
	*width = p->gui_width;
	*height = p->gui_height;
	return true;
}

static bool gain_gui_can_resize(const clap_plugin_t *plugin) {
	gain_plugin *p = gain_of(plugin);
	GAIN_THREAD_TRACE("gui_can_resize", p->host);
	return true;
}

static bool gain_gui_get_resize_hints(const clap_plugin_t *plugin,
                                      clap_gui_resize_hints_t *hints) {
	(void)plugin;
	if (hints == NULL) {
		return false;
	}
	hints->can_resize_horizontally = true;
	hints->can_resize_vertically = true;
	hints->preserve_aspect_ratio = true;
	hints->aspect_ratio_width = 16;
	hints->aspect_ratio_height = 9;
	return true;
}

static bool gain_gui_adjust_size(const clap_plugin_t *plugin, uint32_t *width,
                                 uint32_t *height) {
	gain_plugin *p = gain_of(plugin);
	GAIN_THREAD_TRACE("gui_adjust_size", p->host);
	if (width == NULL || height == NULL) {
		return false;
	}
	if (*width < 100) {
		*width = 100;
	}
	if (*height < 80) {
		*height = 80;
	}
	return true;
}

static bool gain_gui_set_size(const clap_plugin_t *plugin, uint32_t width,
                              uint32_t height) {
	gain_plugin *p = gain_of(plugin);
	GAIN_THREAD_TRACE("gui_set_size", p->host);
	if (width == 0 || height == 0) {
		return false;
	}
	p->gui_width = width;
	p->gui_height = height;
	return true;
}

static bool gain_gui_set_parent(const clap_plugin_t *plugin, const clap_window_t *window) {
	gain_plugin *p = gain_of(plugin);
	GAIN_THREAD_TRACE("gui_set_parent", p->host);
	if (window == NULL || window->api == NULL ||
	    strcmp(window->api, CLAP_WINDOW_API_X11) != 0 || window->x11 == 0) {
		return false;
	}
	p->gui_parent = (uintptr_t)window->x11;
	return true;
}

static bool gain_gui_set_transient(const clap_plugin_t *plugin,
                                   const clap_window_t *window) {
	gain_plugin *p = gain_of(plugin);
	if (window == NULL || window->api == NULL ||
	    strcmp(window->api, CLAP_WINDOW_API_X11) != 0 || window->x11 == 0) {
		return false;
	}
	p->gui_parent = (uintptr_t)window->x11;
	return true;
}

static void gain_gui_suggest_title(const clap_plugin_t *plugin, const char *title) {
	gain_plugin *p = gain_of(plugin);
	if (title != NULL) {
		strncpy(p->title, title, sizeof(p->title) - 1);
		p->title[sizeof(p->title) - 1] = '\0';
	}
}

static bool gain_gui_show(const clap_plugin_t *plugin) {
	gain_plugin *p = gain_of(plugin);
	GAIN_THREAD_TRACE("gui_show", p->host);
#if PWCLAP_GUI_SHOW_FAIL_TIMES
	if (p->gui_show_failures > 0) {
		p->gui_show_failures--;
		return false;
	}
#endif
#if PWCLAP_GUI_SHOW_FAIL
	(void)plugin;
	return false;
#else
	if (!p->gui_created) {
		return false;
	}
	const clap_host_gui_t *gui =
		(const clap_host_gui_t *)p->host->get_extension(p->host, CLAP_EXT_GUI);
	if (gui != NULL) {
		if (gui->resize_hints_changed != NULL) {
			gui->resize_hints_changed(p->host);
		}
		if (gui->request_resize != NULL) {
			gui->request_resize(p->host, 640, 480);
		}
		if (gui->request_show != NULL) {
			gui->request_show(p->host);
		}
#if PWCLAP_GUI_CLOSED_ON_SHOW
		if (gui->closed != NULL) {
			gui->closed(p->host, PWCLAP_GUI_CLOSED_DESTROYED != 0);
		}
#endif
	}
	return true;
#endif
}

static bool gain_gui_hide(const clap_plugin_t *plugin) {
	gain_plugin *p = gain_of(plugin);
	GAIN_THREAD_TRACE("gui_hide", p->host);
	if (!p->gui_created) {
		return false;
	}
	const clap_host_gui_t *gui =
		(const clap_host_gui_t *)p->host->get_extension(p->host, CLAP_EXT_GUI);
	if (gui != NULL) {
		if (gui->request_hide != NULL) {
			gui->request_hide(p->host);
		}
#if PWCLAP_GUI_CLOSED_ON_HIDE
		if (gui->closed != NULL) {
			gui->closed(p->host, PWCLAP_GUI_CLOSED_DESTROYED != 0);
		}
#endif
	}
	return true;
}

static const clap_plugin_gui_t gain_gui_ext = {
	.is_api_supported = gain_gui_is_api_supported,
	.get_preferred_api = gain_gui_get_preferred_api,
	.create = gain_gui_create,
	.destroy = gain_gui_destroy,
	.set_scale = gain_gui_set_scale,
	.get_size = gain_gui_get_size,
	.can_resize = gain_gui_can_resize,
	.get_resize_hints = gain_gui_get_resize_hints,
	.adjust_size = gain_gui_adjust_size,
	.set_size = gain_gui_set_size,
	.set_parent = gain_gui_set_parent,
	.set_transient = gain_gui_set_transient,
	.suggest_title = gain_gui_suggest_title,
	.show = gain_gui_show,
	.hide = gain_gui_hide,
};
#endif

/* ------------------------------------------------------------------------- */
/* Timer                                                                     */
/* ------------------------------------------------------------------------- */

#if !PWCLAP_NO_TIMER
static void gain_on_timer(const clap_plugin_t *plugin, clap_id timer_id) {
	gain_plugin *p = gain_of(plugin);
	(void)timer_id;
	GAIN_THREAD_TRACE("timer", p->host);
	p->timer_ticks++;
	p->params[4] = (double)p->timer_ticks;
	if (p->timer_ticks == 1 && p->host != NULL && p->host->request_callback != NULL) {
		p->host->request_callback(p->host);
	}
}

static const clap_plugin_timer_support_t gain_timer_ext = {
	.on_timer = gain_on_timer,
};
#endif

/* ------------------------------------------------------------------------- */
/* Processing                                                                */
/* ------------------------------------------------------------------------- */

static void gain_push_param(const clap_output_events_t *out, uint32_t time, clap_id id,
                            double value) {
	if (out == NULL) {
		return;
	}
	clap_event_param_value_t event;
	memset(&event, 0, sizeof(event));
	event.header.size = sizeof(event);
	event.header.time = time;
	event.header.space_id = 0;
	event.header.type = CLAP_EVENT_PARAM_VALUE;
	event.param_id = id;
	event.note_id = -1;
	event.port_index = -1;
	event.channel = -1;
	event.key = -1;
	event.value = value;
	out->try_push(out, &event.header);
}

static float gain_linear(gain_plugin *p) {
	const double gain = p->params[0];
	if (p->params[3] >= 0.5 || !isfinite(gain)) {
		return 1.0f;
	}
	return (float)pow(10.0, gain / 20.0);
}

static clap_process_status gain_process(const clap_plugin_t *plugin,
                                        const clap_process_t *process) {
	gain_plugin *p = gain_of(plugin);
	GAIN_THREAD_TRACE("process", p->host);
	if (process == NULL) {
		return CLAP_PROCESS_ERROR;
	}
	p->process_count++;
	if (!p->drop_last_param &&
	    getenv("PWCLAP_PARAM_DROP_AFTER_PROCESS") != NULL) {
		p->drop_last_param = true;
		if (p->host != NULL && p->host->get_extension != NULL) {
			const clap_host_params_t *params =
				(const clap_host_params_t *)p->host->get_extension(p->host,
					CLAP_EXT_PARAMS);
			if (params != NULL && params->rescan != NULL) {
				params->rescan(p->host, CLAP_PARAM_RESCAN_ALL);
			}
		}
	}
#if PWCLAP_PROCESS_ERROR_AFTER
	if (p->process_count > PWCLAP_PROCESS_ERROR_AFTER) {
		return CLAP_PROCESS_ERROR;
	}
#endif
	if (p->process_count == 1) {
		const clap_host_tail_t *tail =
			(const clap_host_tail_t *)p->host->get_extension(p->host, CLAP_EXT_TAIL);
		if (tail != NULL && tail->changed != NULL) {
			tail->changed(p->host);
		}
	}
	p->last_steady_time = (double)process->steady_time;
	p->last_transport_flags = process->transport != NULL ? process->transport->flags : 0;
	p->last_tempo = process->transport != NULL ? process->transport->tempo : 0.0;

	const clap_host_thread_check_t *thread_check =
		(const clap_host_thread_check_t *)p->host->get_extension(
			p->host, CLAP_EXT_THREAD_CHECK);
	if (thread_check != NULL && thread_check->is_audio_thread != NULL &&
	    thread_check->is_audio_thread(p->host)) {
		p->host_flags |= 1u << 2;
		p->params[5] = (double)p->host_flags;
	}

	if (process->in_events != NULL) {
		const uint32_t count = process->in_events->size(process->in_events);
		for (uint32_t i = 0; i < count; i++) {
			const clap_event_header_t *event = process->in_events->get(process->in_events, i);
			if (event == NULL) {
				continue;
			}
			if (event->space_id == 0 && event->type == CLAP_EVENT_PARAM_VALUE) {
				const clap_event_param_value_t *param =
					(const clap_event_param_value_t *)event;
				double *slot = gain_param_slot(p, param->param_id);
				if (slot != NULL) {
					*slot = param->value;
				}
			}
			if (process->out_events != NULL) {
#if PWCLAP_NOTE_ECHO_CLAP_ONLY
				if (event->space_id == 0 &&
				    (event->type == CLAP_EVENT_NOTE_ON || event->type == CLAP_EVENT_NOTE_OFF)) {
					process->out_events->try_push(process->out_events, event);
				}
#else
				process->out_events->try_push(process->out_events, event);
#endif
			}
		}
	}

	const float linear = gain_linear(p);
	const uint32_t frames = process->frames_count;
	const uint32_t in_count = process->audio_inputs_count;
	const uint32_t out_count = process->audio_outputs_count;
	/* A plugin with no audio input acts as a deterministic generator: every
	 * output channel carries the constant 0.25 scaled by the gain parameter. */
	const bool generator = PWCLAP_AUDIO_IN_CHANNELS == 0;
	for (uint32_t port = 0; port < out_count; port++) {
		const clap_audio_buffer_t *out = &process->audio_outputs[port];
		const clap_audio_buffer_t *in = port < in_count ? &process->audio_inputs[port] : NULL;
		for (uint32_t channel = 0; channel < out->channel_count; channel++) {
			if (out->data32 != NULL && out->data32[channel] != NULL) {
				float *dst = out->data32[channel];
				const float *src = in != NULL && in->data32 != NULL &&
				                   channel < in->channel_count
					? in->data32[channel] : NULL;
				for (uint32_t i = 0; i < frames; i++) {
					const float sample = src != NULL
						? src[i] : (generator ? 0.25f : 0.0f);
					dst[i] = sample * linear;
				}
			}
			if (out->data64 != NULL && out->data64[channel] != NULL) {
				double *dst = out->data64[channel];
				const double *src = in != NULL && in->data64 != NULL &&
				                   channel < in->channel_count
					? in->data64[channel] : NULL;
				for (uint32_t i = 0; i < frames; i++) {
					const double sample = src != NULL
						? src[i] : (generator ? 0.25 : 0.0);
					dst[i] = sample * (double)linear;
				}
			}
		}
	}

	gain_push_param(process->out_events, 0, 1, p->params[0]);
	gain_push_param(process->out_events, frames > 0 ? frames - 1 : 0, 5,
	                (double)p->timer_ticks);
#if PWCLAP_PARAM_STEP
	/* Parameter 2 (Mode) steps through 0 -> 1 -> 2 -> 0 on every process
	 * block and is reported as an output parameter change. */
	p->params[1] = p->params[1] >= 1.5 ? 0.0 : p->params[1] + 1.0;
	gain_push_param(process->out_events, frames > 0 ? frames / 2 : 0, 2, p->params[1]);
#endif
	return (clap_process_status)(PWCLAP_RETURN_STATUS);
}

static const void *gain_get_extension(const clap_plugin_t *plugin, const char *id) {
	(void)plugin;
	if (id == NULL) {
		return NULL;
	}
#if !PWCLAP_NO_AUDIO
	if (strcmp(id, CLAP_EXT_AUDIO_PORTS) == 0) {
		return &gain_audio_ports_ext;
	}
#endif
	if (strcmp(id, CLAP_EXT_NOTE_PORTS) == 0) {
		return &gain_note_ports_ext;
	}
#if !PWCLAP_NO_PARAMS
	if (strcmp(id, CLAP_EXT_PARAMS) == 0) {
		return &gain_params_ext;
	}
#endif
#if !PWCLAP_NO_STATE
	if (strcmp(id, CLAP_EXT_STATE) == 0) {
		return &gain_state_ext;
	}
#endif
	if (strcmp(id, CLAP_EXT_LATENCY) == 0) {
		return &gain_latency_ext;
	}
	if (strcmp(id, CLAP_EXT_TAIL) == 0) {
		return &gain_tail_ext;
	}
#if !PWCLAP_NO_GUI
	if (strcmp(id, CLAP_EXT_GUI) == 0) {
		return &gain_gui_ext;
	}
#endif
#if !PWCLAP_NO_TIMER
	if (strcmp(id, CLAP_EXT_TIMER_SUPPORT) == 0) {
		return &gain_timer_ext;
	}
#endif
	return NULL;
}

static void gain_on_main_thread(const clap_plugin_t *plugin) {
	gain_plugin *p = gain_of(plugin);
	GAIN_THREAD_TRACE("main_thread", p->host);
	p->main_thread_calls++;
	p->params[9] = (double)p->main_thread_calls;
}

/* ------------------------------------------------------------------------- */
/* Factory and entry                                                         */
/* ------------------------------------------------------------------------- */

static const clap_plugin_t *gain_create_plugin(const clap_plugin_factory_t *factory,
                                               const clap_host_t *host,
                                               const char *plugin_id) {
	(void)factory;
	if (host == NULL || plugin_id == NULL) {
		return NULL;
	}
	const clap_plugin_descriptor_t *descriptor = NULL;
	if (strcmp(plugin_id, gain_descriptor.id) == 0) {
		descriptor = &gain_descriptor;
	}
#if PWCLAP_BUNDLED
	else if (strcmp(plugin_id, synth_descriptor.id) == 0) {
#if PWCLAP_FAIL_SECOND
		return NULL;
#else
		descriptor = &synth_descriptor;
#endif
	}
#endif
	if (descriptor == NULL) {
		return NULL;
	}
	gain_plugin *p = calloc(1, sizeof(*p));
	if (p == NULL) {
		return NULL;
	}
	gain_set_defaults(p);
	p->gui_show_failures = PWCLAP_GUI_SHOW_FAIL_TIMES;
	p->host = host;
	GAIN_THREAD_TRACE("create", host);
	p->plugin.desc = descriptor;
	p->plugin.plugin_data = p;
	p->plugin.init = gain_init;
	p->plugin.destroy = gain_destroy;
	p->plugin.activate = gain_activate;
	p->plugin.deactivate = gain_deactivate;
	p->plugin.start_processing = gain_start_processing;
	p->plugin.stop_processing = gain_stop_processing;
	p->plugin.reset = gain_reset;
	p->plugin.process = gain_process;
	p->plugin.get_extension = gain_get_extension;
	p->plugin.on_main_thread = gain_on_main_thread;
	return &p->plugin;
}

static uint32_t gain_get_plugin_count(const clap_plugin_factory_t *factory) {
	(void)factory;
#if PWCLAP_BUNDLED
	return 2;
#else
	return 1;
#endif
}

static const clap_plugin_descriptor_t *gain_get_plugin_descriptor(
	const clap_plugin_factory_t *factory, uint32_t index) {
	(void)factory;
	if (index == 0) {
		return &gain_descriptor;
	}
#if PWCLAP_BUNDLED
	if (index == 1) {
#if PWCLAP_BAD_SECOND_DESCRIPTOR
		static const clap_plugin_descriptor_t broken = {
			.clap_version = CLAP_VERSION_INIT,
			.id = "jp.nyarla.plugwith.broken",
			.name = NULL,
		};
		return &broken;
#else
		return &synth_descriptor;
#endif
	}
#endif
	return NULL;
}

static const clap_plugin_factory_t gain_factory = {
	.get_plugin_count = gain_get_plugin_count,
	.get_plugin_descriptor = gain_get_plugin_descriptor,
	.create_plugin = gain_create_plugin,
};

#if PWCLAP_ENTRY_TRACE
static void gain_entry_trace(char marker) {
	const char *path = getenv("PWCLAP_ENTRY_TRACE");
	if (path == NULL || path[0] == '\0') {
		return;
	}
	FILE *file = fopen(path, "a");
	if (file == NULL) {
		return;
	}
	fputc(marker, file);
	fclose(file);
}
#endif

static bool gain_entry_init(const char *plugin_path) {
	(void)plugin_path;
#if PWCLAP_ENTRY_TRACE
	gain_entry_trace('I');
#endif
#if PWCLAP_BAD_ENTRY
	return false;
#else
	return true;
#endif
}

static void gain_entry_deinit(void) {
#if PWCLAP_ENTRY_TRACE
	gain_entry_trace('D');
#endif
}

static const void *gain_entry_get_factory(const char *factory_id) {
	return strcmp(factory_id, CLAP_PLUGIN_FACTORY_ID) == 0 ? &gain_factory : NULL;
}

CLAP_EXPORT const clap_plugin_entry_t clap_entry = {
	.clap_version = CLAP_VERSION_INIT,
	.init = gain_entry_init,
	.deinit = gain_entry_deinit,
	.get_factory = gain_entry_get_factory,
};
