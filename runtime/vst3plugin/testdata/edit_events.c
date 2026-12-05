/*
 * A minimal VST2 plugin used by the VST3 wrapper edit-queue tests.
 *
 * It passes audio through and, on every process call, reports one complete
 * parameter edit gesture through the host callback:
 *
 *   audioMasterBeginEdit
 *   audioMasterAutomate
 *   audioMasterEndEdit
 *   audioMasterUpdateDisplay
 *
 * The VST3 wrapper must route only audioMasterAutomate to its
 * outputParameterChanges queue and keep the gesture notifications for the
 * controller.
 *
 * Build (Linux):
 *   cc -shared -fPIC -o edit_events.so edit_events.c
 */
#include <stdint.h>
#include <string.h>

typedef struct CPlugin CPlugin;

typedef int64_t (*HostCallback)(CPlugin *plugin, int32_t opcode, int32_t index,
                                int64_t value, void *ptr, float opt);
typedef int64_t (*DispatchProc)(CPlugin *plugin, int32_t opcode, int32_t index,
                                int64_t value, void *ptr, float opt);
typedef void (*ProcessFloatFunc)(CPlugin *plugin, float **inputs, float **outputs,
                                 int32_t sampleFrames);
typedef void (*SetParameterProc)(CPlugin *plugin, int32_t index, float parameter);
typedef float (*GetParameterProc)(CPlugin *plugin, int32_t index);

struct CPlugin {
	int32_t magic;
	DispatchProc dispatcher;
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

enum {
	effOpen = 0,
	effClose = 1,
	effGetParamLabel = 6,
	effGetParamDisplay = 7,
	effGetParamName = 8,
	effSetSampleRate = 10,
	effSetBufferSize = 11,
	effCanBeAutomated = 26,
	effGetEffectName = 45,
	effGetPlugCategory = 35,
	effGetVendorString = 47,
	effGetProductString = 48,
	effGetVendorVersion = 49,
	effCanDo = 51,
	effGetParameterProperties = 56,
	effGetVstVersion = 58
};

/* VST2 audioMaster opcodes. */
enum {
	audioMasterAutomate = 0,
	audioMasterUpdateDisplay = 37,
	audioMasterBeginEdit = 38,
	audioMasterEndEdit = 39
};

enum { effFlagsCanReplacing = 1 << 4 };

static HostCallback hostCallback = 0;
static int32_t processCount = 0;
static float parameterValue = 0.5f;

static void copyAscii(char *dst, const char *src, int size) {
	int i = 0;
	while (src[i] && i < size - 1) {
		dst[i] = src[i];
		i++;
	}
	dst[i] = '\0';
}

static int64_t dispatch(CPlugin *plugin, int32_t opcode, int32_t index,
                        int64_t value, void *ptr, float opt) {
	(void)plugin;
	(void)value;
	(void)opt;
	switch (opcode) {
	case effOpen:
		return 0;
	case effClose:
		return 0;
	case effGetParamName:
		if (index == 0 && ptr)
			copyAscii(ptr, "Edit", 32);
		return 0;
	case effGetParamLabel:
		if (ptr)
			copyAscii(ptr, "", 8);
		return 0;
	case effGetParamDisplay:
		if (ptr)
			copyAscii(ptr, "edit", 8);
		return 0;
	case effSetSampleRate:
		return 0;
	case effSetBufferSize:
		return 0;
	case effCanBeAutomated:
		return index == 0 ? 1 : 0;
	case effGetEffectName:
		if (ptr)
			copyAscii(ptr, "Edit Events", 32);
		return 1;
	case effGetPlugCategory:
		return 1; /* kPlugCategEffect */
	case effGetVendorString:
		if (ptr)
			copyAscii(ptr, "nyarla", 64);
		return 1;
	case effGetProductString:
		if (ptr)
			copyAscii(ptr, "plugwith edit fixture", 64);
		return 1;
	case effGetVendorVersion:
		return 1000;
	case effCanDo:
		if (ptr && strcmp(ptr, "supportsDouble") == 0)
			return 1;
		return 0;
	case effGetParameterProperties:
		if (ptr) {
			/* The VST2 host reads flags as an int32 field. */
			*(int32_t *)ptr = 2; /* kParameterUsesIntegerMinMax */
		}
		return 1;
	case effGetVstVersion:
		return 2400;
	}
	return 0;
}

static void processFloat(CPlugin *plugin, float **inputs, float **outputs,
                         int32_t sampleFrames) {
	int32_t channel;
	int32_t frame;
	for (channel = 0; channel < plugin->numOutputs; channel++) {
		for (frame = 0; frame < sampleFrames; frame++)
			outputs[channel][frame] = inputs[channel][frame];
	}
	processCount++;
	if (hostCallback) {
		float value = (float)((processCount % 4) + 1) / 4.0f;
		hostCallback(plugin, audioMasterBeginEdit, 0, 0, 0, 0);
		hostCallback(plugin, audioMasterAutomate, 0, 0, 0, value);
		hostCallback(plugin, audioMasterEndEdit, 0, 0, 0, 0);
		hostCallback(plugin, audioMasterUpdateDisplay, 0, 0, 0, 0);
	}
}

static void setParameter(CPlugin *plugin, int32_t index, float value) {
	(void)plugin;
	if (index == 0)
		parameterValue = value;
}

static float getParameter(CPlugin *plugin, int32_t index) {
	(void)plugin;
	return index == 0 ? parameterValue : 0;
}

static CPlugin plugin = {
	.magic = 0x56737450, /* 'VstP' */
	.dispatcher = dispatch,
	.processFloat = processFloat,
	.setParameter = setParameter,
	.getParameter = getParameter,
	.numPrograms = 0,
	.numParams = 1,
	.numInputs = 2,
	.numOutputs = 2,
	.flags = effFlagsCanReplacing,
	.uniqueID = 0x74657365, /* 'tese' */
	.version = 1000,
};

CPlugin *VSTPluginMain(HostCallback host) {
	hostCallback = host;
	processCount = 0;
	parameterValue = 0.5f;
	return &plugin;
}
