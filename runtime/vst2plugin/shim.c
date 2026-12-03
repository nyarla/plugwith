#define _GNU_SOURCE

#include <dlfcn.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "shim.h"

_Static_assert(sizeof(VstParameterProperties) == 152, "VstParameterProperties layout changed");

typedef intptr_t (*audioMasterCallback)(AEffect* effect, int32_t opcode, int32_t index,
                                        intptr_t value, void* ptr, float opt);

extern int64_t goVST2Dispatch(AEffect* effect, int32_t opcode, int32_t index,
                              intptr_t value, void* ptr, float opt);
extern void goVST2ProcessFloat(AEffect* effect, float** inputs, float** outputs,
                               int32_t sample_frames);
extern void goVST2ProcessDouble(AEffect* effect, double** inputs, double** outputs,
                                int32_t sample_frames);
extern void goVST2SetParameter(AEffect* effect, int32_t index, float parameter);
extern float goVST2GetParameter(AEffect* effect, int32_t index);
extern void* plugwithVST2Main(void* audio_master);

static intptr_t bridge_dispatch(AEffect* effect, int32_t opcode, int32_t index,
                                intptr_t value, void* ptr, float opt) {
	return (intptr_t)goVST2Dispatch(effect, opcode, index, value, ptr, opt);
}

static void bridge_process_float(AEffect* effect, float** inputs, float** outputs,
                                 int32_t sample_frames) {
	goVST2ProcessFloat(effect, inputs, outputs, sample_frames);
}

static void bridge_process_double(AEffect* effect, double** inputs, double** outputs,
                                  int32_t sample_frames) {
	goVST2ProcessDouble(effect, inputs, outputs, sample_frames);
}

static void bridge_set_parameter(AEffect* effect, int32_t index, float parameter) {
	goVST2SetParameter(effect, index, parameter);
}

static float bridge_get_parameter(AEffect* effect, int32_t index) {
	return goVST2GetParameter(effect, index);
}

AEffect* pw_vst2_alloc(void) {
	AEffect* effect = calloc(1, sizeof(*effect));
	if (effect == NULL) {
		return NULL;
	}
	effect->magic = VST2_MAGIC;
	effect->dispatcher = bridge_dispatch;
	effect->process = bridge_process_float;
	effect->processReplacing = bridge_process_float;
	effect->processDoubleReplacing = bridge_process_double;
	effect->setParameter = bridge_set_parameter;
	effect->getParameter = bridge_get_parameter;
	return effect;
}

void pw_vst2_free(AEffect* effect) {
	free(effect);
}

void pw_vst2_link(void) {
	/* Keep the object file containing VSTPluginMain and the callbacks. */
	(void)bridge_dispatch;
}

int pw_vst2_self_path(char* out, uint32_t size) {
	if (out == NULL || size == 0) {
		return 0;
	}
	Dl_info info;
	memset(&info, 0, sizeof(info));
	if (dladdr((void*)&pw_vst2_self_path, &info) == 0 || info.dli_fname == NULL) {
		out[0] = '\0';
		return 0;
	}
	snprintf(out, size, "%s", info.dli_fname);
	return 1;
}

intptr_t pw_vst2_call_master(uintptr_t callback, AEffect* effect, int32_t opcode,
                             int32_t index, intptr_t value, void* ptr, float opt) {
	if (callback == 0) {
		return 0;
	}
	return ((audioMasterCallback)callback)(effect, opcode, index, value, ptr, opt);
}

void* pw_vst2_uintptr_to_ptr(uintptr_t value) {
	return (void*)value;
}

uint32_t pw_vst2_event_count(const VstEvents* events) {
	if (events == NULL || events->numEvents <= 0) {
		return 0;
	}
	return (uint32_t)events->numEvents;
}

const VstEvent* pw_vst2_event_at(const VstEvents* events, uint32_t index) {
	if (events == NULL || index >= pw_vst2_event_count(events)) {
		return NULL;
	}
	VstEvent** items = (VstEvent**)((const char*)events + offsetof(VstEvents, events));
	return items[index];
}

int32_t pw_vst2_event_type(const VstEvent* event) {
	return event == NULL ? 0 : event->type;
}

int32_t pw_vst2_event_delta(const VstEvent* event) {
	return event == NULL ? 0 : event->deltaFrames;
}

const uint8_t* pw_vst2_event_midi_data(const VstEvent* event) {
	if (event == NULL || event->type != kVstMidiType || event->byteSize < (int32_t)sizeof(VstMidiEvent)) {
		return NULL;
	}
	return ((const VstMidiEvent*)event)->midiData;
}

AEffect* VSTPluginMain(audioMasterCallback audioMaster) {
	return (AEffect*)plugwithVST2Main((void*)audioMaster);
}
