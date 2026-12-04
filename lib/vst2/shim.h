#ifndef PLUGWITH_LIB_VST2_SHIM_H
#define PLUGWITH_LIB_VST2_SHIM_H

#include <stdint.h>

#include "include/vst.h"

/*
 * The C bridge follows the naming style of pipelined.dev/audio/vst2
 * (loadPluginHostBridge, dispatchHostBridge, ...). The plugwith prefix is
 * required because the Go package imports the upstream package, and both
 * object files are linked into the same process. Every call checks for a NULL
 * plugin or function pointer before calling it. The loader is implemented in
 * Go with a dlerror implementation that never frees the pointer returned by
 * dlerror(3).
 */

#ifdef __cplusplus
extern "C" {
#endif

CPlugin *plugwithLoadPluginHostBridge(EntryPoint load);
int64_t plugwithDispatchHostBridge(CPlugin *plugin, int32_t opcode, int32_t index,
                           int64_t value, void *ptr, float opt);
void plugwithProcessDoubleHostBridge(CPlugin *plugin, double **inputs, double **outputs,
                             int32_t sampleFrames);
void plugwithProcessFloatHostBridge(CPlugin *plugin, float **inputs, float **outputs,
                            int32_t sampleFrames);
float plugwithGetParameterHostBridge(CPlugin *plugin, int32_t paramIndex);
void plugwithSetParameterHostBridge(CPlugin *plugin, int32_t paramIndex, float value);

/* Layout introspection used to validate the Go AEffect mirror. */
int32_t plugwithEffectSizeHostBridge(void);
void plugwithEffectOffsetsHostBridge(int32_t *offsets);

#ifdef __cplusplus
}
#endif

#endif
