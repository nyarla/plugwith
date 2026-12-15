/*
 * Minimal VST2 plugin used to verify that the VST2 wrapper forwards the outer
 * host's time-info availability to an inner VST2 plugin. It copies its input
 * to the output only when audioMasterGetTime returns a pointer and
 * audioMasterCanDo("sendVstTimeInfo") confirms the capability.
 */
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

typedef struct CPlugin CPlugin;
typedef int64_t (*HostCallback)(CPlugin *plugin, int32_t opcode, int32_t index,
                                int64_t value, void *ptr, float opt);
typedef intptr_t (*DispatchProc)(CPlugin *plugin, int32_t opcode, int32_t index,
                                 intptr_t value, void *ptr, float opt);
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

typedef struct {
	CPlugin effect;
	HostCallback host;
} TimeInfoPlugin;

enum {
	effOpen = 0,
	effClose = 1,
	effGetParamLabel = 6,
	effGetParamDisplay = 7,
	effGetParamName = 8,
	effSetSampleRate = 10,
	effSetBufferSize = 11,
	effMainsChanged = 12,
	effCanBeAutomated = 26,
	effGetPlugCategory = 35,
	effGetEffectName = 45,
	effGetVendorString = 47,
	effGetProductString = 48,
	effGetVendorVersion = 49,
	effCanDo = 51,
	effGetTailSize = 52,
	effGetParameterProperties = 56,
	effGetVstVersion = 58,
	effGetNumMidiInputChannels = 78,
	effGetNumMidiOutputChannels = 79
};

enum {
	audioMasterGetTime = 7,
	audioMasterCanDo = 37
};

enum {
	effFlagsCanReplacing = 1 << 4
};

static float parameterValues[] = {0.5f};

static void copyAscii(char *dst, const char *src, int size) {
	int i = 0;
	while (src[i] && i < size - 1) {
		dst[i] = src[i];
		i++;
	}
	dst[i] = '\0';
}

static int hostProvidesTime(TimeInfoPlugin *plugin) {
	if (plugin->host == NULL)
		return 0;
	intptr_t info = plugin->host(&plugin->effect, audioMasterGetTime, 0,
	                             0x7fffffff, NULL, 0);
	char capability[] = "sendVstTimeInfo";
	intptr_t can = plugin->host(&plugin->effect, audioMasterCanDo, 0, 0,
	                            capability, 0);
	return info != 0 && can != 0;
}

static intptr_t dispatch(CPlugin *effect, int32_t opcode, int32_t index,
                         intptr_t value, void *ptr, float opt) {
	(void)value;
	(void)opt;
	switch (opcode) {
	case effOpen:
	case effClose:
	case effSetSampleRate:
	case effSetBufferSize:
	case effMainsChanged:
		return 0;
	case effGetParamLabel:
		copyAscii(ptr, "", 8);
		return 0;
	case effGetParamDisplay:
		copyAscii(ptr, "0.50", 8);
		return 0;
	case effGetParamName:
		if (index == 0)
			copyAscii(ptr, "Time", 8);
		return 0;
	case effCanBeAutomated:
		return index == 0 ? 1 : 0;
	case effGetPlugCategory:
		return 1; /* kPlugCategEffect */
	case effGetEffectName:
		copyAscii(ptr, "TimeInfo", 32);
		return 1;
	case effGetVendorString:
		copyAscii(ptr, "nyarla", 64);
		return 1;
	case effGetProductString:
		copyAscii(ptr, "time info fixture", 64);
		return 1;
	case effGetVendorVersion:
		return 1000;
	case effCanDo:
		if (strcmp(ptr, "supportsDouble") == 0)
			return 0;
		return 0;
	case effGetTailSize:
		return 0;
	case effGetParameterProperties:
		if (ptr != NULL && index == 0) {
			memset(ptr, 0, 152);
			return 1;
		}
		return 0;
	case effGetVstVersion:
		return 2400;
	case effGetNumMidiInputChannels:
	case effGetNumMidiOutputChannels:
		return 0;
	}
	return 0;
}

static void processFloat(CPlugin *effect, float **inputs, float **outputs,
                         int32_t sampleFrames) {
	TimeInfoPlugin *plugin = (TimeInfoPlugin *)effect;
	const int passes = hostProvidesTime(plugin);
	int32_t channel;
	int32_t frame;
	for (channel = 0; channel < effect->numOutputs; channel++) {
		for (frame = 0; frame < sampleFrames; frame++) {
			outputs[channel][frame] =
				passes && channel < effect->numInputs
					? inputs[channel][frame]
					: 0.0f;
		}
	}
}

static void setParameter(CPlugin *effect, int32_t index, float value) {
	(void)effect;
	if (index >= 0 && index < 1)
		parameterValues[index] = value;
}

static float getParameter(CPlugin *effect, int32_t index) {
	(void)effect;
	if (index < 0 || index >= 1)
		return 0;
	return parameterValues[index];
}

static TimeInfoPlugin plugin = {
	.effect = {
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
		.initialDelay = 0,
		.uniqueID = 0x74696d65, /* 'time' */
		.version = 1000,
	},
};

CPlugin *VSTPluginMain(HostCallback host) {
	plugin.host = host;
	parameterValues[0] = 0.5f;
	return &plugin.effect;
}
