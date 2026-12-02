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
} gain_plugin;

static const clap_plugin_audio_ports_t gain_audio_ports;
#ifdef PLUGWITH_NOTE_PORTS
static const clap_plugin_note_ports_t gain_note_ports;
#endif

static gain_plugin *gain_of(const clap_plugin_t *plugin) {
	return (gain_plugin *)plugin->plugin_data;
}

static bool gain_init(const clap_plugin_t *plugin) {
	(void)plugin;
	return true;
}

static void gain_destroy(const clap_plugin_t *plugin) {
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

	if (process->in_events != NULL && process->out_events != NULL) {
		uint32_t count = process->in_events->size(process->in_events);
		for (uint32_t i = 0; i < count; i++) {
			const clap_event_header_t *event = process->in_events->get(process->in_events, i);
			if (event != NULL) {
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
#ifdef PLUGWITH_NOTE_PORTS
	if (strcmp(id, CLAP_EXT_NOTE_PORTS) == 0) {
		return &gain_note_ports;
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
