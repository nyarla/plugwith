/* A shared library that exports clap_entry but no plugin factory. */
#include <stdbool.h>

#include "clap/entry.h"

static bool bad_init(const char *plugin_path) {
	(void)plugin_path;
	return true;
}

static void bad_deinit(void) {}

static const void *bad_get_factory(const char *factory_id) {
	(void)factory_id;
	return 0;
}

CLAP_EXPORT const clap_plugin_entry_t clap_entry = {
	.clap_version = CLAP_VERSION_INIT,
	.init = bad_init,
	.deinit = bad_deinit,
	.get_factory = bad_get_factory,
};
