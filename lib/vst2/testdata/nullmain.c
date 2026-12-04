#include "vst.h"

/* A VST2 entry point that refuses to create an instance. */
CPlugin *VSTPluginMain(HostCallback host) {
	(void)host;
	return 0;
}
