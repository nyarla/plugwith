#define _POSIX_C_SOURCE 200809L

#include <dlfcn.h>

#include "shim.h"

// ---------------------------------------------------------------------------
// Loader and factory
// ---------------------------------------------------------------------------

static void pwclap_set_error(char *buffer, size_t capacity, const char *message) {
	if (buffer == NULL || capacity == 0) {
		return;
	}
	if (message == NULL) {
		message = "";
	}
	size_t i = 0;
	for (; message[i] != '\0' && i + 1 < capacity; i++) {
		buffer[i] = message[i];
	}
	buffer[i] = '\0';
}

static void pwclap_copy_dlerror(char *buffer, size_t capacity) {
	const char *message = dlerror();
	pwclap_set_error(buffer, capacity, message != NULL ? message : "dlopen/dlsym failed");
}

void *pwclap_dlopen(const char *path, char *error_buffer, size_t error_capacity) {
	if (path == NULL) {
		pwclap_set_error(error_buffer, error_capacity, "empty library path");
		return NULL;
	}
	(void)dlerror();
	void *handle = dlopen(path, RTLD_NOW | RTLD_LOCAL);
	if (handle == NULL) {
		pwclap_copy_dlerror(error_buffer, error_capacity);
	}
	return handle;
}

const clap_plugin_entry_t *pwclap_dlsym_entry(void *handle, char *error_buffer,
                                              size_t error_capacity) {
	if (handle == NULL) {
		pwclap_set_error(error_buffer, error_capacity, "null library handle");
		return NULL;
	}
	(void)dlerror();
	const clap_plugin_entry_t *entry =
		(const clap_plugin_entry_t *)dlsym(handle, "clap_entry");
	if (entry == NULL) {
		pwclap_copy_dlerror(error_buffer, error_capacity);
	}
	return entry;
}

int pwclap_dlclose(void *handle) {
	if (handle == NULL) {
		return 0;
	}
	return dlclose(handle) == 0 ? 1 : 0;
}

int pwclap_entry_init(const clap_plugin_entry_t *entry, const char *path) {
	if (entry == NULL || entry->init == NULL) {
		return 0;
	}
	return entry->init(path) ? 1 : 0;
}

void pwclap_entry_deinit(const clap_plugin_entry_t *entry) {
	if (entry != NULL && entry->deinit != NULL) {
		entry->deinit();
	}
}

const clap_plugin_factory_t *pwclap_entry_factory(const clap_plugin_entry_t *entry,
                                                  const char *factory_id) {
	if (entry == NULL || entry->get_factory == NULL || factory_id == NULL) {
		return NULL;
	}
	return (const clap_plugin_factory_t *)entry->get_factory(factory_id);
}

uint32_t pwclap_factory_plugin_count(const clap_plugin_factory_t *factory) {
	if (factory == NULL || factory->get_plugin_count == NULL) {
		return 0;
	}
	return factory->get_plugin_count(factory);
}

const clap_plugin_descriptor_t *pwclap_factory_plugin_descriptor(
	const clap_plugin_factory_t *factory, uint32_t index) {
	if (factory == NULL || factory->get_plugin_descriptor == NULL) {
		return NULL;
	}
	return factory->get_plugin_descriptor(factory, index);
}

const char *pwclap_descriptor_feature(const clap_plugin_descriptor_t *descriptor,
                                      uint32_t index) {
	if (descriptor == NULL || descriptor->features == NULL || index >= 4096) {
		return NULL;
	}
	return descriptor->features[index];
}

const clap_plugin_t *pwclap_factory_create_plugin(const clap_plugin_factory_t *factory,
                                                  const clap_host_t *host,
                                                  const char *plugin_id) {
	if (factory == NULL || factory->create_plugin == NULL || host == NULL ||
	    plugin_id == NULL) {
		return NULL;
	}
	return factory->create_plugin(factory, host, plugin_id);
}

// ---------------------------------------------------------------------------
// Host
// ---------------------------------------------------------------------------

#include <pthread.h>
#include <stdatomic.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

#include "clap/ext/log.h"

typedef struct pwclap_timer {
	atomic_int    active;
	atomic_uint   period_ms;
	atomic_llong  next_due_ms;
} pwclap_timer;

struct pwclap_host {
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
	atomic_int gui_resize_hints_requested;

	atomic_uint param_rescan;
	atomic_int  param_flush;
	atomic_int  state_dirty;
	atomic_int  latency_changed;
	atomic_int  tail_changed;
	atomic_uint audio_ports_rescan;
	atomic_uint note_ports_rescan;

	pthread_mutex_t param_clear_mutex;
	pwclap_param_clear param_clears[16];
	int param_clear_count;

	pthread_mutex_t gui_mutex;

	pwclap_timer timers[PWCLAP_MAX_HOST_TIMERS];
	pthread_t main_thread;
};

static pthread_key_t pwclap_audio_thread_key;
static pthread_once_t pwclap_audio_thread_once = PTHREAD_ONCE_INIT;

static void pwclap_audio_thread_key_create(void) {
	(void)pthread_key_create(&pwclap_audio_thread_key, NULL);
}

static int pwclap_audio_thread_active(void) {
	if (pthread_once(&pwclap_audio_thread_once, pwclap_audio_thread_key_create) != 0) {
		return 0;
	}
	return pthread_getspecific(pwclap_audio_thread_key) != NULL;
}

static void pwclap_audio_thread_set(int active) {
	if (pthread_once(&pwclap_audio_thread_once, pwclap_audio_thread_key_create) != 0) {
		return;
	}
	(void)pthread_setspecific(pwclap_audio_thread_key, active ? (void *)1 : NULL);
}

int pwclap_audio_thread_enter(void) {
	const int previous = pwclap_audio_thread_active();
	pwclap_audio_thread_set(1);
	return previous;
}

void pwclap_audio_thread_leave(int previous) {
	pwclap_audio_thread_set(previous);
}

int pwclap_audio_thread_is_active(void) {
	return pwclap_audio_thread_active();
}

static int64_t pwclap_monotonic_ms(void) {
	struct timespec ts;
	if (clock_gettime(CLOCK_MONOTONIC, &ts) != 0) {
		return 0;
	}
	return (int64_t)ts.tv_sec * 1000 + (int64_t)ts.tv_nsec / 1000000;
}

static void pwclap_host_log(const clap_host_t *host, clap_log_severity severity,
                            const char *message) {
	(void)host;
	static const char *const names[] = {
		"debug", "info", "warn", "error", "fatal",
		"host-misbehaving", "plugin-misbehaving", "plugin-error",
	};
	const char *name = "log";
	if (severity >= 0 && (size_t)severity < sizeof(names) / sizeof(names[0])) {
		name = names[severity];
	}
	fprintf(stderr, "clap: %s: %s\n", name, message != NULL ? message : "");
}

static const clap_host_log_t pwclap_host_log_ext = {
	.log = pwclap_host_log,
};

static void pwclap_host_gui_resize_hints_changed(const clap_host_t *host) {
	pwclap_host *h = (pwclap_host *)host->host_data;
	if (h != NULL) {
		atomic_store(&h->gui_resize_hints_requested, 1);
	}
}

static bool pwclap_host_gui_request_resize(const clap_host_t *host, uint32_t width,
                                           uint32_t height) {
	pwclap_host *h = (pwclap_host *)host->host_data;
	if (h == NULL || width == 0 || height == 0) {
		return false;
	}
	pthread_mutex_lock(&h->gui_mutex);
	h->gui_resize_width = (int)width;
	h->gui_resize_height = (int)height;
	atomic_store(&h->gui_resize_requested, 1);
	pthread_mutex_unlock(&h->gui_mutex);
	return true;
}

static bool pwclap_host_gui_request_show(const clap_host_t *host) {
	pwclap_host *h = (pwclap_host *)host->host_data;
	if (h == NULL) {
		return false;
	}
	atomic_store(&h->gui_show_requested, 1);
	return true;
}

static bool pwclap_host_gui_request_hide(const clap_host_t *host) {
	pwclap_host *h = (pwclap_host *)host->host_data;
	if (h == NULL) {
		return false;
	}
	atomic_store(&h->gui_hide_requested, 1);
	return true;
}

static void pwclap_host_gui_closed(const clap_host_t *host, bool was_destroyed) {
	pwclap_host *h = (pwclap_host *)host->host_data;
	if (h == NULL) {
		return;
	}
	pthread_mutex_lock(&h->gui_mutex);
	h->gui_closed_destroyed = was_destroyed ? 1 : 0;
	atomic_store(&h->gui_closed_requested, 1);
	pthread_mutex_unlock(&h->gui_mutex);
}

static const clap_host_gui_t pwclap_host_gui_ext = {
	.resize_hints_changed = pwclap_host_gui_resize_hints_changed,
	.request_resize = pwclap_host_gui_request_resize,
	.request_show = pwclap_host_gui_request_show,
	.request_hide = pwclap_host_gui_request_hide,
	.closed = pwclap_host_gui_closed,
};

static bool pwclap_host_timer_register(const clap_host_t *host, uint32_t period_ms,
                                       clap_id *timer_id) {
	pwclap_host *h = (pwclap_host *)host->host_data;
	if (h == NULL || timer_id == NULL || period_ms == 0) {
		return false;
	}
	if (period_ms < 8) {
		period_ms = 8;
	}
	for (int i = 0; i < PWCLAP_MAX_HOST_TIMERS; i++) {
		int expected = 0;
		if (!atomic_compare_exchange_strong(&h->timers[i].active, &expected, 1)) {
			continue;
		}
		atomic_store(&h->timers[i].period_ms, period_ms);
		atomic_store(&h->timers[i].next_due_ms,
		             pwclap_monotonic_ms() + (int64_t)period_ms);
		*timer_id = (clap_id)(i + 1);
		return true;
	}
	return false;
}

static bool pwclap_host_timer_unregister(const clap_host_t *host, clap_id timer_id) {
	pwclap_host *h = (pwclap_host *)host->host_data;
	if (h == NULL || timer_id == 0 || timer_id > PWCLAP_MAX_HOST_TIMERS) {
		return false;
	}
	const int index = (int)timer_id - 1;
	if (atomic_exchange(&h->timers[index].active, 0) == 0) {
		return false;
	}
	atomic_store(&h->timers[index].period_ms, 0);
	return true;
}

static const clap_host_timer_support_t pwclap_host_timer_ext = {
	.register_timer = pwclap_host_timer_register,
	.unregister_timer = pwclap_host_timer_unregister,
};

static bool pwclap_host_is_main_thread(const clap_host_t *host) {
	pwclap_host *h = (pwclap_host *)host->host_data;
	return h != NULL && pthread_equal(pthread_self(), h->main_thread) != 0;
}

static bool pwclap_host_is_audio_thread(const clap_host_t *host) {
	(void)host;
	return pwclap_audio_thread_active() != 0;
}

static const clap_host_thread_check_t pwclap_host_thread_check_ext = {
	.is_main_thread = pwclap_host_is_main_thread,
	.is_audio_thread = pwclap_host_is_audio_thread,
};

static void pwclap_host_params_rescan(const clap_host_t *host, clap_param_rescan_flags flags) {
	pwclap_host *h = (pwclap_host *)host->host_data;
	if (h != NULL) {
		atomic_fetch_or(&h->param_rescan, (unsigned)flags);
	}
}

static void pwclap_host_params_clear(const clap_host_t *host, clap_id param_id,
                                     clap_param_clear_flags flags) {
	pwclap_host *h = (pwclap_host *)host->host_data;
	if (h == NULL) {
		return;
	}
	pthread_mutex_lock(&h->param_clear_mutex);
	if (h->param_clear_count < (int)(sizeof(h->param_clears) / sizeof(h->param_clears[0]))) {
		h->param_clears[h->param_clear_count].id = param_id;
		h->param_clears[h->param_clear_count].flags = (uint32_t)flags;
		h->param_clear_count++;
	}
	pthread_mutex_unlock(&h->param_clear_mutex);
}

static void pwclap_host_params_request_flush(const clap_host_t *host) {
	pwclap_host *h = (pwclap_host *)host->host_data;
	if (h != NULL) {
		atomic_store(&h->param_flush, 1);
	}
}

static const clap_host_params_t pwclap_host_params_ext = {
	.rescan = pwclap_host_params_rescan,
	.clear = pwclap_host_params_clear,
	.request_flush = pwclap_host_params_request_flush,
};

static void pwclap_host_state_mark_dirty(const clap_host_t *host) {
	pwclap_host *h = (pwclap_host *)host->host_data;
	if (h != NULL) {
		atomic_store(&h->state_dirty, 1);
	}
}

static const clap_host_state_t pwclap_host_state_ext = {
	.mark_dirty = pwclap_host_state_mark_dirty,
};

static void pwclap_host_latency_changed(const clap_host_t *host) {
	pwclap_host *h = (pwclap_host *)host->host_data;
	if (h != NULL) {
		atomic_store(&h->latency_changed, 1);
	}
}

static const clap_host_latency_t pwclap_host_latency_ext = {
	.changed = pwclap_host_latency_changed,
};

static void pwclap_host_tail_changed(const clap_host_t *host) {
	pwclap_host *h = (pwclap_host *)host->host_data;
	if (h != NULL) {
		atomic_store(&h->tail_changed, 1);
	}
}

static const clap_host_tail_t pwclap_host_tail_ext = {
	.changed = pwclap_host_tail_changed,
};

static bool pwclap_host_audio_ports_is_rescan_flag_supported(const clap_host_t *host,
                                                             uint32_t flag) {
	(void)host;
	return (flag & 0x3Fu) != 0;
}

static void pwclap_host_audio_ports_rescan(const clap_host_t *host, uint32_t flags) {
	pwclap_host *h = (pwclap_host *)host->host_data;
	if (h != NULL) {
		atomic_fetch_or(&h->audio_ports_rescan, flags);
	}
}

static const clap_host_audio_ports_t pwclap_host_audio_ports_ext = {
	.is_rescan_flag_supported = pwclap_host_audio_ports_is_rescan_flag_supported,
	.rescan = pwclap_host_audio_ports_rescan,
};

static uint32_t pwclap_host_note_ports_supported_dialects(const clap_host_t *host) {
	(void)host;
	return CLAP_NOTE_DIALECT_CLAP | CLAP_NOTE_DIALECT_MIDI |
	       CLAP_NOTE_DIALECT_MIDI_MPE | CLAP_NOTE_DIALECT_MIDI2;
}

static void pwclap_host_note_ports_rescan(const clap_host_t *host, uint32_t flags) {
	pwclap_host *h = (pwclap_host *)host->host_data;
	if (h != NULL) {
		atomic_fetch_or(&h->note_ports_rescan, flags);
	}
}

static const clap_host_note_ports_t pwclap_host_note_ports_ext = {
	.supported_dialects = pwclap_host_note_ports_supported_dialects,
	.rescan = pwclap_host_note_ports_rescan,
};

static const void *pwclap_host_get_extension(const clap_host_t *host, const char *id) {
	(void)host;
	if (id == NULL) {
		return NULL;
	}
	if (strcmp(id, CLAP_EXT_LOG) == 0) {
		return &pwclap_host_log_ext;
	}
	if (strcmp(id, CLAP_EXT_GUI) == 0) {
		return &pwclap_host_gui_ext;
	}
	if (strcmp(id, CLAP_EXT_TIMER_SUPPORT) == 0) {
		return &pwclap_host_timer_ext;
	}
	if (strcmp(id, CLAP_EXT_THREAD_CHECK) == 0) {
		return &pwclap_host_thread_check_ext;
	}
	if (strcmp(id, CLAP_EXT_PARAMS) == 0) {
		return &pwclap_host_params_ext;
	}
	if (strcmp(id, CLAP_EXT_STATE) == 0) {
		return &pwclap_host_state_ext;
	}
	if (strcmp(id, CLAP_EXT_LATENCY) == 0) {
		return &pwclap_host_latency_ext;
	}
	if (strcmp(id, CLAP_EXT_TAIL) == 0) {
		return &pwclap_host_tail_ext;
	}
	if (strcmp(id, CLAP_EXT_AUDIO_PORTS) == 0) {
		return &pwclap_host_audio_ports_ext;
	}
	if (strcmp(id, CLAP_EXT_NOTE_PORTS) == 0) {
		return &pwclap_host_note_ports_ext;
	}
	return NULL;
}

static void pwclap_host_request_restart(const clap_host_t *host) {
	pwclap_host *h = (pwclap_host *)host->host_data;
	if (h != NULL) {
		atomic_store(&h->restart_requested, 1);
	}
}

static void pwclap_host_request_process(const clap_host_t *host) {
	pwclap_host *h = (pwclap_host *)host->host_data;
	if (h != NULL) {
		atomic_store(&h->process_requested, 1);
	}
}

static void pwclap_host_request_callback(const clap_host_t *host) {
	pwclap_host *h = (pwclap_host *)host->host_data;
	if (h != NULL) {
		atomic_store(&h->callback_requested, 1);
	}
}

pwclap_host *pwclap_host_new(void) {
	pwclap_host *h = calloc(1, sizeof(*h));
	if (h == NULL) {
		return NULL;
	}
	if (pthread_mutex_init(&h->param_clear_mutex, NULL) != 0) {
		free(h);
		return NULL;
	}
	if (pthread_mutex_init(&h->gui_mutex, NULL) != 0) {
		pthread_mutex_destroy(&h->param_clear_mutex);
		free(h);
		return NULL;
	}
	h->host.clap_version = (clap_version_t)CLAP_VERSION_INIT;
	h->host.host_data = h;
	h->host.name = "plugwith";
	h->host.vendor = "nyarla";
	h->host.url = "https://github.com/nyarla/plugwith";
	h->host.version = "0.1.0";
	h->host.get_extension = pwclap_host_get_extension;
	h->host.request_restart = pwclap_host_request_restart;
	h->host.request_process = pwclap_host_request_process;
	h->host.request_callback = pwclap_host_request_callback;
	h->main_thread = pthread_self();
	return h;
}

void pwclap_host_free(pwclap_host *host) {
	if (host == NULL) {
		return;
	}
	pthread_mutex_destroy(&host->param_clear_mutex);
	pthread_mutex_destroy(&host->gui_mutex);
	free(host);
}

const clap_host_t *pwclap_host_iface(const pwclap_host *host) {
	return host == NULL ? NULL : &host->host;
}

int pwclap_host_take_restart(pwclap_host *host) {
	return host == NULL ? 0 : atomic_exchange(&host->restart_requested, 0);
}

int pwclap_host_take_process(pwclap_host *host) {
	return host == NULL ? 0 : atomic_exchange(&host->process_requested, 0);
}

int pwclap_host_take_callback(pwclap_host *host) {
	return host == NULL ? 0 : atomic_exchange(&host->callback_requested, 0);
}

int pwclap_host_take_gui_resize(pwclap_host *host, uint32_t *width, uint32_t *height) {
	if (host == NULL || width == NULL || height == NULL) {
		return 0;
	}
	pthread_mutex_lock(&host->gui_mutex);
	if (atomic_exchange(&host->gui_resize_requested, 0) == 0) {
		pthread_mutex_unlock(&host->gui_mutex);
		return 0;
	}
	*width = (uint32_t)host->gui_resize_width;
	*height = (uint32_t)host->gui_resize_height;
	pthread_mutex_unlock(&host->gui_mutex);
	return 1;
}

int pwclap_host_take_gui_show(pwclap_host *host) {
	return host == NULL ? 0 : atomic_exchange(&host->gui_show_requested, 0);
}

int pwclap_host_take_gui_hide(pwclap_host *host) {
	return host == NULL ? 0 : atomic_exchange(&host->gui_hide_requested, 0);
}

int pwclap_host_take_gui_closed(pwclap_host *host, bool *was_destroyed) {
	if (host == NULL) {
		return 0;
	}
	pthread_mutex_lock(&host->gui_mutex);
	if (atomic_exchange(&host->gui_closed_requested, 0) == 0) {
		pthread_mutex_unlock(&host->gui_mutex);
		return 0;
	}
	if (was_destroyed != NULL) {
		*was_destroyed = host->gui_closed_destroyed != 0;
	}
	pthread_mutex_unlock(&host->gui_mutex);
	return 1;
}

int pwclap_host_take_gui_resize_hints(pwclap_host *host) {
	return host == NULL ? 0 : atomic_exchange(&host->gui_resize_hints_requested, 0);
}

uint32_t pwclap_host_take_param_rescan(pwclap_host *host) {
	return host == NULL ? 0 : atomic_exchange(&host->param_rescan, 0);
}

int pwclap_host_take_param_flush(pwclap_host *host) {
	return host == NULL ? 0 : atomic_exchange(&host->param_flush, 0);
}

int pwclap_host_take_param_clear(pwclap_host *host, pwclap_param_clear *out, int max) {
	if (host == NULL || out == NULL || max <= 0) {
		return 0;
	}
	pthread_mutex_lock(&host->param_clear_mutex);
	int count = host->param_clear_count;
	if (count > max) {
		count = max;
	}
	for (int i = 0; i < count; i++) {
		out[i] = host->param_clears[i];
	}
	const int remaining = host->param_clear_count - count;
	for (int i = 0; i < remaining; i++) {
		host->param_clears[i] = host->param_clears[count + i];
	}
	host->param_clear_count = remaining;
	pthread_mutex_unlock(&host->param_clear_mutex);
	return count;
}

int pwclap_host_take_state_dirty(pwclap_host *host) {
	return host == NULL ? 0 : atomic_exchange(&host->state_dirty, 0);
}

int pwclap_host_take_latency_changed(pwclap_host *host) {
	return host == NULL ? 0 : atomic_exchange(&host->latency_changed, 0);
}

int pwclap_host_take_tail_changed(pwclap_host *host) {
	return host == NULL ? 0 : atomic_exchange(&host->tail_changed, 0);
}

uint32_t pwclap_host_take_audio_ports_rescan(pwclap_host *host) {
	return host == NULL ? 0 : atomic_exchange(&host->audio_ports_rescan, 0);
}

uint32_t pwclap_host_take_note_ports_rescan(pwclap_host *host) {
	return host == NULL ? 0 : atomic_exchange(&host->note_ports_rescan, 0);
}

int pwclap_host_take_due_timers(pwclap_host *host, uint32_t *ids, int max) {
	if (host == NULL || ids == NULL || max <= 0) {
		return 0;
	}
	const int64_t now = pwclap_monotonic_ms();
	int count = 0;
	for (int i = 0; i < PWCLAP_MAX_HOST_TIMERS && count < max; i++) {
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
			next = now + (int64_t)period;
		}
		atomic_store(&host->timers[i].next_due_ms, next);
		ids[count++] = (uint32_t)(i + 1);
	}
	return count;
}

// ---------------------------------------------------------------------------
// Plugin lifecycle and ports
// ---------------------------------------------------------------------------

static const void *pwclap_plugin_extension(const clap_plugin_t *plugin, const char *id) {
	if (plugin == NULL || plugin->get_extension == NULL || id == NULL) {
		return NULL;
	}
	return plugin->get_extension(plugin, id);
}

const void *pwclap_plugin_get_extension(const clap_plugin_t *plugin, const char *id) {
	return pwclap_plugin_extension(plugin, id);
}

bool pwclap_plugin_init(const clap_plugin_t *plugin) {
	return plugin != NULL && plugin->init != NULL && plugin->init(plugin);
}

void pwclap_plugin_destroy(const clap_plugin_t *plugin) {
	if (plugin != NULL && plugin->destroy != NULL) {
		plugin->destroy(plugin);
	}
}

bool pwclap_plugin_activate(const clap_plugin_t *plugin, double sample_rate,
                            uint32_t min_frames, uint32_t max_frames) {
	if (plugin == NULL || plugin->activate == NULL) {
		return false;
	}
	return plugin->activate(plugin, sample_rate, min_frames, max_frames);
}

void pwclap_plugin_deactivate(const clap_plugin_t *plugin) {
	if (plugin != NULL && plugin->deactivate != NULL) {
		plugin->deactivate(plugin);
	}
}

bool pwclap_plugin_start_processing(const clap_plugin_t *plugin) {
	if (plugin == NULL || plugin->start_processing == NULL) {
		return false;
	}
	return plugin->start_processing(plugin);
}

void pwclap_plugin_stop_processing(const clap_plugin_t *plugin) {
	if (plugin != NULL && plugin->stop_processing != NULL) {
		plugin->stop_processing(plugin);
	}
}

void pwclap_plugin_reset(const clap_plugin_t *plugin) {
	if (plugin != NULL && plugin->reset != NULL) {
		plugin->reset(plugin);
	}
}

void pwclap_plugin_on_main_thread(const clap_plugin_t *plugin) {
	if (plugin != NULL && plugin->on_main_thread != NULL) {
		plugin->on_main_thread(plugin);
	}
}

void pwclap_plugin_on_timer(const clap_plugin_t *plugin, uint32_t timer_id) {
	if (plugin == NULL) {
		return;
	}
	const clap_plugin_timer_support_t *timer =
		(const clap_plugin_timer_support_t *)pwclap_plugin_extension(plugin,
		                                                           CLAP_EXT_TIMER_SUPPORT);
	if (timer != NULL && timer->on_timer != NULL) {
		timer->on_timer(plugin, (clap_id)timer_id);
	}
}

uint32_t pwclap_plugin_audio_ports_count(const clap_plugin_t *plugin, bool is_input) {
	const clap_plugin_audio_ports_t *ports =
		(const clap_plugin_audio_ports_t *)pwclap_plugin_extension(plugin,
		                                                         CLAP_EXT_AUDIO_PORTS);
	if (ports == NULL || ports->count == NULL) {
		return 0;
	}
	return ports->count(plugin, is_input);
}

bool pwclap_plugin_audio_ports_get(const clap_plugin_t *plugin, uint32_t index,
                                   bool is_input, clap_audio_port_info_t *info) {
	const clap_plugin_audio_ports_t *ports =
		(const clap_plugin_audio_ports_t *)pwclap_plugin_extension(plugin,
		                                                         CLAP_EXT_AUDIO_PORTS);
	if (ports == NULL || ports->get == NULL || info == NULL) {
		return false;
	}
	return ports->get(plugin, index, is_input, info);
}

uint32_t pwclap_plugin_note_ports_count(const clap_plugin_t *plugin, bool is_input) {
	const clap_plugin_note_ports_t *ports =
		(const clap_plugin_note_ports_t *)pwclap_plugin_extension(plugin,
		                                                        CLAP_EXT_NOTE_PORTS);
	if (ports == NULL || ports->count == NULL) {
		return 0;
	}
	return ports->count(plugin, is_input);
}

bool pwclap_plugin_note_ports_get(const clap_plugin_t *plugin, uint32_t index,
                                  bool is_input, clap_note_port_info_t *info) {
	const clap_plugin_note_ports_t *ports =
		(const clap_plugin_note_ports_t *)pwclap_plugin_extension(plugin,
		                                                        CLAP_EXT_NOTE_PORTS);
	if (ports == NULL || ports->get == NULL || info == NULL) {
		return false;
	}
	return ports->get(plugin, index, is_input, info);
}

uint32_t pwclap_plugin_latency(const clap_plugin_t *plugin) {
	const clap_plugin_latency_t *latency =
		(const clap_plugin_latency_t *)pwclap_plugin_extension(plugin, CLAP_EXT_LATENCY);
	if (latency == NULL || latency->get == NULL) {
		return 0;
	}
	return latency->get(plugin);
}

uint32_t pwclap_plugin_tail(const clap_plugin_t *plugin) {
	const clap_plugin_tail_t *tail =
		(const clap_plugin_tail_t *)pwclap_plugin_extension(plugin, CLAP_EXT_TAIL);
	if (tail == NULL || tail->get == NULL) {
		return 0;
	}
	return tail->get(plugin);
}

int pwclap_plugin_has_gui(const clap_plugin_t *plugin) {
	return pwclap_plugin_extension(plugin, CLAP_EXT_GUI) != NULL ? 1 : 0;
}

// ---------------------------------------------------------------------------
// Parameters
// ---------------------------------------------------------------------------

static const clap_plugin_params_t *pwclap_params(const clap_plugin_t *plugin) {
	return (const clap_plugin_params_t *)pwclap_plugin_extension(plugin, CLAP_EXT_PARAMS);
}

int pwclap_plugin_has_params(const clap_plugin_t *plugin) {
	return pwclap_params(plugin) != NULL ? 1 : 0;
}

uint32_t pwclap_plugin_param_count(const clap_plugin_t *plugin) {
	const clap_plugin_params_t *params = pwclap_params(plugin);
	if (params == NULL || params->count == NULL) {
		return 0;
	}
	return params->count(plugin);
}

bool pwclap_plugin_param_info(const clap_plugin_t *plugin, uint32_t index,
                              pwclap_param_info *info) {
	const clap_plugin_params_t *params = pwclap_params(plugin);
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

bool pwclap_plugin_param_get_value(const clap_plugin_t *plugin, clap_id id,
                                   double *value) {
	const clap_plugin_params_t *params = pwclap_params(plugin);
	if (params == NULL || params->get_value == NULL || value == NULL) {
		return false;
	}
	return params->get_value(plugin, id, value);
}

bool pwclap_plugin_param_value_to_text(const clap_plugin_t *plugin, clap_id id,
                                       double value, char *buffer, uint32_t capacity) {
	const clap_plugin_params_t *params = pwclap_params(plugin);
	if (params == NULL || params->value_to_text == NULL || buffer == NULL || capacity == 0) {
		return false;
	}
	return params->value_to_text(plugin, id, value, buffer, capacity);
}

bool pwclap_plugin_param_text_to_value(const clap_plugin_t *plugin, clap_id id,
                                       const char *text, double *value) {
	const clap_plugin_params_t *params = pwclap_params(plugin);
	if (params == NULL || params->text_to_value == NULL || text == NULL || value == NULL) {
		return false;
	}
	return params->text_to_value(plugin, id, text, value);
}


// ---------------------------------------------------------------------------
// State
// ---------------------------------------------------------------------------

static const clap_plugin_state_t *pwclap_state(const clap_plugin_t *plugin) {
	return (const clap_plugin_state_t *)pwclap_plugin_extension(plugin, CLAP_EXT_STATE);
}

int pwclap_plugin_has_state(const clap_plugin_t *plugin) {
	return pwclap_state(plugin) != NULL ? 1 : 0;
}

typedef struct pwclap_state_writer {
	uint8_t *data;
	size_t   size;
	size_t   capacity;
	size_t   position;
	int      failed;
} pwclap_state_writer;

static int64_t pwclap_state_write(const clap_ostream_t *stream, const void *buffer,
                                  uint64_t size) {
	if (stream == NULL || stream->ctx == NULL || buffer == NULL) {
		return -1;
	}
	pwclap_state_writer *writer = (pwclap_state_writer *)stream->ctx;
	if (writer->failed || size > PWCLAP_MAX_STATE_SIZE) {
		return -1;
	}
	if (size == 0) {
		return 0;
	}
	const size_t end = writer->position + (size_t)size;
	if (end < writer->position || end > PWCLAP_MAX_STATE_SIZE) {
		writer->failed = 1;
		return -1;
	}
	if (end > writer->capacity) {
		size_t capacity = writer->capacity == 0 ? 1024 : writer->capacity;
		while (capacity < end && capacity < PWCLAP_MAX_STATE_SIZE) {
			capacity *= 2;
		}
		if (capacity > PWCLAP_MAX_STATE_SIZE) {
			capacity = PWCLAP_MAX_STATE_SIZE;
		}
		if (capacity < end) {
			writer->failed = 1;
			return -1;
		}
		uint8_t *data = realloc(writer->data, capacity);
		if (data == NULL) {
			writer->failed = 1;
			return -1;
		}
		writer->data = data;
		writer->capacity = capacity;
	}
	memcpy(writer->data + writer->position, buffer, (size_t)size);
	writer->position = end;
	if (end > writer->size) {
		writer->size = end;
	}
	return (int64_t)size;
}

int pwclap_plugin_state_save(const clap_plugin_t *plugin, uint8_t **data, size_t *size) {
	const clap_plugin_state_t *state = pwclap_state(plugin);
	if (state == NULL || state->save == NULL || data == NULL || size == NULL) {
		return 0;
	}
	pwclap_state_writer writer;
	memset(&writer, 0, sizeof(writer));
	const clap_ostream_t stream = {
		.ctx = &writer,
		.write = pwclap_state_write,
	};
	if (!state->save(plugin, &stream) || writer.failed) {
		free(writer.data);
		return 0;
	}
	if (writer.data == NULL) {
		writer.data = malloc(1);
		if (writer.data == NULL) {
			return 0;
		}
	}
	*data = writer.data;
	*size = writer.size;
	return 1;
}

typedef struct pwclap_state_reader {
	const uint8_t *data;
	size_t         size;
	size_t         position;
} pwclap_state_reader;

static int64_t pwclap_state_read(const clap_istream_t *stream, void *buffer, uint64_t size) {
	if (stream == NULL || stream->ctx == NULL || buffer == NULL) {
		return -1;
	}
	pwclap_state_reader *reader = (pwclap_state_reader *)stream->ctx;
	if (reader->position >= reader->size) {
		return 0;
	}
	size_t available = reader->size - reader->position;
	size_t count = (size_t)size;
	if (count > available) {
		count = available;
	}
	if (count > 0) {
		memcpy(buffer, reader->data + reader->position, count);
		reader->position += count;
	}
	return (int64_t)count;
}

int pwclap_plugin_state_load(const clap_plugin_t *plugin, const uint8_t *data, size_t size) {
	const clap_plugin_state_t *state = pwclap_state(plugin);
	if (state == NULL || state->load == NULL || (data == NULL && size > 0)) {
		return 0;
	}
	pwclap_state_reader reader = {
		.data = data,
		.size = size,
		.position = 0,
	};
	const clap_istream_t stream = {
		.ctx = &reader,
		.read = pwclap_state_read,
	};
	return state->load(plugin, &stream) ? 1 : 0;
}

// ---------------------------------------------------------------------------
// Event lists
// ---------------------------------------------------------------------------

struct pwclap_event_list {
	clap_input_events_t  in;
	clap_output_events_t out;
	uint32_t             size;
	uint32_t             capacity;
	clap_event_header_t **items;
};

static uint32_t pwclap_event_list_size_cb(const clap_input_events_t *list) {
	const pwclap_event_list *l = (const pwclap_event_list *)list->ctx;
	return l == NULL ? 0 : l->size;
}

static const clap_event_header_t *pwclap_event_list_get_cb(const clap_input_events_t *list,
                                                           uint32_t index) {
	const pwclap_event_list *l = (const pwclap_event_list *)list->ctx;
	if (l == NULL || index >= l->size) {
		return NULL;
	}
	return l->items[index];
}

static int pwclap_event_list_push_copy(pwclap_event_list *list,
                                       const clap_event_header_t *event);

static bool pwclap_event_list_push_cb(const clap_output_events_t *list,
                                      const clap_event_header_t *event) {
	pwclap_event_list *l = (pwclap_event_list *)list->ctx;
	return pwclap_event_list_push_copy(l, event) != 0;
}

static void pwclap_event_list_free_item(clap_event_header_t *event) {
	if (event == NULL) {
		return;
	}
	if (event->space_id == 0 && event->type == CLAP_EVENT_MIDI_SYSEX) {
		clap_event_midi_sysex_t *sysex = (clap_event_midi_sysex_t *)event;
		free((void *)sysex->buffer);
		sysex->buffer = NULL;
		sysex->size = 0;
	}
	free(event);
}

static int pwclap_event_list_push_copy(pwclap_event_list *list,
                                       const clap_event_header_t *event) {
	if (list == NULL || event == NULL || event->size < sizeof(clap_event_header_t) ||
	    list->size >= list->capacity) {
		return 0;
	}
	clap_event_header_t *copy = malloc(event->size);
	if (copy == NULL) {
		return 0;
	}
	memcpy(copy, event, event->size);
	if (copy->space_id == 0 && copy->type == CLAP_EVENT_MIDI_SYSEX) {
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

pwclap_event_list *pwclap_event_list_new(uint32_t capacity) {
	if (capacity == 0) {
		capacity = 1;
	}
	pwclap_event_list *list = calloc(1, sizeof(*list));
	if (list == NULL) {
		return NULL;
	}
	list->items = calloc(capacity, sizeof(*list->items));
	if (list->items == NULL) {
		free(list);
		return NULL;
	}
	list->capacity = capacity;
	list->in.ctx = list;
	list->in.size = pwclap_event_list_size_cb;
	list->in.get = pwclap_event_list_get_cb;
	list->out.ctx = list;
	list->out.try_push = pwclap_event_list_push_cb;
	return list;
}

void pwclap_event_list_clear(pwclap_event_list *list) {
	if (list == NULL) {
		return;
	}
	for (uint32_t i = 0; i < list->size; i++) {
		pwclap_event_list_free_item(list->items[i]);
		list->items[i] = NULL;
	}
	list->size = 0;
}

void pwclap_event_list_free(pwclap_event_list *list) {
	if (list == NULL) {
		return;
	}
	pwclap_event_list_clear(list);
	free(list->items);
	free(list);
}

uint32_t pwclap_event_list_size(const pwclap_event_list *list) {
	return list == NULL ? 0 : list->size;
}

static void pwclap_event_header_init(const pwclap_event_info *info, clap_event_header_t *header,
                                     uint32_t size, uint16_t type) {
	header->size = size;
	header->time = info->time;
	header->space_id = 0;
	header->type = type;
	header->flags = info->flags;
}

int pwclap_event_list_push(pwclap_event_list *list, const pwclap_event_info *info,
                           const uint8_t *data, uint32_t data_size) {
	if (list == NULL || info == NULL || list->size >= list->capacity) {
		return 0;
	}
	clap_event_header_t *event = NULL;
	switch (info->event_type) {
	case CLAP_EVENT_NOTE_ON:
	case CLAP_EVENT_NOTE_OFF:
	case CLAP_EVENT_NOTE_CHOKE:
	case CLAP_EVENT_NOTE_END: {
		clap_event_note_t *note = calloc(1, sizeof(*note));
		if (note == NULL) {
			return 0;
		}
		pwclap_event_header_init(info, &note->header, sizeof(*note), info->event_type);
		note->note_id = info->note_id;
		note->port_index = info->port_index;
		note->channel = info->channel;
		note->key = info->key;
		note->velocity = info->value;
		event = &note->header;
		break;
	}
	case CLAP_EVENT_NOTE_EXPRESSION: {
		clap_event_note_expression_t *expression = calloc(1, sizeof(*expression));
		if (expression == NULL) {
			return 0;
		}
		pwclap_event_header_init(info, &expression->header, sizeof(*expression),
		                         info->event_type);
		expression->expression_id = info->expression_id;
		expression->note_id = info->note_id;
		expression->port_index = info->port_index;
		expression->channel = info->channel;
		expression->key = info->key;
		expression->value = info->value;
		event = &expression->header;
		break;
	}
	case CLAP_EVENT_PARAM_VALUE: {
		clap_event_param_value_t *param = calloc(1, sizeof(*param));
		if (param == NULL) {
			return 0;
		}
		pwclap_event_header_init(info, &param->header, sizeof(*param), info->event_type);
		param->param_id = info->param_id;
		param->cookie = NULL;
		param->note_id = info->note_id;
		param->port_index = info->port_index;
		param->channel = info->channel;
		param->key = info->key;
		param->value = info->value;
		event = &param->header;
		break;
	}
	case CLAP_EVENT_PARAM_MOD: {
		clap_event_param_mod_t *param = calloc(1, sizeof(*param));
		if (param == NULL) {
			return 0;
		}
		pwclap_event_header_init(info, &param->header, sizeof(*param), info->event_type);
		param->param_id = info->param_id;
		param->cookie = NULL;
		param->note_id = info->note_id;
		param->port_index = info->port_index;
		param->channel = info->channel;
		param->key = info->key;
		param->amount = info->value;
		event = &param->header;
		break;
	}
	case CLAP_EVENT_PARAM_GESTURE_BEGIN:
	case CLAP_EVENT_PARAM_GESTURE_END: {
		clap_event_param_gesture_t *gesture = calloc(1, sizeof(*gesture));
		if (gesture == NULL) {
			return 0;
		}
		pwclap_event_header_init(info, &gesture->header, sizeof(*gesture),
		                         info->event_type);
		gesture->param_id = info->param_id;
		event = &gesture->header;
		break;
	}
	case CLAP_EVENT_TRANSPORT: {
		clap_event_transport_t *transport = calloc(1, sizeof(*transport));
		if (transport == NULL) {
			return 0;
		}
		pwclap_event_header_init(info, &transport->header, sizeof(*transport),
		                         info->event_type);
		transport->flags = info->transport.flags;
		transport->song_pos_beats = info->transport.song_pos_beats;
		transport->song_pos_seconds = info->transport.song_pos_seconds;
		transport->tempo = info->transport.tempo;
		transport->tempo_inc = info->transport.tempo_inc;
		transport->loop_start_beats = info->transport.loop_start_beats;
		transport->loop_end_beats = info->transport.loop_end_beats;
		transport->loop_start_seconds = info->transport.loop_start_seconds;
		transport->loop_end_seconds = info->transport.loop_end_seconds;
		transport->bar_start = info->transport.bar_start;
		transport->bar_number = info->transport.bar_number;
		transport->tsig_num = info->transport.tsig_num;
		transport->tsig_denom = info->transport.tsig_denom;
		event = &transport->header;
		break;
	}
	case CLAP_EVENT_MIDI: {
		if (data == NULL || data_size == 0 || data_size > 3) {
			return 0;
		}
		clap_event_midi_t *midi = calloc(1, sizeof(*midi));
		if (midi == NULL) {
			return 0;
		}
		pwclap_event_header_init(info, &midi->header, sizeof(*midi), info->event_type);
		midi->port_index = info->port_index;
		memcpy(midi->data, data, data_size);
		event = &midi->header;
		break;
	}
	case CLAP_EVENT_MIDI_SYSEX: {
		if (data == NULL || data_size == 0) {
			return 0;
		}
		clap_event_midi_sysex_t *sysex = calloc(1, sizeof(*sysex));
		if (sysex == NULL) {
			return 0;
		}
		uint8_t *buffer = malloc(data_size);
		if (buffer == NULL) {
			free(sysex);
			return 0;
		}
		memcpy(buffer, data, data_size);
		pwclap_event_header_init(info, &sysex->header, sizeof(*sysex), info->event_type);
		sysex->port_index = info->port_index;
		sysex->buffer = buffer;
		sysex->size = data_size;
		event = &sysex->header;
		break;
	}
	case CLAP_EVENT_MIDI2: {
		clap_event_midi2_t *midi = calloc(1, sizeof(*midi));
		if (midi == NULL) {
			return 0;
		}
		pwclap_event_header_init(info, &midi->header, sizeof(*midi), info->event_type);
		midi->port_index = info->port_index;
		for (int i = 0; i < 4; i++) {
			midi->data[i] = info->midi2[i];
		}
		event = &midi->header;
		break;
	}
	default:
		return 0;
	}
	if (event == NULL) {
		return 0;
	}
	list->items[list->size++] = event;
	return 1;
}

static uint32_t pwclap_midi_length(uint8_t status) {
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
		const uint8_t kind = status & 0xF0;
		if (kind == 0xC0 || kind == 0xD0) {
			return 2;
		}
		return 3;
	}
	return 0;
}

static void pwclap_event_info_from_transport(const clap_event_transport_t *transport,
                                             pwclap_event_info *info) {
	info->transport.flags = transport->flags;
	info->transport.song_pos_beats = transport->song_pos_beats;
	info->transport.song_pos_seconds = transport->song_pos_seconds;
	info->transport.tempo = transport->tempo;
	info->transport.tempo_inc = transport->tempo_inc;
	info->transport.loop_start_beats = transport->loop_start_beats;
	info->transport.loop_end_beats = transport->loop_end_beats;
	info->transport.loop_start_seconds = transport->loop_start_seconds;
	info->transport.loop_end_seconds = transport->loop_end_seconds;
	info->transport.bar_start = transport->bar_start;
	info->transport.bar_number = transport->bar_number;
	info->transport.tsig_num = transport->tsig_num;
	info->transport.tsig_denom = transport->tsig_denom;
}

int pwclap_event_list_get_info(const pwclap_event_list *list, uint32_t index,
                               pwclap_event_info *info) {
	if (list == NULL || info == NULL || index >= list->size) {
		return 0;
	}
	const clap_event_header_t *header = list->items[index];
	if (header == NULL) {
		return 0;
	}
	memset(info, 0, sizeof(*info));
	info->time = header->time;
	info->space_id = header->space_id;
	info->event_type = header->type;
	info->flags = header->flags;
	info->note_id = -1;
	info->port_index = -1;
	info->channel = -1;
	info->key = -1;
	if (header->space_id != 0) {
		return 1;
	}
	switch (header->type) {
	case CLAP_EVENT_NOTE_ON:
	case CLAP_EVENT_NOTE_OFF:
	case CLAP_EVENT_NOTE_CHOKE:
	case CLAP_EVENT_NOTE_END: {
		const clap_event_note_t *note = (const clap_event_note_t *)header;
		info->note_id = note->note_id;
		info->port_index = note->port_index;
		info->channel = note->channel;
		info->key = note->key;
		info->value = note->velocity;
		break;
	}
	case CLAP_EVENT_NOTE_EXPRESSION: {
		const clap_event_note_expression_t *expression =
			(const clap_event_note_expression_t *)header;
		info->expression_id = expression->expression_id;
		info->note_id = expression->note_id;
		info->port_index = expression->port_index;
		info->channel = expression->channel;
		info->key = expression->key;
		info->value = expression->value;
		break;
	}
	case CLAP_EVENT_PARAM_VALUE: {
		const clap_event_param_value_t *param = (const clap_event_param_value_t *)header;
		info->param_id = param->param_id;
		info->note_id = param->note_id;
		info->port_index = param->port_index;
		info->channel = param->channel;
		info->key = param->key;
		info->value = param->value;
		break;
	}
	case CLAP_EVENT_PARAM_MOD: {
		const clap_event_param_mod_t *param = (const clap_event_param_mod_t *)header;
		info->param_id = param->param_id;
		info->note_id = param->note_id;
		info->port_index = param->port_index;
		info->channel = param->channel;
		info->key = param->key;
		info->value = param->amount;
		break;
	}
	case CLAP_EVENT_PARAM_GESTURE_BEGIN:
	case CLAP_EVENT_PARAM_GESTURE_END: {
		const clap_event_param_gesture_t *gesture =
			(const clap_event_param_gesture_t *)header;
		info->param_id = gesture->param_id;
		break;
	}
	case CLAP_EVENT_TRANSPORT: {
		const clap_event_transport_t *transport = (const clap_event_transport_t *)header;
		pwclap_event_info_from_transport(transport, info);
		break;
	}
	case CLAP_EVENT_MIDI: {
		const clap_event_midi_t *midi = (const clap_event_midi_t *)header;
		info->port_index = midi->port_index;
		info->data_size = pwclap_midi_length(midi->data[0]);
		if (info->data_size > sizeof(midi->data)) {
			info->data_size = sizeof(midi->data);
		}
		break;
	}
	case CLAP_EVENT_MIDI_SYSEX: {
		const clap_event_midi_sysex_t *sysex = (const clap_event_midi_sysex_t *)header;
		info->port_index = sysex->port_index;
		info->data_size = sysex->buffer != NULL ? sysex->size : 0;
		break;
	}
	case CLAP_EVENT_MIDI2: {
		const clap_event_midi2_t *midi = (const clap_event_midi2_t *)header;
		info->port_index = midi->port_index;
		for (int i = 0; i < 4; i++) {
			info->midi2[i] = midi->data[i];
		}
		break;
	}
	default:
		break;
	}
	return 1;
}

uint32_t pwclap_event_list_get_data(const pwclap_event_list *list, uint32_t index,
                                    uint8_t *data, uint32_t capacity) {
	if (list == NULL || data == NULL || index >= list->size) {
		return 0;
	}
	const clap_event_header_t *header = list->items[index];
	if (header == NULL || header->space_id != 0) {
		return 0;
	}
	if (header->type == CLAP_EVENT_MIDI) {
		const clap_event_midi_t *midi = (const clap_event_midi_t *)header;
		uint32_t size = pwclap_midi_length(midi->data[0]);
		if (size > sizeof(midi->data)) {
			size = sizeof(midi->data);
		}
		if (capacity < size) {
			return 0;
		}
		memcpy(data, midi->data, size);
		return size;
	}
	if (header->type == CLAP_EVENT_MIDI_SYSEX) {
		const clap_event_midi_sysex_t *sysex = (const clap_event_midi_sysex_t *)header;
		if (sysex->buffer == NULL || sysex->size == 0) {
			return 0;
		}
		uint32_t size = sysex->size;
		if (capacity < size) {
			return 0;
		}
		memcpy(data, sysex->buffer, size);
		return size;
	}
	return 0;
}

const clap_input_events_t *pwclap_event_list_input(const pwclap_event_list *list) {
	return list == NULL ? NULL : &list->in;
}

const clap_output_events_t *pwclap_event_list_output(const pwclap_event_list *list) {
	return list == NULL ? NULL : &list->out;
}

bool pwclap_plugin_params_flush(const clap_plugin_t *plugin, pwclap_event_list *in,
                                pwclap_event_list *out) {
	const clap_plugin_params_t *params = pwclap_params(plugin);
	if (params == NULL || params->flush == NULL) {
		return false;
	}
	params->flush(plugin, in != NULL ? &in->in : NULL, out != NULL ? &out->out : NULL);
	return true;
}

// ---------------------------------------------------------------------------
// Processing
// ---------------------------------------------------------------------------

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
                              pwclap_event_list *out_events) {
	if (plugin == NULL || plugin->process == NULL || frames == 0) {
		return CLAP_PROCESS_ERROR;
	}
	if (in_port_count > 0 && in_port_channels == NULL) {
		return CLAP_PROCESS_ERROR;
	}
	if (out_port_count > 0 && out_port_channels == NULL) {
		return CLAP_PROCESS_ERROR;
	}
	clap_audio_buffer_t *audio_in = NULL;
	clap_audio_buffer_t *audio_out = NULL;
	if (in_port_count > 0) {
		audio_in = calloc(in_port_count, sizeof(*audio_in));
		if (audio_in == NULL) {
			return CLAP_PROCESS_ERROR;
		}
	}
	if (out_port_count > 0) {
		audio_out = calloc(out_port_count, sizeof(*audio_out));
		if (audio_out == NULL) {
			free(audio_in);
			return CLAP_PROCESS_ERROR;
		}
	}
	uint32_t in_offset = 0;
	for (uint32_t i = 0; i < in_port_count; i++) {
		const uint32_t channels = in_port_channels[i];
		audio_in[i].channel_count = channels;
		audio_in[i].latency = 0;
		audio_in[i].constant_mask = 0;
		if (in_data32 != NULL) {
			audio_in[i].data32 = &in_data32[in_offset];
		} else if (in_data64 != NULL) {
			audio_in[i].data64 = &in_data64[in_offset];
		}
		in_offset += channels;
	}
	uint32_t out_offset = 0;
	for (uint32_t i = 0; i < out_port_count; i++) {
		const uint32_t channels = out_port_channels[i];
		audio_out[i].channel_count = channels;
		audio_out[i].latency = 0;
		audio_out[i].constant_mask = 0;
		if (out_data32 != NULL) {
			audio_out[i].data32 = &out_data32[out_offset];
		} else if (out_data64 != NULL) {
			audio_out[i].data64 = &out_data64[out_offset];
		}
		out_offset += channels;
	}

	clap_event_transport_t transport_event;
	const clap_event_transport_t *transport_ptr = NULL;
	if (transport != NULL) {
		memset(&transport_event, 0, sizeof(transport_event));
		transport_event.header.size = sizeof(transport_event);
		transport_event.header.time = 0;
		transport_event.header.space_id = 0;
		transport_event.header.type = CLAP_EVENT_TRANSPORT;
		transport_event.flags = transport->flags;
		transport_event.song_pos_beats = transport->song_pos_beats;
		transport_event.song_pos_seconds = transport->song_pos_seconds;
		transport_event.tempo = transport->tempo;
		transport_event.tempo_inc = transport->tempo_inc;
		transport_event.loop_start_beats = transport->loop_start_beats;
		transport_event.loop_end_beats = transport->loop_end_beats;
		transport_event.loop_start_seconds = transport->loop_start_seconds;
		transport_event.loop_end_seconds = transport->loop_end_seconds;
		transport_event.bar_start = transport->bar_start;
		transport_event.bar_number = transport->bar_number;
		transport_event.tsig_num = transport->tsig_num;
		transport_event.tsig_denom = transport->tsig_denom;
		transport_ptr = &transport_event;
	}

	clap_process_t process;
	memset(&process, 0, sizeof(process));
	process.steady_time = steady_time;
	process.frames_count = frames;
	process.transport = transport_ptr;
	process.audio_inputs = audio_in;
	process.audio_outputs = audio_out;
	process.audio_inputs_count = in_port_count;
	process.audio_outputs_count = out_port_count;
	if (in_events != NULL) {
		process.in_events = &in_events->in;
	}
	if (out_events != NULL) {
		process.out_events = &out_events->out;
	}
	const int32_t status = plugin->process(plugin, &process);
	free(audio_in);
	free(audio_out);
	return status;
}

// ---------------------------------------------------------------------------
// GUI
// ---------------------------------------------------------------------------

static const clap_plugin_gui_t *pwclap_gui_ext(const clap_plugin_t *plugin) {
	return (const clap_plugin_gui_t *)pwclap_plugin_extension(plugin, CLAP_EXT_GUI);
}

static const char *pwclap_gui_api(const char *api) {
	if (api == NULL) {
		return NULL;
	}
	if (strcmp(api, CLAP_WINDOW_API_WIN32) == 0) {
		return CLAP_WINDOW_API_WIN32;
	}
	if (strcmp(api, CLAP_WINDOW_API_COCOA) == 0) {
		return CLAP_WINDOW_API_COCOA;
	}
	if (strcmp(api, CLAP_WINDOW_API_UIKIT) == 0) {
		return CLAP_WINDOW_API_UIKIT;
	}
	if (strcmp(api, CLAP_WINDOW_API_X11) == 0) {
		return CLAP_WINDOW_API_X11;
	}
	if (strcmp(api, CLAP_WINDOW_API_WAYLAND) == 0) {
		return CLAP_WINDOW_API_WAYLAND;
	}
	return api;
}

int pwclap_gui_available(const clap_plugin_t *plugin) {
	return pwclap_gui_ext(plugin) != NULL ? 1 : 0;
}

bool pwclap_gui_get_preferred_api(const clap_plugin_t *plugin, const char **api,
                                  bool *is_floating) {
	const clap_plugin_gui_t *gui = pwclap_gui_ext(plugin);
	if (gui == NULL || gui->get_preferred_api == NULL || api == NULL ||
	    is_floating == NULL) {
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

bool pwclap_gui_is_api_supported(const clap_plugin_t *plugin, const char *api,
                                 bool is_floating) {
	const clap_plugin_gui_t *gui = pwclap_gui_ext(plugin);
	if (gui == NULL || gui->is_api_supported == NULL || api == NULL) {
		return false;
	}
	return gui->is_api_supported(plugin, pwclap_gui_api(api), is_floating);
}

bool pwclap_gui_create(const clap_plugin_t *plugin, const char *api, bool is_floating) {
	const clap_plugin_gui_t *gui = pwclap_gui_ext(plugin);
	if (gui == NULL || gui->create == NULL || api == NULL) {
		return false;
	}
	return gui->create(plugin, pwclap_gui_api(api), is_floating);
}

void pwclap_gui_destroy(const clap_plugin_t *plugin) {
	const clap_plugin_gui_t *gui = pwclap_gui_ext(plugin);
	if (gui != NULL && gui->destroy != NULL) {
		gui->destroy(plugin);
	}
}

bool pwclap_gui_set_scale(const clap_plugin_t *plugin, double scale) {
	const clap_plugin_gui_t *gui = pwclap_gui_ext(plugin);
	if (gui == NULL || gui->set_scale == NULL || scale <= 0) {
		return false;
	}
	return gui->set_scale(plugin, scale);
}

bool pwclap_gui_get_size(const clap_plugin_t *plugin, uint32_t *width, uint32_t *height) {
	const clap_plugin_gui_t *gui = pwclap_gui_ext(plugin);
	if (gui == NULL || gui->get_size == NULL || width == NULL || height == NULL) {
		return false;
	}
	uint32_t w = 0;
	uint32_t h = 0;
	if (!gui->get_size(plugin, &w, &h)) {
		return false;
	}
	*width = w;
	*height = h;
	return true;
}

bool pwclap_gui_can_resize(const clap_plugin_t *plugin) {
	const clap_plugin_gui_t *gui = pwclap_gui_ext(plugin);
	if (gui == NULL || gui->can_resize == NULL) {
		return false;
	}
	return gui->can_resize(plugin);
}

bool pwclap_gui_get_resize_hints(const clap_plugin_t *plugin,
                                 pwclap_gui_resize_hints *hints) {
	const clap_plugin_gui_t *gui = pwclap_gui_ext(plugin);
	if (gui == NULL || gui->get_resize_hints == NULL || hints == NULL) {
		return false;
	}
	clap_gui_resize_hints_t native;
	memset(&native, 0, sizeof(native));
	if (!gui->get_resize_hints(plugin, &native)) {
		return false;
	}
	hints->can_resize_horizontally = native.can_resize_horizontally;
	hints->can_resize_vertically = native.can_resize_vertically;
	hints->preserve_aspect_ratio = native.preserve_aspect_ratio;
	hints->aspect_ratio_width = native.aspect_ratio_width;
	hints->aspect_ratio_height = native.aspect_ratio_height;
	return true;
}

bool pwclap_gui_adjust_size(const clap_plugin_t *plugin, uint32_t *width, uint32_t *height) {
	const clap_plugin_gui_t *gui = pwclap_gui_ext(plugin);
	if (gui == NULL || gui->adjust_size == NULL || width == NULL || height == NULL) {
		return false;
	}
	return gui->adjust_size(plugin, width, height);
}

bool pwclap_gui_set_size(const clap_plugin_t *plugin, uint32_t width, uint32_t height) {
	const clap_plugin_gui_t *gui = pwclap_gui_ext(plugin);
	if (gui == NULL || gui->set_size == NULL) {
		return false;
	}
	return gui->set_size(plugin, width, height);
}

static bool pwclap_gui_set_window(const clap_plugin_t *plugin, const char *api,
                                  clap_xwnd window, bool transient) {
	const clap_plugin_gui_t *gui = pwclap_gui_ext(plugin);
	if (gui == NULL || api == NULL) {
		return false;
	}
	if (strcmp(pwclap_gui_api(api), CLAP_WINDOW_API_X11) != 0) {
		return false;
	}
	clap_window_t parent;
	memset(&parent, 0, sizeof(parent));
	parent.api = pwclap_gui_api(api);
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

bool pwclap_gui_set_parent(const clap_plugin_t *plugin, const char *api, clap_xwnd window) {
	return pwclap_gui_set_window(plugin, api, window, false);
}

bool pwclap_gui_set_transient(const clap_plugin_t *plugin, const char *api,
                              clap_xwnd window) {
	return pwclap_gui_set_window(plugin, api, window, true);
}

void pwclap_gui_suggest_title(const clap_plugin_t *plugin, const char *title) {
	const clap_plugin_gui_t *gui = pwclap_gui_ext(plugin);
	if (gui != NULL && gui->suggest_title != NULL && title != NULL) {
		gui->suggest_title(plugin, title);
	}
}

bool pwclap_gui_show(const clap_plugin_t *plugin) {
	const clap_plugin_gui_t *gui = pwclap_gui_ext(plugin);
	if (gui == NULL || gui->show == NULL) {
		return false;
	}
	return gui->show(plugin);
}

bool pwclap_gui_hide(const clap_plugin_t *plugin) {
	const clap_plugin_gui_t *gui = pwclap_gui_ext(plugin);
	if (gui == NULL || gui->hide == NULL) {
		return false;
	}
	return gui->hide(plugin);
}
