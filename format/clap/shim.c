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
#include <pthread.h>
#include <string.h>
#include <time.h>
#include "clap/ext/log.h"

struct pw_timer {
	atomic_int active;
	atomic_uint period_ms;
	atomic_llong next_due_ms;
};

struct pw_host {
	clap_host_t host;
	atomic_int restart_requested;
	atomic_int process_requested;
	atomic_int callback_requested;

	atomic_int gui_resize_requested;
	atomic_int gui_resize_width;
	atomic_int gui_resize_height;
	atomic_int gui_show_requested;
	atomic_int gui_hide_requested;
	atomic_int gui_closed_requested;
	atomic_int gui_closed_destroyed;

	struct pw_timer timers[PW_MAX_HOST_TIMERS];
	pthread_t main_thread;
};

// The CLAP thread-check extension answers is_audio_thread honestly. A
// pthread key is used instead of _Thread_local because the Go linker's
// internal link mode (used by the Nix build) cannot load STT_TLS symbols from
// cgo objects.
static pthread_key_t pw_audio_thread_key;
static pthread_once_t pw_audio_thread_once = PTHREAD_ONCE_INIT;

static void pw_audio_thread_key_create(void) {
	(void)pthread_key_create(&pw_audio_thread_key, NULL);
}

static int pw_audio_thread_active(void) {
	if (pthread_once(&pw_audio_thread_once, pw_audio_thread_key_create) != 0) {
		return 0;
	}
	return pthread_getspecific(pw_audio_thread_key) != NULL;
}

static void pw_audio_thread_set(int active) {
	if (pthread_once(&pw_audio_thread_once, pw_audio_thread_key_create) != 0) {
		return;
	}
	(void)pthread_setspecific(pw_audio_thread_key, active ? (void *)1 : NULL);
}

int pw_audio_thread_enter(void) {
	const int previous = pw_audio_thread_active();
	pw_audio_thread_set(1);
	return previous;
}

void pw_audio_thread_leave(int previous) {
	pw_audio_thread_set(previous);
}

int pw_audio_thread_is_active(void) {
	return pw_audio_thread_active();
}

static int64_t pw_monotonic_ms(void) {
	struct timespec ts;
	if (clock_gettime(CLOCK_MONOTONIC, &ts) != 0) {
		return 0;
	}
	return (int64_t)ts.tv_sec * 1000 + (int64_t)ts.tv_nsec / 1000000;
}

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

static bool pw_host_gui_request_resize(const clap_host_t *host, uint32_t width,
                                       uint32_t height) {
	pw_host *h = (pw_host *)host->host_data;
	if (h == NULL || width == 0 || height == 0) {
		return false;
	}
	atomic_store(&h->gui_resize_width, (int)width);
	atomic_store(&h->gui_resize_height, (int)height);
	atomic_store(&h->gui_resize_requested, 1);
	return true;
}

static bool pw_host_gui_request_show(const clap_host_t *host) {
	pw_host *h = (pw_host *)host->host_data;
	if (h == NULL) {
		return false;
	}
	atomic_store(&h->gui_show_requested, 1);
	return true;
}

static bool pw_host_gui_request_hide(const clap_host_t *host) {
	pw_host *h = (pw_host *)host->host_data;
	if (h == NULL) {
		return false;
	}
	atomic_store(&h->gui_hide_requested, 1);
	return true;
}

static void pw_host_gui_closed(const clap_host_t *host, bool was_destroyed) {
	pw_host *h = (pw_host *)host->host_data;
	if (h == NULL) {
		return;
	}
	atomic_store(&h->gui_closed_destroyed, was_destroyed ? 1 : 0);
	atomic_store(&h->gui_closed_requested, 1);
}

// DPF calls this unconditionally when it creates or shows its UI. The host
// does not use resize hints, but the callback must still be callable.
static void pw_host_gui_resize_hints_changed(const clap_host_t *host) {
	(void)host;
}

static const clap_host_gui_t pw_host_gui_ext = {
	.resize_hints_changed = pw_host_gui_resize_hints_changed,
	.request_resize = pw_host_gui_request_resize,
	.request_show = pw_host_gui_request_show,
	.request_hide = pw_host_gui_request_hide,
	.closed = pw_host_gui_closed,
};

static bool pw_host_timer_register(const clap_host_t *host, uint32_t period_ms,
                                   clap_id *timer_id) {
	pw_host *h = (pw_host *)host->host_data;
	if (h == NULL || timer_id == NULL || period_ms == 0) {
		return false;
	}
	// 30 Hz has to work; cap very small periods so the main loop is not
	// flooded by plugins that ask for a busy loop.
	if (period_ms < 8) {
		period_ms = 8;
	}
	for (int i = 0; i < PW_MAX_HOST_TIMERS; i++) {
		int expected = 0;
		if (!atomic_compare_exchange_strong(&h->timers[i].active, &expected, 1)) {
			continue;
		}
		atomic_store(&h->timers[i].period_ms, period_ms);
		atomic_store(&h->timers[i].next_due_ms, pw_monotonic_ms() + (int64_t)period_ms);
		*timer_id = (clap_id)(i + 1);
		return true;
	}
	return false;
}

static bool pw_host_timer_unregister(const clap_host_t *host, clap_id timer_id) {
	pw_host *h = (pw_host *)host->host_data;
	if (h == NULL || timer_id == 0 || timer_id > PW_MAX_HOST_TIMERS) {
		return false;
	}
	if (atomic_exchange(&h->timers[timer_id - 1].active, 0) == 0) {
		return false;
	}
	atomic_store(&h->timers[timer_id - 1].period_ms, 0);
	return true;
}

static const clap_host_timer_support_t pw_host_timer_ext = {
	.register_timer = pw_host_timer_register,
	.unregister_timer = pw_host_timer_unregister,
};

static bool pw_host_is_main_thread(const clap_host_t *host) {
	pw_host *h = (pw_host *)host->host_data;
	return h != NULL && pthread_equal(pthread_self(), h->main_thread) != 0;
}

static bool pw_host_is_audio_thread(const clap_host_t *host) {
	(void)host;
	return pw_audio_thread_active() != 0;
}

static const clap_host_thread_check_t pw_host_thread_check_ext = {
	.is_main_thread = pw_host_is_main_thread,
	.is_audio_thread = pw_host_is_audio_thread,
};

// The host accepts the parameter/state/latency notifications for
// compatibility. The corresponding host-side features (parameter lists,
// state persistence and latency compensation) are not implemented yet, but
// toolkits built against older clap-helpers call these callbacks
// unconditionally from their GUI code.
static void pw_host_params_rescan(const clap_host_t *host, uint32_t flags) {
	(void)host;
	(void)flags;
}

static void pw_host_params_clear(const clap_host_t *host, clap_id param_id, uint32_t flags) {
	(void)host;
	(void)param_id;
	(void)flags;
}

static void pw_host_params_request_flush(const clap_host_t *host) {
	pw_host *h = (pw_host *)host->host_data;
	if (h != NULL) {
		atomic_store(&h->callback_requested, 1);
	}
}

static const clap_host_params_t pw_host_params_ext = {
	.rescan = pw_host_params_rescan,
	.clear = pw_host_params_clear,
	.request_flush = pw_host_params_request_flush,
};

static void pw_host_state_mark_dirty(const clap_host_t *host) {
	(void)host;
}

static const clap_host_state_t pw_host_state_ext = {
	.mark_dirty = pw_host_state_mark_dirty,
};

static void pw_host_latency_changed(const clap_host_t *host) {
	(void)host;
}

static const clap_host_latency_t pw_host_latency_ext = {
	.changed = pw_host_latency_changed,
};

static void pw_host_tail_changed(const clap_host_t *host) {
	(void)host;
}

static const clap_host_tail_t pw_host_tail_ext = {
	.changed = pw_host_tail_changed,
};

static const void *pw_host_get_extension(const clap_host_t *host, const char *id) {
	(void)host;
	if (id == NULL) {
		return NULL;
	}
	if (strcmp(id, CLAP_EXT_LOG) == 0) {
		return &pw_host_log_ext;
	}
	if (strcmp(id, CLAP_EXT_GUI) == 0) {
		return &pw_host_gui_ext;
	}
	if (strcmp(id, CLAP_EXT_TIMER_SUPPORT) == 0) {
		return &pw_host_timer_ext;
	}
	if (strcmp(id, CLAP_EXT_THREAD_CHECK) == 0) {
		return &pw_host_thread_check_ext;
	}
	if (strcmp(id, CLAP_EXT_PARAMS) == 0) {
		return &pw_host_params_ext;
	}
	if (strcmp(id, CLAP_EXT_STATE) == 0) {
		return &pw_host_state_ext;
	}
	if (strcmp(id, CLAP_EXT_LATENCY) == 0) {
		return &pw_host_latency_ext;
	}
	if (strcmp(id, CLAP_EXT_TAIL) == 0) {
		return &pw_host_tail_ext;
	}
	// Other optional host extensions are not advertised. Extensions which
	// would require the host to actually manage parameters or state are only
	// exposed through the compatibility callbacks above.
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
	h->main_thread = pthread_self();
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

int pw_host_take_gui_resize(pw_host *host, uint32_t *width, uint32_t *height) {
	if (host == NULL || width == NULL || height == NULL) {
		return 0;
	}
	if (atomic_exchange(&host->gui_resize_requested, 0) == 0) {
		return 0;
	}
	*width = (uint32_t)atomic_load(&host->gui_resize_width);
	*height = (uint32_t)atomic_load(&host->gui_resize_height);
	return 1;
}

int pw_host_take_gui_show(pw_host *host) {
	return host == NULL ? 0 : atomic_exchange(&host->gui_show_requested, 0);
}

int pw_host_take_gui_hide(pw_host *host) {
	return host == NULL ? 0 : atomic_exchange(&host->gui_hide_requested, 0);
}

int pw_host_take_gui_closed(pw_host *host, bool *was_destroyed) {
	if (host == NULL) {
		return 0;
	}
	if (atomic_exchange(&host->gui_closed_requested, 0) == 0) {
		return 0;
	}
	if (was_destroyed != NULL) {
		*was_destroyed = atomic_load(&host->gui_closed_destroyed) != 0;
	}
	return 1;
}

int pw_host_take_due_timers(pw_host *host, uint32_t *ids, int max) {
	if (host == NULL || ids == NULL || max <= 0) {
		return 0;
	}
	const int64_t now = pw_monotonic_ms();
	int count = 0;
	for (int i = 0; i < PW_MAX_HOST_TIMERS && count < max; i++) {
		if (atomic_load(&host->timers[i].active) == 0) {
			continue;
		}
		const int64_t due = atomic_load(&host->timers[i].next_due_ms);
		if (due > now) {
			continue;
		}
		const uint32_t period = atomic_load(&host->timers[i].period_ms);
		int64_t next = due + (int64_t)period;
		if (next <= now) {
			// Do not try to catch up missed ticks; the plugin sees one
			// callback per host iteration.
			next = now + (int64_t)period;
		}
		atomic_store(&host->timers[i].next_due_ms, next);
		ids[count++] = (uint32_t)(i + 1);
	}
	return count;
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

void pw_plugin_on_timer(const clap_plugin_t *plugin, uint32_t timer_id) {
	if (plugin == NULL) {
		return;
	}
	const clap_plugin_timer_support_t *timer =
		(const clap_plugin_timer_support_t *)pw_plugin_get_extension(plugin, CLAP_EXT_TIMER_SUPPORT);
	if (timer != NULL && timer->on_timer != NULL) {
		timer->on_timer(plugin, (clap_id)timer_id);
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
// Parameters
// ---------------------------------------------------------------------------

static const clap_plugin_params_t *pw_params(const clap_plugin_t *plugin) {
	return (const clap_plugin_params_t *)pw_plugin_get_extension(plugin, CLAP_EXT_PARAMS);
}

uint32_t pw_plugin_param_count(const clap_plugin_t *plugin) {
	const clap_plugin_params_t *params = pw_params(plugin);
	if (params == NULL || params->count == NULL) {
		return 0;
	}
	return params->count(plugin);
}

bool pw_plugin_param_info(const clap_plugin_t *plugin, uint32_t index,
                          pw_clap_param_info *info) {
	const clap_plugin_params_t *params = pw_params(plugin);
	if (params == NULL || params->get_info == NULL || info == NULL) {
		return false;
	}
	clap_param_info_t param_info;
	memset(&param_info, 0, sizeof(param_info));
	if (!params->get_info(plugin, index, &param_info)) {
		return false;
	}
	memset(info, 0, sizeof(*info));
	info->id = param_info.id;
	info->flags = param_info.flags;
	info->min_value = param_info.min_value;
	info->max_value = param_info.max_value;
	info->default_value = param_info.default_value;
	memcpy(info->name, param_info.name, sizeof(info->name));
	memcpy(info->module, param_info.module, sizeof(info->module));
	info->name[sizeof(info->name) - 1] = '\0';
	info->module[sizeof(info->module) - 1] = '\0';
	return true;
}

bool pw_plugin_param_get_value(const clap_plugin_t *plugin, clap_id id, double *value) {
	const clap_plugin_params_t *params = pw_params(plugin);
	if (params == NULL || params->get_value == NULL || value == NULL) {
		return false;
	}
	return params->get_value(plugin, id, value);
}

bool pw_plugin_param_value_to_text(const clap_plugin_t *plugin, clap_id id, double value,
                                   char *buffer, uint32_t capacity) {
	const clap_plugin_params_t *params = pw_params(plugin);
	if (params == NULL || params->value_to_text == NULL || buffer == NULL || capacity == 0) {
		return false;
	}
	return params->value_to_text(plugin, id, value, buffer, capacity);
}

// ---------------------------------------------------------------------------
// GUI
// ---------------------------------------------------------------------------

static const clap_plugin_gui_t *pw_gui(const clap_plugin_t *plugin) {
	return (const clap_plugin_gui_t *)pw_plugin_get_extension(plugin, CLAP_EXT_GUI);
}

// pw_gui_api returns the static CLAP API string when possible. Plugins are
// allowed to keep the windowing API pointer, so the string handed to them
// must not point into Go managed memory.
static const char *pw_gui_api(const char *api) {
	if (api != NULL && strcmp(api, CLAP_WINDOW_API_X11) == 0) {
		return CLAP_WINDOW_API_X11;
	}
	return api;
}

int pw_gui_available(const clap_plugin_t *plugin) {
	return pw_gui(plugin) != NULL ? 1 : 0;
}

bool pw_gui_get_preferred_api(const clap_plugin_t *plugin, const char **api, bool *is_floating) {
	const clap_plugin_gui_t *gui = pw_gui(plugin);
	if (gui == NULL || gui->get_preferred_api == NULL || api == NULL || is_floating == NULL) {
		return false;
	}
	const char *preferred = NULL;
	bool floating = false;
	if (!gui->get_preferred_api(plugin, &preferred, &floating) || preferred == NULL) {
		return false;
	}
	*api = preferred;
	*is_floating = floating;
	return true;
}

bool pw_gui_is_api_supported(const clap_plugin_t *plugin, const char *api, bool is_floating) {
	const clap_plugin_gui_t *gui = pw_gui(plugin);
	if (gui == NULL || gui->is_api_supported == NULL || api == NULL) {
		return false;
	}
	return gui->is_api_supported(plugin, pw_gui_api(api), is_floating);
}

bool pw_gui_create(const clap_plugin_t *plugin, const char *api, bool is_floating) {
	const clap_plugin_gui_t *gui = pw_gui(plugin);
	if (gui == NULL || gui->create == NULL || api == NULL) {
		return false;
	}
	return gui->create(plugin, pw_gui_api(api), is_floating);
}

void pw_gui_destroy(const clap_plugin_t *plugin) {
	const clap_plugin_gui_t *gui = pw_gui(plugin);
	if (gui != NULL && gui->destroy != NULL) {
		gui->destroy(plugin);
	}
}

bool pw_gui_set_scale(const clap_plugin_t *plugin, double scale) {
	const clap_plugin_gui_t *gui = pw_gui(plugin);
	if (gui == NULL || gui->set_scale == NULL || scale <= 0) {
		return false;
	}
	return gui->set_scale(plugin, scale);
}

bool pw_gui_get_size(const clap_plugin_t *plugin, uint32_t *width, uint32_t *height) {
	const clap_plugin_gui_t *gui = pw_gui(plugin);
	if (gui == NULL || gui->get_size == NULL || width == NULL || height == NULL) {
		return false;
	}
	uint32_t w = 0, h = 0;
	if (!gui->get_size(plugin, &w, &h)) {
		return false;
	}
	*width = w;
	*height = h;
	return true;
}

bool pw_gui_can_resize(const clap_plugin_t *plugin) {
	const clap_plugin_gui_t *gui = pw_gui(plugin);
	if (gui == NULL || gui->can_resize == NULL) {
		return false;
	}
	return gui->can_resize(plugin);
}

bool pw_gui_adjust_size(const clap_plugin_t *plugin, uint32_t *width, uint32_t *height) {
	const clap_plugin_gui_t *gui = pw_gui(plugin);
	if (gui == NULL || gui->adjust_size == NULL || width == NULL || height == NULL) {
		return false;
	}
	return gui->adjust_size(plugin, width, height);
}

bool pw_gui_set_size(const clap_plugin_t *plugin, uint32_t width, uint32_t height) {
	const clap_plugin_gui_t *gui = pw_gui(plugin);
	if (gui == NULL || gui->set_size == NULL) {
		return false;
	}
	return gui->set_size(plugin, width, height);
}

static bool pw_gui_set_window(const clap_plugin_t *plugin, const char *api,
                              clap_xwnd window, bool transient) {
	const clap_plugin_gui_t *gui = pw_gui(plugin);
	if (gui == NULL || api == NULL) {
		return false;
	}
	clap_window_t parent;
	memset(&parent, 0, sizeof(parent));
	parent.api = pw_gui_api(api);
	parent.x11 = window;
	if (transient) {
		if (gui->set_transient == NULL) {
			return false;
		}
		return gui->set_transient(plugin, &parent);
	}
	if (gui->set_parent == NULL) {
		return false;
	}
	return gui->set_parent(plugin, &parent);
}

bool pw_gui_set_parent(const clap_plugin_t *plugin, const char *api, clap_xwnd window) {
	return pw_gui_set_window(plugin, api, window, false);
}

bool pw_gui_set_transient(const clap_plugin_t *plugin, const char *api, clap_xwnd window) {
	return pw_gui_set_window(plugin, api, window, true);
}

void pw_gui_suggest_title(const clap_plugin_t *plugin, const char *title) {
	const clap_plugin_gui_t *gui = pw_gui(plugin);
	if (gui != NULL && gui->suggest_title != NULL && title != NULL) {
		gui->suggest_title(plugin, title);
	}
}

bool pw_gui_show(const clap_plugin_t *plugin) {
	const clap_plugin_gui_t *gui = pw_gui(plugin);
	if (gui == NULL || gui->show == NULL) {
		return false;
	}
	return gui->show(plugin);
}

bool pw_gui_hide(const clap_plugin_t *plugin) {
	const clap_plugin_gui_t *gui = pw_gui(plugin);
	if (gui == NULL || gui->hide == NULL) {
		return false;
	}
	return gui->hide(plugin);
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

int pw_event_list_push_param_value(pw_event_list *list, uint32_t time, clap_id param_id,
                                   double value) {
	if (list == NULL || list->size >= list->capacity) {
		return 0;
	}
	clap_event_param_value_t event;
	memset(&event, 0, sizeof(event));
	event.header.size = sizeof(event);
	event.header.time = time;
	event.header.space_id = CLAP_CORE_EVENT_SPACE_ID;
	event.header.type = CLAP_EVENT_PARAM_VALUE;
	event.param_id = param_id;
	event.note_id = -1;
	event.port_index = -1;
	event.channel = -1;
	event.key = -1;
	event.value = value;
	if (!pw_event_list_push_copy(list, &event.header)) {
		return 0;
	}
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

	const int previous_audio_thread = pw_audio_thread_active();
	pw_audio_thread_set(1);
	const int32_t status = plugin->process(plugin, &process);
	pw_audio_thread_set(previous_audio_thread);
	return status;
}
