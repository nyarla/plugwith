/*
 * A small native CLAP effect used by the format/clap instance tests.
 *
 * It exposes one stereo audio input and one stereo audio output and copies
 * the input to the output. MIDI input events are forwarded to the host so the
 * event bridge can be tested as well.
 *
 * Build (Linux):
 *   cc -shared -fPIC -I ../../../include -o gain.clap gain.c
 */
#include <stdbool.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

#include "clap/entry.h"
#include "clap/plugin.h"
#include "clap/process.h"
#include "clap/factory/plugin-factory.h"
#include "clap/ext/audio-ports.h"
#include "clap/ext/note-ports.h"
#include "clap/ext/gui.h"
#ifdef PLUGWITH_PARAMS
#include "clap/events.h"
#include "clap/ext/params.h"
#include <stdio.h>
#endif
#ifdef PLUGWITH_TIMER
#include "clap/ext/timer-support.h"
#endif

static const char *const features[] = {
	"audio-effect",
	"stereo",
	NULL,
};

static const clap_plugin_descriptor_t descriptor = {
	.clap_version = CLAP_VERSION_INIT,
	.id = "jp.nyarla.plugwith.gain",
	.name = "Gain",
	.vendor = "nyarla",
	.version = "1.0.0",
	.description = "plugwith process test plugin",
	.features = features,
};

typedef struct gain_plugin {
	clap_plugin_t plugin;
	const clap_host_t *host;
#ifdef PLUGWITH_TIMER
	clap_id timer_id;
#endif
} gain_plugin;

static const clap_plugin_audio_ports_t gain_audio_ports;
#ifdef PLUGWITH_PARAMS
static const clap_plugin_params_t gain_params;
static double gain_parameter_values[2] = {0.0, 0.0};
#endif
#ifdef PLUGWITH_TIMER
static const clap_plugin_timer_support_t gain_timer;
static int gain_timer_ticks;
#endif
#ifdef PLUGWITH_NOTE_PORTS
static const clap_plugin_note_ports_t gain_note_ports;
#endif
#ifdef PLUGWITH_GUI
static const clap_plugin_gui_t gain_gui;
#endif

static gain_plugin *gain_of(const clap_plugin_t *plugin) {
	return (gain_plugin *)plugin->plugin_data;
}

static bool gain_init(const clap_plugin_t *plugin) {
#ifdef PLUGWITH_TIMER
	gain_plugin *instance = gain_of(plugin);
	const clap_host_timer_support_t *timer =
		(const clap_host_timer_support_t *)instance->host->get_extension(
			instance->host, CLAP_EXT_TIMER_SUPPORT);
	return timer != NULL && timer->register_timer != NULL &&
	       timer->register_timer(instance->host, 1, &instance->timer_id);
#else
	(void)plugin;
	return true;
#endif
}

static void gain_destroy(const clap_plugin_t *plugin) {
#ifdef PLUGWITH_TIMER
	gain_plugin *instance = gain_of(plugin);
	const clap_host_timer_support_t *timer =
		(const clap_host_timer_support_t *)instance->host->get_extension(
			instance->host, CLAP_EXT_TIMER_SUPPORT);
	if (timer != NULL && timer->unregister_timer != NULL && instance->timer_id != 0) {
		timer->unregister_timer(instance->host, instance->timer_id);
	}
#endif
	free(gain_of(plugin));
}

static bool gain_activate(const clap_plugin_t *plugin, double sample_rate,
                          uint32_t min_frames, uint32_t max_frames) {
	(void)plugin;
	(void)sample_rate;
	(void)min_frames;
	(void)max_frames;
	return true;
}

static void gain_deactivate(const clap_plugin_t *plugin) { (void)plugin; }

static bool gain_start_processing(const clap_plugin_t *plugin) {
	(void)plugin;
	return true;
}

static void gain_stop_processing(const clap_plugin_t *plugin) { (void)plugin; }

static void gain_reset(const clap_plugin_t *plugin) { (void)plugin; }

static clap_process_status gain_process(const clap_plugin_t *plugin,
                                        const clap_process_t *process) {
	(void)plugin;

	uint32_t in_count = process->audio_inputs_count;
	uint32_t out_count = process->audio_outputs_count;
	uint32_t frames = process->frames_count;

	for (uint32_t port = 0; port < out_count; port++) {
		clap_audio_buffer_t *out = &process->audio_outputs[port];
		const clap_audio_buffer_t *in = port < in_count ? &process->audio_inputs[port] : NULL;
		for (uint32_t ch = 0; ch < out->channel_count; ch++) {
			float *dst = out->data32 != NULL ? out->data32[ch] : NULL;
			if (dst == NULL) {
				continue;
			}
			if (in != NULL && in->data32 != NULL && ch < in->channel_count) {
				memcpy(dst, in->data32[ch], (size_t)frames * sizeof(float));
			} else {
				memset(dst, 0, (size_t)frames * sizeof(float));
			}
		}
	}

#ifdef PLUGWITH_TIMER
	if (out_count > 0 && process->audio_outputs[0].data32 != NULL &&
	    process->audio_outputs[0].data32[0] != NULL && frames > 0) {
		process->audio_outputs[0].data32[0][0] = (float)gain_timer_ticks;
	}
#endif

	if (process->in_events != NULL && process->out_events != NULL) {
		uint32_t count = process->in_events->size(process->in_events);
		for (uint32_t i = 0; i < count; i++) {
			const clap_event_header_t *event = process->in_events->get(process->in_events, i);
			if (event != NULL) {
#ifdef PLUGWITH_PARAMS
				if (event->space_id == CLAP_CORE_EVENT_SPACE_ID &&
				    event->type == CLAP_EVENT_PARAM_VALUE) {
					const clap_event_param_value_t *param =
						(const clap_event_param_value_t *)event;
					if (param->param_id == 1) {
						gain_parameter_values[0] = param->value;
					} else if (param->param_id == 2) {
						gain_parameter_values[1] = param->value;
					}
				}
#endif
				process->out_events->try_push(process->out_events, event);
			}
		}
	}
	return CLAP_PROCESS_CONTINUE;
}

static const void *gain_get_extension(const clap_plugin_t *plugin, const char *id) {
	(void)plugin;
	if (strcmp(id, CLAP_EXT_AUDIO_PORTS) == 0) {
		return &gain_audio_ports;
	}
#ifdef PLUGWITH_TIMER
	if (strcmp(id, CLAP_EXT_TIMER_SUPPORT) == 0) {
		return &gain_timer;
	}
#endif
#ifdef PLUGWITH_NOTE_PORTS
	if (strcmp(id, CLAP_EXT_NOTE_PORTS) == 0) {
		return &gain_note_ports;
	}
#endif
#ifdef PLUGWITH_PARAMS
	if (strcmp(id, CLAP_EXT_PARAMS) == 0) {
		return &gain_params;
	}
#endif
#ifdef PLUGWITH_GUI
	if (strcmp(id, CLAP_EXT_GUI) == 0) {
		return &gain_gui;
	}
#endif
	return NULL;
}

static uint32_t gain_audio_ports_count(const clap_plugin_t *plugin, bool is_input) {
	(void)plugin;
	(void)is_input;
	return 1;
}

static bool gain_audio_ports_get(const clap_plugin_t *plugin, uint32_t index,
                                 bool is_input, clap_audio_port_info_t *info) {
	(void)plugin;
	if (index != 0 || info == NULL) {
		return false;
	}
	memset(info, 0, sizeof(*info));
	info->id = is_input ? 1 : 2;
	info->channel_count = 2;
	info->flags = CLAP_AUDIO_PORT_IS_MAIN;
	info->port_type = CLAP_PORT_STEREO;
	info->in_place_pair = CLAP_INVALID_ID;
	strncpy(info->name, is_input ? "Input" : "Output", sizeof(info->name) - 1);
	return true;
}

static const clap_plugin_audio_ports_t gain_audio_ports = {
	.count = gain_audio_ports_count,
	.get = gain_audio_ports_get,
};

#ifdef PLUGWITH_PARAMS
static uint32_t gain_params_count(const clap_plugin_t *plugin) {
	(void)plugin;
	return 2;
}

static bool gain_params_get_info(const clap_plugin_t *plugin, uint32_t index,
                                 clap_param_info_t *info) {
	(void)plugin;
	if (info == NULL) {
		return false;
	}
	memset(info, 0, sizeof(*info));
	if (index == 0) {
		info->id = 1;
		info->flags = CLAP_PARAM_IS_AUTOMATABLE;
		strncpy(info->name, "Gain", sizeof(info->name) - 1);
		info->min_value = -20.0;
		info->max_value = 20.0;
		info->default_value = 0.0;
		return true;
	}
	if (index == 1) {
		info->id = 2;
		info->flags = CLAP_PARAM_IS_AUTOMATABLE | CLAP_PARAM_IS_STEPPED;
		strncpy(info->name, "Mode", sizeof(info->name) - 1);
		info->min_value = 0.0;
		info->max_value = 1.0;
		info->default_value = 0.0;
		return true;
	}
	return false;
}

static bool gain_params_get_value(const clap_plugin_t *plugin, clap_id id,
                                  double *out_value) {
	(void)plugin;
	if (out_value == NULL) {
		return false;
	}
	if (id == 1) {
		*out_value = gain_parameter_values[0];
		return true;
	}
	if (id == 2) {
		*out_value = gain_parameter_values[1];
		return true;
	}
	return false;
}

static bool gain_params_value_to_text(const clap_plugin_t *plugin, clap_id id,
                                      double value, char *out_buffer,
                                      uint32_t out_buffer_capacity) {
	(void)plugin;
	if (out_buffer == NULL || out_buffer_capacity == 0) {
		return false;
	}
	if (id == 1) {
		snprintf(out_buffer, out_buffer_capacity, "%+.2f", value);
		return true;
	}
	if (id == 2) {
		snprintf(out_buffer, out_buffer_capacity, "%s", value >= 0.5 ? "On" : "Off");
		return true;
	}
	return false;
}

static const clap_plugin_params_t gain_params = {
	.count = gain_params_count,
	.get_info = gain_params_get_info,
	.get_value = gain_params_get_value,
	.value_to_text = gain_params_value_to_text,
};
#endif

#ifdef PLUGWITH_NOTE_PORTS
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
	info->id = is_input ? 10 : 11;
	info->supported_dialects = CLAP_NOTE_DIALECT_CLAP | CLAP_NOTE_DIALECT_MIDI;
	info->preferred_dialect = CLAP_NOTE_DIALECT_MIDI;
	strncpy(info->name, is_input ? "Note In" : "Note Out", sizeof(info->name) - 1);
	return true;
}

static const clap_plugin_note_ports_t gain_note_ports = {
	.count = gain_note_ports_count,
	.get = gain_note_ports_get,
};
#endif


#ifdef PLUGWITH_GUI
static bool gain_gui_is_api_supported(const clap_plugin_t *plugin, const char *api,
                                      bool is_floating) {
	(void)plugin;
	(void)is_floating;
	return api != NULL && strcmp(api, CLAP_WINDOW_API_X11) == 0;
}

static bool gain_gui_create(const clap_plugin_t *plugin, const char *api, bool is_floating) {
	(void)plugin;
	(void)is_floating;
	return api != NULL && strcmp(api, CLAP_WINDOW_API_X11) == 0;
}

static void gain_gui_destroy(const clap_plugin_t *plugin) { (void)plugin; }

static bool gain_gui_get_size(const clap_plugin_t *plugin, uint32_t *width,
                              uint32_t *height) {
	(void)plugin;
	if (width == NULL || height == NULL) {
		return false;
	}
	*width = 320;
	*height = 240;
	return true;
}

static bool gain_gui_can_resize(const clap_plugin_t *plugin) {
	(void)plugin;
	return true;
}

static bool gain_gui_adjust_size(const clap_plugin_t *plugin, uint32_t *width,
                                 uint32_t *height) {
	(void)plugin;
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
	(void)plugin;
	return width > 0 && height > 0;
}

static bool gain_gui_set_parent(const clap_plugin_t *plugin, const clap_window_t *window) {
	(void)plugin;
	return window != NULL && window->api != NULL &&
	       strcmp(window->api, CLAP_WINDOW_API_X11) == 0 && window->x11 != 0;
}

static bool gain_gui_set_transient(const clap_plugin_t *plugin,
                                   const clap_window_t *window) {
	return gain_gui_set_parent(plugin, window);
}

static bool gain_gui_show(const clap_plugin_t *plugin) {
	gain_plugin *instance = gain_of(plugin);
	const clap_host_t *host = instance->host;
	if (host != NULL) {
		const clap_host_gui_t *gui = host->get_extension(host, CLAP_EXT_GUI);
		if (gui == NULL || gui->resize_hints_changed == NULL) {
			return false;
		}
		// DPF calls this whenever it creates its UI.
		gui->resize_hints_changed(host);
		if (gui->request_resize != NULL) {
			gui->request_resize(host, 640, 480);
		}
	}
	return true;
}

static bool gain_gui_hide(const clap_plugin_t *plugin) {
	(void)plugin;
	return true;
}

static const clap_plugin_gui_t gain_gui = {
	.is_api_supported = gain_gui_is_api_supported,
	.create = gain_gui_create,
	.destroy = gain_gui_destroy,
	.get_size = gain_gui_get_size,
	.can_resize = gain_gui_can_resize,
	.adjust_size = gain_gui_adjust_size,
	.set_size = gain_gui_set_size,
	.set_parent = gain_gui_set_parent,
	.set_transient = gain_gui_set_transient,
	.show = gain_gui_show,
	.hide = gain_gui_hide,
};
#endif

#ifdef PLUGWITH_TIMER
static void gain_on_timer(const clap_plugin_t *plugin, clap_id timer_id) {
	(void)plugin;
	(void)timer_id;
	gain_timer_ticks++;
}

static const clap_plugin_timer_support_t gain_timer = {
	.on_timer = gain_on_timer,
};
#endif

static const clap_plugin_t *create_plugin(const clap_plugin_factory_t *factory,
                                          const clap_host_t *host,
                                          const char *plugin_id) {
	(void)factory;
	if (plugin_id == NULL || strcmp(plugin_id, descriptor.id) != 0) {
		return NULL;
	}
	gain_plugin *instance = calloc(1, sizeof(*instance));
	if (instance == NULL) {
		return NULL;
	}
	instance->host = host;
	instance->plugin.desc = &descriptor;
	instance->plugin.plugin_data = instance;
	instance->plugin.init = gain_init;
	instance->plugin.destroy = gain_destroy;
	instance->plugin.activate = gain_activate;
	instance->plugin.deactivate = gain_deactivate;
	instance->plugin.start_processing = gain_start_processing;
	instance->plugin.stop_processing = gain_stop_processing;
	instance->plugin.reset = gain_reset;
	instance->plugin.process = gain_process;
	instance->plugin.get_extension = gain_get_extension;
	instance->plugin.on_main_thread = NULL;
	return &instance->plugin;
}

static uint32_t get_plugin_count(const clap_plugin_factory_t *factory) {
	(void)factory;
	return 1;
}

static const clap_plugin_descriptor_t *get_plugin_descriptor(
	const clap_plugin_factory_t *factory, uint32_t index) {
	(void)factory;
	return index == 0 ? &descriptor : NULL;
}

static const clap_plugin_factory_t factory = {
	.get_plugin_count = get_plugin_count,
	.get_plugin_descriptor = get_plugin_descriptor,
	.create_plugin = create_plugin,
};

static bool init(const char *plugin_path) {
	(void)plugin_path;
	return true;
}

static void deinit(void) {}

static const void *get_factory(const char *factory_id) {
	return strcmp(factory_id, CLAP_PLUGIN_FACTORY_ID) == 0 ? &factory : NULL;
}

CLAP_EXPORT const clap_plugin_entry_t clap_entry = {
	.clap_version = CLAP_VERSION_INIT,
	.init = init,
	.deinit = deinit,
	.get_factory = get_factory,
};
