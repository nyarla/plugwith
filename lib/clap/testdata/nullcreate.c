/* A CLAP library whose factory cannot create its advertised plugin. */
#include <stdbool.h>
#include <string.h>

#include "clap/entry.h"
#include "clap/plugin.h"
#include "clap/factory/plugin-factory.h"

static const char *const features[] = {
	"audio-effect",
	NULL,
};

static const clap_plugin_descriptor_t descriptor = {
	.clap_version = CLAP_VERSION_INIT,
	.id = "jp.nyarla.plugwith.nullcreate",
	.name = "Null Create",
	.vendor = "nyarla",
	.version = "1.0.0",
	.features = features,
};

static uint32_t get_plugin_count(const clap_plugin_factory_t *factory) {
	(void)factory;
	return 1;
}

static const clap_plugin_descriptor_t *get_plugin_descriptor(
	const clap_plugin_factory_t *factory, uint32_t index) {
	(void)factory;
	return index == 0 ? &descriptor : NULL;
}

static const clap_plugin_t *create_plugin(const clap_plugin_factory_t *factory,
                                          const clap_host_t *host,
                                          const char *plugin_id) {
	(void)factory;
	(void)host;
	(void)plugin_id;
	return NULL;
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
