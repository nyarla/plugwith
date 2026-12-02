#include <dlfcn.h>

#include "shim.h"

void *pw_dlopen(const char *path) {
	return dlopen(path, RTLD_NOW | RTLD_LOCAL);
}

void pw_dlclose(void *handle) {
	if (handle != NULL) {
		dlclose(handle);
	}
}

const clap_plugin_entry_t *pw_entry_from_handle(void *handle) {
	return (const clap_plugin_entry_t *)dlsym(handle, "clap_entry");
}

int pw_entry_init(const clap_plugin_entry_t *entry, const char *path) {
	if (entry == NULL || entry->init == NULL) {
		return 0;
	}
	return entry->init(path) ? 1 : 0;
}

void pw_entry_deinit(const clap_plugin_entry_t *entry) {
	if (entry != NULL && entry->deinit != NULL) {
		entry->deinit();
	}
}

const clap_plugin_factory_t *pw_entry_factory(const clap_plugin_entry_t *entry,
                                              const char *factory_id) {
	if (entry == NULL || entry->get_factory == NULL) {
		return NULL;
	}
	return (const clap_plugin_factory_t *)entry->get_factory(factory_id);
}

uint32_t pw_factory_plugin_count(const clap_plugin_factory_t *factory) {
	if (factory == NULL || factory->get_plugin_count == NULL) {
		return 0;
	}
	return factory->get_plugin_count(factory);
}

const clap_plugin_descriptor_t *pw_factory_plugin_descriptor(
	const clap_plugin_factory_t *factory, uint32_t index) {
	if (factory == NULL || factory->get_plugin_descriptor == NULL) {
		return NULL;
	}
	return factory->get_plugin_descriptor(factory, index);
}

const char *pw_descriptor_feature(const clap_plugin_descriptor_t *descriptor,
                                  uint32_t index) {
	if (descriptor == NULL || descriptor->features == NULL) {
		return NULL;
	}
	return descriptor->features[index];
}

// ---------------------------------------------------------------------------
// Host
// ---------------------------------------------------------------------------

#include <stdatomic.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include "clap/ext/log.h"

struct pw_host {
	clap_host_t host;
	atomic_int restart_requested;
	atomic_int process_requested;
	atomic_int callback_requested;
};

static void pw_host_log(const clap_host_t *host, clap_log_severity severity,
                        const char *message) {
	(void)host;
	static const char *const names[] = {
		"debug", "info", "warn", "error", "fatal", "host-misbehaving",
		"plugin-misbehaving", "plugin-error",
	};
	const char *name = "log";
	if (severity >= 0 && (size_t)severity < sizeof(names) / sizeof(names[0])) {
		name = names[severity];
	}
	fprintf(stderr, "clap: %s: %s\n", name, message ? message : "");
}

static const clap_host_log_t pw_host_log_ext = {
	.log = pw_host_log,
};

static const void *pw_host_get_extension(const clap_host_t *host, const char *id) {
	(void)host;
	if (id == NULL) {
		return NULL;
	}
	if (strcmp(id, CLAP_EXT_LOG) == 0) {
		return &pw_host_log_ext;
	}
	// Extensions that need an honest answer (thread-check, params, ...) are
	// deliberately not advertised.
	return NULL;
}

static void pw_host_request_restart(const clap_host_t *host) {
	pw_host *h = (pw_host *)host->host_data;
	if (h != NULL) {
		atomic_store(&h->restart_requested, 1);
	}
}

static void pw_host_request_process(const clap_host_t *host) {
	pw_host *h = (pw_host *)host->host_data;
	if (h != NULL) {
		atomic_store(&h->process_requested, 1);
	}
}

static void pw_host_request_callback(const clap_host_t *host) {
	pw_host *h = (pw_host *)host->host_data;
	if (h != NULL) {
		atomic_store(&h->callback_requested, 1);
	}
}

pw_host *pw_host_new(void) {
	pw_host *h = calloc(1, sizeof(*h));
	if (h == NULL) {
		return NULL;
	}
	h->host.clap_version = (clap_version_t)CLAP_VERSION_INIT;
	h->host.host_data = h;
	h->host.name = "plugwith";
	h->host.vendor = "nyarla";
	h->host.url = "https://github.com/nyarla/plugwith";
	h->host.version = "0.1.0";
	h->host.get_extension = pw_host_get_extension;
	h->host.request_restart = pw_host_request_restart;
	h->host.request_process = pw_host_request_process;
	h->host.request_callback = pw_host_request_callback;
	return h;
}

void pw_host_free(pw_host *host) {
	free(host);
}

const clap_host_t *pw_host_iface(const pw_host *host) {
	return host == NULL ? NULL : &host->host;
}

int pw_host_take_restart(pw_host *host) {
	return host == NULL ? 0 : atomic_exchange(&host->restart_requested, 0);
}

int pw_host_take_process(pw_host *host) {
	return host == NULL ? 0 : atomic_exchange(&host->process_requested, 0);
}

int pw_host_take_callback(pw_host *host) {
	return host == NULL ? 0 : atomic_exchange(&host->callback_requested, 0);
}

// ---------------------------------------------------------------------------
// Plugin lifecycle
// ---------------------------------------------------------------------------

const clap_plugin_t *pw_factory_create_plugin(const clap_plugin_factory_t *factory,
                                             const clap_host_t *host,
                                             const char *plugin_id) {
	if (factory == NULL || factory->create_plugin == NULL) {
		return NULL;
	}
	return factory->create_plugin(factory, host, plugin_id);
}

bool pw_plugin_init(const clap_plugin_t *plugin) {
	return plugin != NULL && plugin->init != NULL && plugin->init(plugin);
}

void pw_plugin_destroy(const clap_plugin_t *plugin) {
	if (plugin != NULL && plugin->destroy != NULL) {
		plugin->destroy(plugin);
	}
}

bool pw_plugin_activate(const clap_plugin_t *plugin, double sample_rate,
                        uint32_t min_frames, uint32_t max_frames) {
	if (plugin == NULL || plugin->activate == NULL) {
		return false;
	}
	return plugin->activate(plugin, sample_rate, min_frames, max_frames);
}

void pw_plugin_deactivate(const clap_plugin_t *plugin) {
	if (plugin != NULL && plugin->deactivate != NULL) {
		plugin->deactivate(plugin);
	}
}

bool pw_plugin_start_processing(const clap_plugin_t *plugin) {
	if (plugin == NULL || plugin->start_processing == NULL) {
		return false;
	}
	return plugin->start_processing(plugin);
}

void pw_plugin_stop_processing(const clap_plugin_t *plugin) {
	if (plugin != NULL && plugin->stop_processing != NULL) {
		plugin->stop_processing(plugin);
	}
}

void pw_plugin_reset(const clap_plugin_t *plugin) {
	if (plugin != NULL && plugin->reset != NULL) {
		plugin->reset(plugin);
	}
}

const void *pw_plugin_get_extension(const clap_plugin_t *plugin, const char *id) {
	if (plugin == NULL || plugin->get_extension == NULL || id == NULL) {
		return NULL;
	}
	return plugin->get_extension(plugin, id);
}

void pw_plugin_on_main_thread(const clap_plugin_t *plugin) {
	if (plugin != NULL && plugin->on_main_thread != NULL) {
		plugin->on_main_thread(plugin);
	}
}

// ---------------------------------------------------------------------------
// Ports
// ---------------------------------------------------------------------------

uint32_t pw_audio_ports_count(const clap_plugin_t *plugin, bool is_input) {
	const clap_plugin_audio_ports_t *ports =
		(const clap_plugin_audio_ports_t *)pw_plugin_get_extension(plugin, CLAP_EXT_AUDIO_PORTS);
	if (ports == NULL || ports->count == NULL) {
		return 0;
	}
	return ports->count(plugin, is_input);
}

bool pw_audio_ports_get(const clap_plugin_t *plugin, uint32_t index, bool is_input,
                        clap_audio_port_info_t *info) {
	const clap_plugin_audio_ports_t *ports =
		(const clap_plugin_audio_ports_t *)pw_plugin_get_extension(plugin, CLAP_EXT_AUDIO_PORTS);
	if (ports == NULL || ports->get == NULL || info == NULL) {
		return false;
	}
	return ports->get(plugin, index, is_input, info);
}

uint32_t pw_note_ports_count(const clap_plugin_t *plugin, bool is_input) {
	const clap_plugin_note_ports_t *ports =
		(const clap_plugin_note_ports_t *)pw_plugin_get_extension(plugin, CLAP_EXT_NOTE_PORTS);
	if (ports == NULL || ports->count == NULL) {
		return 0;
	}
	return ports->count(plugin, is_input);
}

bool pw_note_ports_get(const clap_plugin_t *plugin, uint32_t index, bool is_input,
                       clap_note_port_info_t *info) {
	const clap_plugin_note_ports_t *ports =
		(const clap_plugin_note_ports_t *)pw_plugin_get_extension(plugin, CLAP_EXT_NOTE_PORTS);
	if (ports == NULL || ports->get == NULL || info == NULL) {
		return false;
	}
	return ports->get(plugin, index, is_input, info);
}

const char *pw_string_or_null(const char *value) {
	return value;
}

// ---------------------------------------------------------------------------
// Event lists
// ---------------------------------------------------------------------------

struct pw_event_list {
	clap_input_events_t in;
	clap_output_events_t out;
	uint32_t size;
	uint32_t capacity;
	clap_event_header_t **items;
};

static uint32_t pw_event_list_size_cb(const clap_input_events_t *list) {
	const pw_event_list *l = (const pw_event_list *)list->ctx;
	return l == NULL ? 0 : l->size;
}

static const clap_event_header_t *pw_event_list_get_cb(const clap_input_events_t *list,
                                                       uint32_t index) {
	const pw_event_list *l = (const pw_event_list *)list->ctx;
	if (l == NULL || index >= l->size) {
		return NULL;
	}
	return l->items[index];
}

static bool pw_event_list_push_cb(const clap_output_events_t *list,
                                  const clap_event_header_t *event) {
	pw_event_list *l = (pw_event_list *)list->ctx;
	return pw_event_list_push_copy(l, event) != 0;
}

pw_event_list *pw_event_list_new(uint32_t capacity) {
	if (capacity == 0) {
		capacity = 1;
	}
	pw_event_list *l = calloc(1, sizeof(*l));
	if (l == NULL) {
		return NULL;
	}
	l->items = calloc(capacity, sizeof(*l->items));
	if (l->items == NULL) {
		free(l);
		return NULL;
	}
	l->capacity = capacity;
	l->in.ctx = l;
	l->in.size = pw_event_list_size_cb;
	l->in.get = pw_event_list_get_cb;
	l->out.ctx = l;
	l->out.try_push = pw_event_list_push_cb;
	return l;
}

static void pw_event_list_free_item(clap_event_header_t *event) {
	if (event == NULL) {
		return;
	}
	if (event->space_id == CLAP_CORE_EVENT_SPACE_ID && event->type == CLAP_EVENT_MIDI_SYSEX) {
		clap_event_midi_sysex_t *sysex = (clap_event_midi_sysex_t *)event;
		free((void *)sysex->buffer);
		sysex->buffer = NULL;
		sysex->size = 0;
	}
	free(event);
}

void pw_event_list_clear(pw_event_list *list) {
	if (list == NULL) {
		return;
	}
	for (uint32_t i = 0; i < list->size; i++) {
		pw_event_list_free_item(list->items[i]);
		list->items[i] = NULL;
	}
	list->size = 0;
}

void pw_event_list_free(pw_event_list *list) {
	if (list == NULL) {
		return;
	}
	pw_event_list_clear(list);
	free(list->items);
	free(list);
}

uint32_t pw_event_list_size(const pw_event_list *list) {
	return list == NULL ? 0 : list->size;
}

const clap_event_header_t *pw_event_list_get(const pw_event_list *list, uint32_t index) {
	if (list == NULL || index >= list->size) {
		return NULL;
	}
	return list->items[index];
}

int pw_event_list_push_copy(pw_event_list *list, const clap_event_header_t *event) {
	if (list == NULL || event == NULL || event->size < sizeof(clap_event_header_t)) {
		return 0;
	}
	if (list->size >= list->capacity) {
		return 0;
	}
	clap_event_header_t *copy = malloc(event->size);
	if (copy == NULL) {
		return 0;
	}
	memcpy(copy, event, event->size);
	if (copy->space_id == CLAP_CORE_EVENT_SPACE_ID && copy->type == CLAP_EVENT_MIDI_SYSEX) {
		clap_event_midi_sysex_t *sysex = (clap_event_midi_sysex_t *)copy;
		if (sysex->buffer != NULL && sysex->size > 0) {
			uint8_t *buffer = malloc(sysex->size);
			if (buffer == NULL) {
				free(copy);
				return 0;
			}
			memcpy(buffer, sysex->buffer, sysex->size);
			sysex->buffer = buffer;
		} else {
			sysex->buffer = NULL;
			sysex->size = 0;
		}
	}
	list->items[list->size++] = copy;
	return 1;
}

static clap_event_header_t *pw_event_list_new_midi(uint32_t time, uint16_t port_index,
                                                   const uint8_t *data, uint32_t size) {
	if (data == NULL || size == 0) {
		return NULL;
	}
	if (data[0] == 0xF0) {
		clap_event_midi_sysex_t *sysex = calloc(1, sizeof(*sysex));
		if (sysex == NULL) {
			return NULL;
		}
		uint8_t *buffer = malloc(size);
		if (buffer == NULL) {
			free(sysex);
			return NULL;
		}
		memcpy(buffer, data, size);
		sysex->header.size = sizeof(*sysex);
		sysex->header.time = time;
		sysex->header.space_id = CLAP_CORE_EVENT_SPACE_ID;
		sysex->header.type = CLAP_EVENT_MIDI_SYSEX;
		sysex->port_index = port_index;
		sysex->buffer = buffer;
		sysex->size = size;
		return &sysex->header;
	}
	clap_event_midi_t *midi = calloc(1, sizeof(*midi));
	if (midi == NULL) {
		return NULL;
	}
	midi->header.size = sizeof(*midi);
	midi->header.time = time;
	midi->header.space_id = CLAP_CORE_EVENT_SPACE_ID;
	midi->header.type = CLAP_EVENT_MIDI;
	midi->port_index = port_index;
	uint32_t n = size < sizeof(midi->data) ? size : sizeof(midi->data);
	memcpy(midi->data, data, n);
	return &midi->header;
}

int pw_event_list_push_midi(pw_event_list *list, uint32_t time, uint16_t port_index,
                            const uint8_t *data, uint32_t size) {
	if (list == NULL || list->size >= list->capacity) {
		return 0;
	}
	clap_event_header_t *event = pw_event_list_new_midi(time, port_index, data, size);
	if (event == NULL) {
		return 0;
	}
	list->items[list->size++] = event;
	return 1;
}

const clap_input_events_t *pw_event_list_input(const pw_event_list *list) {
	return list == NULL ? NULL : &list->in;
}

const clap_output_events_t *pw_event_list_output(const pw_event_list *list) {
	return list == NULL ? NULL : &list->out;
}

// ---------------------------------------------------------------------------
// MIDI conversion
// ---------------------------------------------------------------------------

static uint32_t pw_midi_length(uint8_t status) {
	switch (status) {
	case 0xF6:
	case 0xF7:
	case 0xF8:
	case 0xF9:
	case 0xFA:
	case 0xFB:
	case 0xFC:
	case 0xFD:
	case 0xFE:
	case 0xFF:
		return 1;
	case 0xF1:
	case 0xF3:
		return 2;
	case 0xF2:
		return 3;
	default:
		break;
	}
	if (status >= 0x80 && status <= 0xEF) {
		uint8_t kind = status & 0xF0;
		switch (kind) {
		case 0xC0:
		case 0xD0:
			return 2;
		default:
			return 3;
		}
	}
	return 0;
}

uint32_t pw_event_midi_size(const clap_event_header_t *event) {
	if (event == NULL || event->space_id != CLAP_CORE_EVENT_SPACE_ID) {
		return 0;
	}
	switch (event->type) {
	case CLAP_EVENT_MIDI: {
		const clap_event_midi_t *midi = (const clap_event_midi_t *)event;
		uint32_t n = pw_midi_length(midi->data[0]);
		return n > sizeof(midi->data) ? (uint32_t)sizeof(midi->data) : n;
	}
	case CLAP_EVENT_MIDI_SYSEX: {
		const clap_event_midi_sysex_t *sysex = (const clap_event_midi_sysex_t *)event;
		return sysex->buffer != NULL ? sysex->size : 0;
	}
	case CLAP_EVENT_NOTE_ON:
	case CLAP_EVENT_NOTE_OFF:
		return 3;
	default:
		return 0;
	}
}

uint32_t pw_event_to_midi(const clap_event_header_t *event, uint8_t *out, uint32_t capacity) {
	uint32_t size = pw_event_midi_size(event);
	if (size == 0 || out == NULL || capacity < size) {
		return 0;
	}
	switch (event->type) {
	case CLAP_EVENT_MIDI: {
		const clap_event_midi_t *midi = (const clap_event_midi_t *)event;
		memcpy(out, midi->data, size);
		return size;
	}
	case CLAP_EVENT_MIDI_SYSEX: {
		const clap_event_midi_sysex_t *sysex = (const clap_event_midi_sysex_t *)event;
		memcpy(out, sysex->buffer, sysex->size);
		return sysex->size;
	}
	case CLAP_EVENT_NOTE_ON:
	case CLAP_EVENT_NOTE_OFF: {
		const clap_event_note_t *note = (const clap_event_note_t *)event;
		int channel = note->channel;
		if (channel < 0) {
			channel = 0;
		}
		if (channel > 15 || note->key < 0 || note->key > 127) {
			return 0;
		}
		uint8_t status = event->type == CLAP_EVENT_NOTE_ON ? 0x90 : 0x80;
		out[0] = (uint8_t)(status | channel);
		out[1] = (uint8_t)note->key;
		if (event->type == CLAP_EVENT_NOTE_ON) {
			double velocity = note->velocity;
			if (velocity < 0) {
				velocity = 0;
			}
			if (velocity > 1) {
				velocity = 1;
			}
			out[2] = (uint8_t)(velocity * 127.0 + 0.5);
		} else {
			out[2] = 0;
		}
		return 3;
	}
	default:
		return 0;
	}
}

// ---------------------------------------------------------------------------
// Processing
// ---------------------------------------------------------------------------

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
                          pw_event_list *out_events) {
	if (plugin == NULL || plugin->process == NULL) {
		return CLAP_PROCESS_ERROR;
	}

	clap_audio_buffer_t inputs[in_port_count == 0 ? 1 : in_port_count];
	clap_audio_buffer_t outputs[out_port_count == 0 ? 1 : out_port_count];

	uint32_t offset = 0;
	for (uint32_t i = 0; i < in_port_count; i++) {
		memset(&inputs[i], 0, sizeof(inputs[i]));
		inputs[i].data32 = in_data == NULL ? NULL : in_data + offset;
		inputs[i].channel_count = in_port_channels[i];
		offset += in_port_channels[i];
	}
	offset = 0;
	for (uint32_t i = 0; i < out_port_count; i++) {
		memset(&outputs[i], 0, sizeof(outputs[i]));
		outputs[i].data32 = out_data == NULL ? NULL : out_data + offset;
		outputs[i].channel_count = out_port_channels[i];
		offset += out_port_channels[i];
	}

	clap_process_t process;
	memset(&process, 0, sizeof(process));
	process.steady_time = steady_time;
	process.frames_count = frames;
	process.transport = transport;
	process.audio_inputs = in_port_count == 0 ? NULL : inputs;
	process.audio_outputs = out_port_count == 0 ? NULL : outputs;
	process.audio_inputs_count = in_port_count;
	process.audio_outputs_count = out_port_count;
	process.in_events = pw_event_list_input(in_events);
	process.out_events = pw_event_list_output(out_events);

	return plugin->process(plugin, &process);
}
