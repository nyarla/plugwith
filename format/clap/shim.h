#pragma once

#include <stdint.h>

#include "clap/entry.h"
#include "clap/plugin.h"
#include "clap/factory/plugin-factory.h"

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
