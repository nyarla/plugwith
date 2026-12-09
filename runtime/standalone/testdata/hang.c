/*
 * A native VST2 plugin fixture whose entry point never returns. It is used
 * to check that the standalone probe timeout actually terminates a plugin
 * that hangs inside dlopen/VSTPluginMain.
 *
 * The AEffect layout mirrors lib/vst2's CPlugin. The dispatch function is
 * never reached because VSTPluginMain does not return.
 */
#include <stdint.h>
#include <unistd.h>

typedef struct CPlugin CPlugin;

typedef int64_t (*HostCallback)(CPlugin *plugin, int32_t opcode, int32_t index,
                                int64_t value, void *ptr, float opt);
typedef void (*ProcessFloatFunc)(CPlugin *plugin, float **inputs, float **outputs,
                                 int32_t sampleFrames);
typedef void (*SetParameterProc)(CPlugin *plugin, int32_t index, float parameter);
typedef float (*GetParameterProc)(CPlugin *plugin, int32_t index);

struct CPlugin {
	int32_t magic;
	int64_t (*dispatcher)(CPlugin *plugin, int32_t opcode, int32_t index,
	                      int64_t value, void *ptr, float opt);
	ProcessFloatFunc process;
	SetParameterProc setParameter;
	GetParameterProc getParameter;
	int32_t numPrograms;
	int32_t numParams;
	int32_t numInputs;
	int32_t numOutputs;
	int32_t flags;
	int64_t resvd1;
	int64_t resvd2;
	int32_t initialDelay;
	int32_t realQualities;
	int32_t offQualities;
	float ioRatio;
	void *object;
	void *user;
	int32_t uniqueID;
	int32_t version;
	ProcessFloatFunc processFloat;
	ProcessFloatFunc processDouble;
	char future[56];
};

static int64_t dispatch(CPlugin *plugin, int32_t opcode, int32_t index,
                        int64_t value, void *ptr, float opt) {
	(void)plugin;
	(void)opcode;
	(void)index;
	(void)value;
	(void)ptr;
	(void)opt;
	return 0;
}

static CPlugin plugin = {
	.magic = 0x56737450, /* 'VstP' */
	.dispatcher = dispatch,
	.numInputs = 1,
	.numOutputs = 1,
	.uniqueID = 0x68616e67, /* 'hang' */
};

__attribute__((visibility("default")))
CPlugin *VSTPluginMain(HostCallback host) {
	(void)host;
	for (;;)
		sleep(60);
	return &plugin;
}
