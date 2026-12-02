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
