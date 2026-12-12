/*
 * A minimal native VST2 plugin used by the host tests.
 *
 * It implements just enough of the VST2 AEffect interface to exercise
 * plugin inspection: identity, parameters, programs, capabilities and
 * parameter properties. It does no audio processing.
 *
 * Build (Linux):
 *   cc -shared -fPIC -o gain.so gain.c
 */
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

/* Test-only overrides are ignored unless PW_TEST_OVERRIDE=1. This keeps an
 * exported PW_TEST_* value in a developer shell from changing the defaults
 * that the existing tests rely on. */
static const char *testOverride(const char *name) {
	const char *enabled = getenv("PW_TEST_OVERRIDE");
	if (enabled == NULL || strcmp(enabled, "1") != 0)
		return NULL;
	return getenv(name);
}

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

typedef struct {
	float stepFloat;
	float smallStepFloat;
	float largeStepFloat;
	char label[64];
	int32_t flags;
	int32_t minInteger;
	int32_t maxInteger;
	int32_t stepInteger;
	int32_t largeStepInteger;
	char shortLabel[8];
	int16_t displayIndex;
	int16_t category;
	int16_t numParametersInCategory;
	int16_t reserved;
	char categoryLabel[24];
	char future[16];
} ParameterProperties;

enum {
	effOpen = 0,
	effClose = 1,
	effGetProgram = 3,
	effGetProgramName = 5,
	effGetParamLabel = 6,
	effGetParamDisplay = 7,
	effGetParamName = 8,
	effSetSampleRate = 10,
	effSetBufferSize = 11,
	effCanBeAutomated = 26,
	effGetProgramNameIndexed = 29,
	effGetEffectName = 45,
	effGetPlugCategory = 35,
	effGetVendorString = 47,
	effGetProductString = 48,
	effGetVendorVersion = 49,
	effCanDo = 51,
	effGetTailSize = 52,
	effGetParameterProperties = 56,
	effGetVstVersion = 58
};

enum {
	effFlagsCanReplacing = 1 << 4,
	effFlagsProgramChunks = 1 << 5,
	effFlagsIsSynth = 1 << 8
};

static char *parameterNames[] = {"Gain", "Mode"};
static char *programNames[] = {"Init", "Loud"};
static float parameterValues[] = {0.5f, 1.0f};
static int32_t currentProgram = 0;
static int32_t sampleRate = 0;
static int32_t bufferSize = 0;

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
	case effGetProgram:
		return currentProgram;
	case effGetProgramName:
		copyAscii(ptr, programNames[currentProgram], 24);
		return 0;
	case effGetProgramNameIndexed:
		if (index < 0 || index >= plugin->numPrograms)
			return 0;
		copyAscii(ptr, programNames[index], 24);
		return 1;
	case effGetParamLabel:
		if (index == 1)
			copyAscii(ptr, "", 8);
		else
			copyAscii(ptr, "db", 8);
		return 0;
	case effGetParamDisplay: {
		char buf[8];
		float v = parameterValues[index];
		int scaled = (int)((v < 0 ? -v : v) * 100 + 0.5f);
		/* No snprintf to keep the fixture dependency free. */
		buf[0] = v < 0 ? '-' : '+';
		buf[1] = '0' + (char)((scaled / 100) % 10);
		buf[2] = '.';
		buf[3] = '0' + (char)((scaled / 10) % 10);
		buf[4] = '0' + (char)(scaled % 10);
		buf[5] = '\0';
		copyAscii(ptr, buf, 8);
		return 0;
	}
	case effGetParamName:
		copyAscii(ptr, parameterNames[index], 8);
		return 0;
	case effSetSampleRate:
		sampleRate = (int32_t)opt;
		return 0;
	case effSetBufferSize:
		bufferSize = (int32_t)value;
		return 0;
	case effCanBeAutomated:
		return index == 1 ? 0 : 1;
	case effGetEffectName:
		copyAscii(ptr, "Gain", 32);
		return 1;
	case effGetPlugCategory:
		return 1; /* kPlugCategEffect */
	case effGetVendorString:
		copyAscii(ptr, "nyarla", 64);
		return 1;
	case effGetProductString:
		copyAscii(ptr, "plugwith test plugin", 64);
		return 1;
	case effGetVendorVersion:
		return 1234;
	case effGetTailSize: {
		/* PW_TEST_TAIL_SIZE lets tests exercise 0, 1 (unknown) and
		 * negative tail answers with the same fixture. */
		const char *tail = testOverride("PW_TEST_TAIL_SIZE");
		if (tail != NULL)
			return (int64_t)atoi(tail);
		return 321;
	}
	case effCanDo:
		if (strcmp(ptr, "supportsDouble") == 0)
			return 1;
		if (strcmp(ptr, "bypass") == 0)
			return -1;
		return 0;
	case effGetParameterProperties: {
		ParameterProperties *props = ptr;
		props->flags = 0;
		if (index == 0) {
			/* kParameterIsAutomatable only, plus integer range. */
			props->flags = 2; /* kParameterUsesIntegerMinMax */
			props->minInteger = 0;
			props->maxInteger = 100;
			props->stepInteger = 1;
		}
		if (index == 1) {
			props->flags = 1; /* kParameterIsSwitch */
			copyAscii(props->shortLabel, "Mode", 8);
		}
		return 1;
	}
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
}

static void setParameter(CPlugin *plugin, int32_t index, float value) {
	if (index >= 0 && index < plugin->numParams)
		parameterValues[index] = value;
}

static float getParameter(CPlugin *plugin, int32_t index) {
	(void)plugin;
	if (index < 0 || index >= plugin->numParams)
		return 0;
	return parameterValues[index];
}

static CPlugin plugin = {
	.magic = 0x56737450, /* 'VstP' */
	.dispatcher = dispatch,
	.processFloat = processFloat,
	.setParameter = setParameter,
	.getParameter = getParameter,
	.numPrograms = 2,
	.numParams = 2,
	.numInputs = 2,
	.numOutputs = 2,
	.flags = effFlagsCanReplacing | effFlagsProgramChunks,
	.initialDelay = 42,
	.uniqueID = 0x74736574, /* 'test' */
	.version = 1000,
};

CPlugin *VSTPluginMain(HostCallback host) {
	(void)host;
	/* PW_TEST_INITIAL_DELAY lets tests exercise invalid and zero
	 * AEffect.InitialDelay values with the same fixture. */
	const char *delay = testOverride("PW_TEST_INITIAL_DELAY");
	plugin.initialDelay = delay != NULL ? (int32_t)atoi(delay) : 42;
	plugin.magic = 0x56737450;
	const char *badMagic = testOverride("PW_TEST_BAD_MAGIC");
	if (badMagic != NULL && strcmp(badMagic, "1") == 0)
		plugin.magic = 0x12345678;
	parameterValues[0] = 0.5f;
	parameterValues[1] = 1.0f;
	currentProgram = 0;
	return &plugin;
}
