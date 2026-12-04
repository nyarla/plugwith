/*
 * A VST2-shaped entry point that returns a pointer without the VstP magic
 * value. It is used to check that Effect/EffectHeader reject a malformed
 * AEffect instead of exposing garbage header fields.
 */
#include <stdint.h>

typedef struct CPlugin CPlugin;
typedef long long (*HostCallback)(CPlugin *plugin, int32_t opcode, int32_t index,
                                  int64_t value, void *ptr, float opt);

struct CPlugin {
	int32_t magic;
	uint8_t rest[252];
};

static struct CPlugin plugin = {
	.magic = 0x12345678,
};

CPlugin *VSTPluginMain(HostCallback host) {
	(void)host;
	return &plugin;
}
