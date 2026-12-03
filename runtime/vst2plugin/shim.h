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
 *
 * The remaining VST2 structures and event helpers live in Go and use the
 * exported types from pipelined.dev/audio/vst2 where possible.
 *
 * pipelined.dev/audio/vst2 also ships a plugin-side bridge, but its dispatcher
 * only implements a small subset of the opcodes this wrapper needs, and its
 * "plugin" build tag excludes the host-side API used to host a VST2 plugin
 * inside the wrapper. Keep this AEffect bridge until upstream provides a
 * generic dispatcher and can be built together with its host side.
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

#ifdef __cplusplus
}
#endif

#endif
