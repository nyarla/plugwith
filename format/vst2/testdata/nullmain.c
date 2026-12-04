/*
 * A shared library with a VSTPluginMain entry point that returns NULL. It is
 * used to test the instantiation failure path after a successful load.
 */
typedef struct CPlugin CPlugin;
typedef long long (*HostCallback)(CPlugin *plugin, int opcode, int index,
                                  long long value, void *ptr, float opt);

CPlugin *VSTPluginMain(HostCallback host) {
	(void)host;
	return 0;
}
