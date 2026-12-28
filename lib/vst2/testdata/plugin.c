/*
 * Test fixture for lib/vst2.
 *
 * The fixture deliberately uses the CPlugin and callback typedefs from the
 * vendored pipelined.dev/audio/vst2 header. It exposes a few private
 * dispatcher opcodes so the Go tests can inspect state that VST2 does not
 * otherwise expose (callback results, received events, chunks, lifecycle
 * counters).
 */
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "vst.h"

#ifndef PW_VST2_FIXTURE_INPUTS
#define PW_VST2_FIXTURE_INPUTS 2
#endif
#ifndef PW_VST2_FIXTURE_OUTPUTS
#define PW_VST2_FIXTURE_OUTPUTS 2
#endif
#ifndef PW_VST2_FIXTURE_PARAM_STEP
#define PW_VST2_FIXTURE_PARAM_STEP 0
#endif
#ifndef PW_VST2_FIXTURE_MIDI_ECHO
#define PW_VST2_FIXTURE_MIDI_ECHO 0
#endif

#define PW_VST2_FIXTURE_MAX_EVENTS 16
#define PW_VST2_FIXTURE_MAX_SYSEX 512

/* Test-only overrides are ignored unless PW_TEST_OVERRIDE=1. */
static const char *testOverride(const char *name) {
	const char *enabled = getenv("PW_TEST_OVERRIDE");
	if (enabled == NULL || strcmp(enabled, "1") != 0)
		return NULL;
	return getenv(name);
}

enum {
	effOpen = 0,
	effClose = 1,
	effSetProgram = 2,
	effGetProgram = 3,
	effSetProgramName = 4,
	effGetProgramName = 5,
	effGetParamLabel = 6,
	effGetParamDisplay = 7,
	effGetParamName = 8,
	effSetSampleRate = 10,
	effSetBufferSize = 11,
	effMainsChanged = 12,
	effEditGetRect = 13,
	effEditOpen = 14,
	effEditClose = 15,
	effEditIdle = 19,
	effGetChunk = 23,
	effSetChunk = 24,
	effProcessEvents = 25,
	effCanBeAutomated = 26,
	effGetProgramNameIndexed = 29,
	effGetInputProperties = 33,
	effGetOutputProperties = 34,
	effGetPlugCategory = 35,
	effSetSpeakerArrangement = 42,
	effSetBypass = 44,
	effGetEffectName = 45,
	effGetVendorString = 47,
	effGetProductString = 48,
	effGetVendorVersion = 49,
	effCanDo = 51,
	effGetTailSize = 52,
	effGetParameterProperties = 56,
	effGetVstVersion = 58,
	effGetNumMidiInputChannels = 78,
	effGetNumMidiOutputChannels = 79,
};

enum {
	audioMasterAutomate = 0,
	audioMasterVersion = 1,
	audioMasterGetTime = 7,
	audioMasterGetSampleRate = 16,
	audioMasterGetBufferSize = 17,
	audioMasterGetCurrentProcessLevel = 23,
	audioMasterCanDo = 37,
	audioMasterProcessEvents = 8,
};

/* Private opcodes used only by the tests. */
enum {
	pwOpOpenCalls = 0x7000,
	pwOpCloseCalls,
	pwOpMainCalls,
	pwOpMainHostVersion,
	pwOpMainHostSampleRate,
	pwOpHostVersion,
	pwOpHostSampleRate,
	pwOpHostBufferSize,
	pwOpHostProcessLevel,
	pwOpEventCount,
	pwOpEventType,
	pwOpEventDelta,
	pwOpEventFlags,
	pwOpEventData,
	pwOpEventSysexLength,
	pwOpEventSysexByte,
	pwOpChunkLength,
	pwOpChunkIndex,
	pwOpChunkByte,
	pwOpSampleRate,
	pwOpBufferSize,
	pwOpActive,
	pwOpCurrentProgram,
	pwOpEditorOpenCalls,
	pwOpBypass,
	pwOpInputPropsCalls,
	pwOpOutputPropsCalls,
	pwOpSpeakerInType,
	pwOpSpeakerOutType,
	pwOpSpeakerInChannels,
	pwOpSpeakerOutChannels,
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

typedef struct {
	int16_t top;
	int16_t left;
	int16_t bottom;
	int16_t right;
} TestRect;

typedef struct {
	int32_t type;
	int32_t byteSize;
	int32_t deltaFrames;
	int32_t flags;
	int32_t noteLength;
	int32_t noteOffset;
	uint8_t data[3];
	uint8_t dataReserved;
	uint8_t detune;
	uint8_t noteOffVelocity;
	uint8_t reserved1;
	uint8_t reserved2;
} TestMidiEvent;

typedef struct {
	int32_t length;
	int32_t padding;
	int64_t reserved;
	char *data;
} TestSysExData;

typedef struct {
	int32_t type;
	int32_t byteSize;
	int32_t deltaFrames;
	int32_t flags;
	TestSysExData sysex;
	int64_t reserved;
} TestSysExEvent;

typedef struct {
	int32_t type;
	int32_t byteSize;
	int32_t deltaFrames;
	int32_t flags;
	uint8_t data[3];
	int32_t sysexLength;
	uint8_t sysex[PW_VST2_FIXTURE_MAX_SYSEX];
} TestEventRecord;

typedef struct {
	int32_t numEvents;
	void *reserved;
	void *events[PW_VST2_FIXTURE_MAX_EVENTS];
} TestEventsContainer;

typedef struct {
	HostCallback host;
	int32_t openCalls;
	int32_t closeCalls;
	int32_t sampleRate;
	int32_t bufferSize;
	int32_t active;
	int32_t currentProgram;
	int32_t editorOpenCalls;
	int32_t bypass;
	int32_t inputPropsCalls;
	int32_t outputPropsCalls;
	int32_t speakerInType;
	int32_t speakerOutType;
	int32_t speakerInChannels;
	int32_t speakerOutChannels;

	int32_t hostVersion;
	int32_t hostSampleRate;
	int32_t hostBufferSize;
	int32_t hostProcessLevel;

	int32_t mainCalls;
	int32_t mainHostVersion;
	int32_t mainHostSampleRate;

	float params[2];
	char programNames[2][24];

	int32_t eventCount;
	int32_t echoPending;
	TestEventRecord events[PW_VST2_FIXTURE_MAX_EVENTS];

	uint8_t chunk[64];
	int32_t chunkLength;
	int32_t chunkIndex;
	uint8_t chunkIndexSeen;

	TestRect rect;
} TestState;

static void copyAscii(char *dst, const char *src, int size) {
	int i = 0;
	if (size <= 0) {
		return;
	}
	while (src[i] != '\0' && i < size - 1) {
		dst[i] = src[i];
		i++;
	}
	dst[i] = '\0';
}

static int64_t callHost(CPlugin *plugin, TestState *state, int32_t opcode,
                        int32_t index, int64_t value, void *ptr, float opt) {
	if (state->host == NULL) {
		return 0;
	}
	return state->host(plugin, opcode, index, value, ptr, opt);
}

static void recordEvents(TestState *state, Events *events) {
	int32_t i;
	state->eventCount = 0;
	state->echoPending = 0;
	if (events == NULL) {
		return;
	}
	for (i = 0; i < events->numEvents && i < PW_VST2_FIXTURE_MAX_EVENTS; i++) {
		int32_t type = *(int32_t *)events->events[i];
		TestEventRecord *record = &state->events[state->eventCount++];
		memset(record, 0, sizeof(*record));
		record->type = type;
		if (type == 1) {
			TestMidiEvent *midi = (TestMidiEvent *)events->events[i];
			record->byteSize = midi->byteSize;
			record->deltaFrames = midi->deltaFrames;
			record->flags = midi->flags;
			record->data[0] = midi->data[0];
			record->data[1] = midi->data[1];
			record->data[2] = midi->data[2];
		} else if (type == 6) {
			TestSysExEvent *sysex = (TestSysExEvent *)events->events[i];
			int32_t n = sysex->sysex.length;
			int32_t j;
			if (n < 0) {
				n = 0;
			}
			if (n > (int32_t)sizeof(record->sysex)) {
				n = (int32_t)sizeof(record->sysex);
			}
			record->byteSize = sysex->byteSize;
			record->deltaFrames = sysex->deltaFrames;
			record->flags = sysex->flags;
			record->sysexLength = sysex->sysex.length;
			for (j = 0; j < n; j++) {
				record->sysex[j] = (uint8_t)sysex->sysex.data[j];
			}
		}
	}
	state->echoPending = state->eventCount > 0;
}

static int64_t dispatch(CPlugin *plugin, int32_t opcode, int32_t index,
                        int64_t value, void *ptr, float opt) {
	TestState *state;
	if (plugin == NULL) {
		return 0;
	}
	state = (TestState *)plugin->object;
	if (state == NULL) {
		return 0;
	}

	switch (opcode) {
	case effOpen:
		state->openCalls++;
		state->hostVersion = (int32_t)callHost(plugin, state, audioMasterVersion, 0, 0, NULL, 0);
		state->hostSampleRate = (int32_t)callHost(plugin, state, audioMasterGetSampleRate, 0, 0, NULL, 0);
		state->hostBufferSize = (int32_t)callHost(plugin, state, audioMasterGetBufferSize, 0, 0, NULL, 0);
		state->hostProcessLevel = (int32_t)callHost(plugin, state, audioMasterGetCurrentProcessLevel, 0, 0, NULL, 0);
		(void)callHost(plugin, state, audioMasterCanDo, 0, 0, (void *)"sendVstEvents", 0);
		return 0;
	case effClose:
		state->closeCalls++;
		free(state);
		free(plugin);
		return 0;
	case effSetProgram:
		if (value >= 0 && value < plugin->numPrograms) {
			state->currentProgram = (int32_t)value;
		}
		return 0;
	case effGetProgram:
		return state->currentProgram;
	case effSetProgramName:
		if (ptr != NULL) {
			copyAscii(state->programNames[state->currentProgram], (const char *)ptr, 24);
		}
		return 0;
	case effGetProgramName:
		copyAscii((char *)ptr, state->programNames[state->currentProgram], 24);
		return 0;
	case effGetParamLabel:
		copyAscii((char *)ptr, index == 0 ? "dB" : "", 8);
		return 0;
	case effGetParamDisplay: {
		char buf[8];
		snprintf(buf, sizeof(buf), "%.2f", index >= 0 && index < 2 ? state->params[index] : 0.0f);
		copyAscii((char *)ptr, buf, 8);
		return 0;
	}
	case effGetParamName:
		copyAscii((char *)ptr, index == 0 ? "Gain" : "Mode", 8);
		return 0;
	case effSetSampleRate:
		state->sampleRate = (int32_t)opt;
		return 0;
	case effSetBufferSize:
		state->bufferSize = (int32_t)value;
		return 0;
	case effMainsChanged:
		state->active = (int32_t)value;
		return 0;
	case effEditGetRect:
		state->rect.top = 0;
		state->rect.left = 0;
		state->rect.bottom = 240;
		state->rect.right = 320;
		if (ptr != NULL) {
			*(TestRect **)ptr = &state->rect;
		}
		return 1;
	case effEditOpen:
		state->editorOpenCalls++;
		if (testOverride("PW_TEST_REJECT_EDIT") != NULL) {
			return 0;
		}
		return 1;
	case effEditClose:
		return 0;
	case effEditIdle:
		return 0;
	case effGetChunk:
		if (ptr == NULL || state->chunkLength <= 0) {
			return 0;
		}
		*(void **)ptr = state->chunk;
		return state->chunkLength;
	case effSetChunk: {
		int32_t n = (int32_t)value;
		if (testOverride("PW_TEST_REJECT_SET_CHUNK") != NULL) {
			state->chunkLength = 0;
			return 0;
		}
		if (n < 0) {
			n = 0;
		}
		if (n > (int32_t)sizeof(state->chunk)) {
			n = (int32_t)sizeof(state->chunk);
		}
		if (ptr != NULL && n > 0) {
			memcpy(state->chunk, ptr, (size_t)n);
		}
		state->chunkLength = n;
		state->chunkIndex = index;
		state->chunkIndexSeen = 1;
		return 0;
	}
	case effProcessEvents:
		recordEvents(state, (Events *)ptr);
		return 0;
	case effCanBeAutomated:
		return index == 1 ? 0 : 1;
	case effGetProgramNameIndexed:
		if (index < 0 || index >= plugin->numPrograms) {
			return 0;
		}
		copyAscii((char *)ptr, state->programNames[index], 24);
		return 1;
	case effGetInputProperties:
		state->inputPropsCalls++;
		if (ptr != NULL) {
			copyAscii((char *)ptr, "Input 1", 64);
		}
		return 1;
	case effGetOutputProperties:
		state->outputPropsCalls++;
		if (ptr != NULL) {
			copyAscii((char *)ptr, "Output 1", 64);
		}
		return 1;
	case effGetPlugCategory:
		return 1;
	case effSetSpeakerArrangement: {
		int32_t *in = (int32_t *)(intptr_t)value;
		int32_t *out = (int32_t *)ptr;
		state->speakerInType = in != NULL ? in[0] : -1;
		state->speakerInChannels = in != NULL ? in[1] : -1;
		state->speakerOutType = out != NULL ? out[0] : -1;
		state->speakerOutChannels = out != NULL ? out[1] : -1;
		return 1;
	}
	case effSetBypass:
		state->bypass = (int32_t)value;
		return 0;
	case effGetEffectName:
		copyAscii((char *)ptr, "Shim Test", 32);
		return 1;
	case effGetVendorString:
		copyAscii((char *)ptr, "plugwith", 64);
		return 1;
	case effGetProductString:
		copyAscii((char *)ptr, "lib/vst2 fixture", 64);
		return 1;
	case effGetVendorVersion:
		return 1234;
	case effCanDo:
		if (ptr == NULL) {
			return 0;
		}
		if (strcmp((const char *)ptr, "supportsDouble") == 0) {
			return 1;
		}
		if (strcmp((const char *)ptr, "bypass") == 0) {
			return -1;
		}
		if (strcmp((const char *)ptr, "sendVstMidiEvent") == 0) {
			return 1;
		}
		return 0;
	case effGetTailSize: {
		/* The default is a finite tail; tests override it with
		 * PW_TEST_TAIL_SIZE to exercise 0, 1 (unknown) and negative
		 * answers without duplicating the fixture. */
		const char *tail = testOverride("PW_TEST_TAIL_SIZE");
		if (tail != NULL) {
			return (int64_t)atoi(tail);
		}
		return 321;
	}
	case effGetParameterProperties:
		if (index == 0 && ptr != NULL) {
			ParameterProperties *props = (ParameterProperties *)ptr;
			memset(props, 0, sizeof(*props));
			props->flags = 2 | 4; /* integer range and float steps */
			props->minInteger = 0;
			props->maxInteger = 100;
			props->stepFloat = 0.01f;
			props->largeStepFloat = 0.1f;
			return 1;
		}
		if (index == 1 && ptr != NULL) {
			ParameterProperties *props = (ParameterProperties *)ptr;
			memset(props, 0, sizeof(*props));
			props->flags = 1; /* switch */
			copyAscii((char *)props->shortLabel, "Mode", 8);
			return 1;
		}
		return 0;
	case effGetVstVersion:
		return 2400;
	case effGetNumMidiInputChannels:
		return 1;
	case effGetNumMidiOutputChannels:
		return 2;
	case pwOpOpenCalls:
		return state->openCalls;
	case pwOpCloseCalls:
		return state->closeCalls;
	case pwOpMainCalls:
		return state->mainCalls;
	case pwOpMainHostVersion:
		return state->mainHostVersion;
	case pwOpMainHostSampleRate:
		return state->mainHostSampleRate;
	case pwOpHostVersion:
		return state->hostVersion;
	case pwOpHostSampleRate:
		return state->hostSampleRate;
	case pwOpHostBufferSize:
		return state->hostBufferSize;
	case pwOpHostProcessLevel:
		return state->hostProcessLevel;
	case pwOpEventCount:
		return state->eventCount;
	case pwOpEventType:
		return (index >= 0 && index < state->eventCount) ? state->events[index].type : 0;
	case pwOpEventDelta:
		return (index >= 0 && index < state->eventCount) ? state->events[index].deltaFrames : 0;
	case pwOpEventFlags:
		return (index >= 0 && index < state->eventCount) ? state->events[index].flags : 0;
	case pwOpEventData:
		if (index >= 0 && index < state->eventCount) {
			return ((int64_t)state->events[index].data[0]) |
			       ((int64_t)state->events[index].data[1] << 8) |
			       ((int64_t)state->events[index].data[2] << 16);
		}
		return 0;
	case pwOpEventSysexLength:
		return (index >= 0 && index < state->eventCount) ? state->events[index].sysexLength : 0;
	case pwOpEventSysexByte:
		if (index >= 0 && index < state->eventCount && value >= 0 && value < 16) {
			return state->events[index].sysex[value];
		}
		return 0;
	case pwOpChunkLength:
		return state->chunkLength;
	case pwOpChunkIndex:
		return state->chunkIndex;
	case pwOpChunkByte:
		if (value >= 0 && value < state->chunkLength) {
			return state->chunk[value];
		}
		return 0;
	case pwOpSampleRate:
		return state->sampleRate;
	case pwOpBufferSize:
		return state->bufferSize;
	case pwOpActive:
		return state->active;
	case pwOpCurrentProgram:
		return state->currentProgram;
	case pwOpEditorOpenCalls:
		return state->editorOpenCalls;
	case pwOpBypass:
		return state->bypass;
	case pwOpInputPropsCalls:
		return state->inputPropsCalls;
	case pwOpOutputPropsCalls:
		return state->outputPropsCalls;
	case pwOpSpeakerInType:
		return state->speakerInType;
	case pwOpSpeakerOutType:
		return state->speakerOutType;
	case pwOpSpeakerInChannels:
		return state->speakerInChannels;
	case pwOpSpeakerOutChannels:
		return state->speakerOutChannels;
	}
	return 0;
}

#if PW_VST2_FIXTURE_MIDI_ECHO
static void echoRecordedEvents(CPlugin *plugin, TestState *state) {
	TestMidiEvent midiEvents[PW_VST2_FIXTURE_MAX_EVENTS];
	TestSysExEvent sysexEvents[PW_VST2_FIXTURE_MAX_EVENTS];
	TestEventsContainer container;
	int32_t i;
	if (state == NULL || !state->echoPending) {
		return;
	}
	state->echoPending = 0;
	if (state->eventCount <= 0) {
		return;
	}
	memset(&container, 0, sizeof(container));
	for (i = 0; i < state->eventCount && i < PW_VST2_FIXTURE_MAX_EVENTS; i++) {
		TestEventRecord *record = &state->events[i];
		if (record->type == 1) {
			TestMidiEvent *event = &midiEvents[i];
			memset(event, 0, sizeof(*event));
			event->type = 1;
			event->byteSize = (int32_t)sizeof(*event);
			event->deltaFrames = record->deltaFrames;
			event->flags = record->flags;
			event->data[0] = record->data[0];
			event->data[1] = record->data[1];
			event->data[2] = record->data[2];
			container.events[container.numEvents++] = event;
		} else if (record->type == 6) {
			TestSysExEvent *event = &sysexEvents[i];
			int32_t n = record->sysexLength;
			if (n <= 0) {
				continue;
			}
			if (n > PW_VST2_FIXTURE_MAX_SYSEX) {
				n = PW_VST2_FIXTURE_MAX_SYSEX;
			}
			memset(event, 0, sizeof(*event));
			event->type = 6;
			event->byteSize = (int32_t)sizeof(*event);
			event->deltaFrames = record->deltaFrames;
			event->flags = record->flags;
			event->sysex.length = n;
			event->sysex.data = (char *)record->sysex;
			container.events[container.numEvents++] = event;
		}
	}
	if (container.numEvents > 0) {
		callHost(plugin, state, audioMasterProcessEvents, 0, 0, &container, 0);
	}
}
#endif

#if PW_VST2_FIXTURE_PARAM_STEP
static void stepParameter(CPlugin *plugin, TestState *state) {
	if (state == NULL) {
		return;
	}
	/* Toggle Mode (index 1) between 0 and 1 and report it as an automation
	 * change without touching the audio gain. */
	state->params[1] = state->params[1] >= 0.5f ? 0.0f : 1.0f;
	callHost(plugin, state, audioMasterAutomate, 1, 0, NULL, state->params[1]);
}
#endif

static void processFloat(CPlugin *plugin, float **inputs, float **outputs,
                         int32_t sampleFrames) {
	TestState *state = (TestState *)plugin->object;
	int32_t channel;
	int32_t frame;
	float gain = state != NULL ? state->params[0] : 1.0f;
	for (channel = 0; channel < plugin->numOutputs; channel++) {
		if (outputs[channel] == NULL) {
			continue;
		}
		for (frame = 0; frame < sampleFrames; frame++) {
			float value = 0.0f;
			if (channel < plugin->numInputs && inputs != NULL &&
			    inputs[channel] != NULL) {
				value = inputs[channel][frame];
			} else if (PW_VST2_FIXTURE_INPUTS == 0) {
				/* No audio input: generate a deterministic constant scaled by Gain. */
				value = 0.25f;
			}
			outputs[channel][frame] = value * gain;
		}
	}
#if PW_VST2_FIXTURE_PARAM_STEP
	stepParameter(plugin, state);
#endif
#if PW_VST2_FIXTURE_MIDI_ECHO
	echoRecordedEvents(plugin, state);
#endif
}

static void processDouble(CPlugin *plugin, double **inputs, double **outputs,
                          int32_t sampleFrames) {
	TestState *state = (TestState *)plugin->object;
	int32_t channel;
	int32_t frame;
	double gain = state != NULL ? (double)state->params[0] : 1.0;
	for (channel = 0; channel < plugin->numOutputs; channel++) {
		if (outputs[channel] == NULL) {
			continue;
		}
		for (frame = 0; frame < sampleFrames; frame++) {
			double value = 0.0;
			if (channel < plugin->numInputs && inputs != NULL &&
			    inputs[channel] != NULL) {
				value = inputs[channel][frame];
			} else if (PW_VST2_FIXTURE_INPUTS == 0) {
				value = 0.25;
			}
			outputs[channel][frame] = value * gain;
		}
	}
#if PW_VST2_FIXTURE_PARAM_STEP
	stepParameter(plugin, state);
#endif
#if PW_VST2_FIXTURE_MIDI_ECHO
	echoRecordedEvents(plugin, state);
#endif
}

static void setParameter(CPlugin *plugin, int32_t index, float value) {
	TestState *state = (TestState *)plugin->object;
	if (state != NULL && index >= 0 && index < 2) {
		state->params[index] = value;
	}
}

static float getParameter(CPlugin *plugin, int32_t index) {
	TestState *state = (TestState *)plugin->object;
	if (state != NULL && index >= 0 && index < 2) {
		return state->params[index];
	}
	return 0;
}

CPlugin *VSTPluginMain(HostCallback host) {
	CPlugin *plugin = (CPlugin *)calloc(1, sizeof(*plugin));
	TestState *state = (TestState *)calloc(1, sizeof(*state));
	if (plugin == NULL || state == NULL) {
		free(plugin);
		free(state);
		return NULL;
	}
	state->host = host;
	state->params[0] = 0.5f;
	state->params[1] = 1.0f;
	copyAscii(state->programNames[0], "Init", 24);
	copyAscii(state->programNames[1], "Loud", 24);
	copyAscii((char *)state->chunk, "initial", 64);
	state->chunkLength = 7;

	plugin->magic = 0x56737450; /* VstP */
	plugin->dispatcher = dispatch;
	plugin->process = processFloat;
	plugin->setParameter = setParameter;
	plugin->getParameter = getParameter;
	plugin->numPrograms = 2;
	plugin->numParams = 2;
	/* PW_TEST_INITIAL_DELAY lets tests exercise invalid and zero
	 * AEffect.InitialDelay values with the same fixture. */
	const char *delay = testOverride("PW_TEST_INITIAL_DELAY");
	plugin->initialDelay = delay != NULL ? (int32_t)atoi(delay) : 42;
	const char *badMagic = testOverride("PW_TEST_BAD_MAGIC");
	if (badMagic != NULL && strcmp(badMagic, "1") == 0)
		plugin->magic = 0x12345678;
	plugin->numInputs = PW_VST2_FIXTURE_INPUTS;
	plugin->numOutputs = PW_VST2_FIXTURE_OUTPUTS;
	plugin->flags = (1 << 4) | (1 << 5) | (1 << 12); /* float, chunks, double */
	if (testOverride("PW_TEST_NO_CHUNKS") != NULL) {
		plugin->flags &= ~(1 << 5);
	}
	plugin->object = state;
	plugin->uniqueID = 0x74736574; /* test */
	plugin->version = 1000;
	plugin->processFloat = processFloat;
	plugin->processDouble = processDouble;

	state->mainCalls++;
	state->mainHostVersion = (int32_t)host(plugin, audioMasterVersion, 0, 0, NULL, 0);
	state->mainHostSampleRate = (int32_t)host(plugin, audioMasterGetSampleRate, 0, 0, NULL, 0);
	return plugin;
}
