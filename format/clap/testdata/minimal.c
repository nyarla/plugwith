/*
 * A minimal native CLAP plugin library used by the format/clap tests.
 *
 * It exposes a single plugin descriptor and no audio processing, which is
 * enough to exercise Preflight, the entry lifecycle and descriptor
 * enumeration.
 *
 * Build (Linux):
 *   cc -shared -fPIC -I ../../../include -o minimal.clap minimal.c
 */
#include <stdbool.h>
#include <string.h>

#include "clap/entry.h"
#include "clap/plugin.h"
#include "clap/factory/plugin-factory.h"

static const char *const features[] = {
	"audio-effect",
	"stereo",
	NULL,
};

static const clap_plugin_descriptor_t descriptor = {
	.clap_version = CLAP_VERSION_INIT,
	.id = "jp.nyarla.plugwith.test",
	.name = "Gain",
	.vendor = "nyarla",
	.url = "https://example.com/plugwith",
	.manual_url = "https://example.com/plugwith/manual",
	.support_url = "https://example.com/plugwith/support",
	.version = "1.2.3",
	.description = "plugwith test plugin",
	.features = features,
};

#ifdef PLUGWITH_BUNDLED
static const char *const second_features[] = {
	"instrument",
	NULL,
};

static const clap_plugin_descriptor_t second_descriptor = {
	.clap_version = CLAP_VERSION_INIT,
	.id = "jp.nyarla.plugwith.synth",
	.name = "Synth",
	.vendor = "nyarla",
	.version = "0.1.0",
	.features = second_features,
};
#endif

static uint32_t get_plugin_count(const clap_plugin_factory_t *factory) {
	(void)factory;
#ifdef PLUGWITH_BUNDLED
	return 2;
#else
	return 1;
#endif
}

static const clap_plugin_descriptor_t *get_plugin_descriptor(
	const clap_plugin_factory_t *factory, uint32_t index) {
	(void)factory;
#ifdef PLUGWITH_BUNDLED
	if (index == 1) {
		return &second_descriptor;
	}
#endif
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
