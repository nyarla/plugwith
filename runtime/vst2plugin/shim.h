#ifndef PLUGWITH_RUNTIME_VST2PLUGIN_SHIM_H
#define PLUGWITH_RUNTIME_VST2PLUGIN_SHIM_H

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

/*
 * The leading part of the VST2 AEffect structure. The wrapper serves this
 * structure to the host that loads plugwith-vst2; the host uses the function
 * pointers to call back into Go.
 */
typedef struct AEffect AEffect;

typedef intptr_t (*AEffectDispatcherProc)(AEffect* effect, int32_t opcode, int32_t index,
                                          intptr_t value, void* ptr, float opt);
typedef void (*AEffectProcessProc)(AEffect* effect, float** inputs, float** outputs,
                                   int32_t sample_frames);
typedef void (*AEffectProcessDoubleProc)(AEffect* effect, double** inputs, double** outputs,
                                         int32_t sample_frames);
typedef void (*AEffectSetParameterProc)(AEffect* effect, int32_t index, float parameter);
typedef float (*AEffectGetParameterProc)(AEffect* effect, int32_t index);

struct AEffect {
	int32_t magic;
	AEffectDispatcherProc dispatcher;
	AEffectProcessProc process;
	AEffectSetParameterProc setParameter;
	AEffectGetParameterProc getParameter;
	int32_t numPrograms;
	int32_t numParams;
	int32_t numInputs;
	int32_t numOutputs;
	int32_t flags;
	intptr_t resvd1;
	intptr_t resvd2;
	int32_t initialDelay;
	int32_t realQualities;
	int32_t offQualities;
	float ioRatio;
	void* object;
	void* user;
	int32_t uniqueID;
	int32_t version;
	AEffectProcessProc processReplacing;
	AEffectProcessDoubleProc processDoubleReplacing;
	char future[56];
};

typedef struct ERect {
	int16_t top;
	int16_t left;
	int16_t bottom;
	int16_t right;
} ERect;

typedef struct VstParameterProperties {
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
} VstParameterProperties;

typedef struct VstPinProperties {
	char label[64];
	int32_t flags;
	int32_t arrangementType;
	char shortLabel[8];
	char future[48];
} VstPinProperties;

enum {
	kVstPinIsActive = 1 << 0,
	kVstPinIsStereo = 1 << 1,
	kVstPinUseSpeaker = 1 << 2
};

enum {
	kVstMidiType = 1,
	kVstSysExType = 6
};

typedef struct VstEvent {
	int32_t type;
	int32_t byteSize;
	int32_t deltaFrames;
	int32_t flags;
} VstEvent;

typedef struct VstMidiEvent {
	int32_t type;
	int32_t byteSize;
	int32_t deltaFrames;
	int32_t flags;
	int32_t noteLength;
	int32_t noteOffset;
	uint8_t midiData[4];
	int8_t detune;
	uint8_t noteOffVelocity;
	uint8_t reserved1;
	uint8_t reserved2;
} VstMidiEvent;

typedef struct VstEvents {
	int32_t numEvents;
	intptr_t reserved;
	VstEvent* events[2];
} VstEvents;

enum {
	VST2_MAGIC = 0x56737450 /* 'VstP' */
};

/* VST2 plugin flags used by the wrapper. */
enum {
	VST2_HAS_EDITOR = 1 << 0,
	VST2_CAN_REPLACING = 1 << 4,
	VST2_PROGRAM_CHUNKS = 1 << 5,
	VST2_IS_SYNTH = 1 << 8,
	VST2_CAN_DOUBLE_REPLACING = 1 << 12
};

/* General plugin categories reported by effGetPlugCategory. */
enum {
	VST2_CATEGORY_UNKNOWN = 0,
	VST2_CATEGORY_EFFECT = 1,
	VST2_CATEGORY_SYNTH = 2,
	VST2_CATEGORY_ANALYSIS = 3,
	VST2_CATEGORY_MASTERING = 4,
	VST2_CATEGORY_SPACIALIZER = 5,
	VST2_CATEGORY_ROOM_FX = 6,
	VST2_CATEGORY_SURROUND_FX = 7,
	VST2_CATEGORY_RESTORATION = 8,
	VST2_CATEGORY_OFFLINE_PROCESS = 9,
	VST2_CATEGORY_SHELL = 10,
	VST2_CATEGORY_GENERATOR = 11
};

AEffect* pw_vst2_alloc(void);
void pw_vst2_free(AEffect* effect);

/* pw_vst2_link is called from Go so the linker keeps this object file, which
 * also contains VSTPluginMain and the bridge callbacks. */
void pw_vst2_link(void);

/* Returns the path the shared library was loaded from. */
int pw_vst2_self_path(char* out, uint32_t size);

intptr_t pw_vst2_call_master(uintptr_t callback, AEffect* effect, int32_t opcode,
                             int32_t index, intptr_t value, void* ptr, float opt);

/* Converts an integer that carries a host pointer (X11 Window, VstTimeInfo*)
 * without doing the uintptr -> unsafe.Pointer conversion in Go. */
void* pw_vst2_uintptr_to_ptr(uintptr_t value);

/* VstEvents accessors. Only MIDI events are interpreted by the wrapper. */
uint32_t pw_vst2_event_count(const VstEvents* events);
const VstEvent* pw_vst2_event_at(const VstEvents* events, uint32_t index);
int32_t pw_vst2_event_type(const VstEvent* event);
int32_t pw_vst2_event_delta(const VstEvent* event);
const uint8_t* pw_vst2_event_midi_data(const VstEvent* event);

#ifdef __cplusplus
}
#endif

#endif
