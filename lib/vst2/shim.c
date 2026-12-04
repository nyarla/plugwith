#include <stddef.h>
#include <stdint.h>

#include "shim.h"

/* Defined by cgo in host_export.go. The return type must match Go's int64
 * ABI (long long), which differs from glibc's int64_t typedef (long). */
extern long long plugwithHostCallbackBridge(CPlugin *plugin, int32_t opcode,
                                   int32_t index, int64_t value, void *ptr,
                                   float opt);

CPlugin *plugwithLoadPluginHostBridge(EntryPoint load) {
	if (load == NULL) {
		return NULL;
	}
	return load((HostCallback)plugwithHostCallbackBridge);
}

int64_t plugwithDispatchHostBridge(CPlugin *plugin, int32_t opcode, int32_t index,
                           int64_t value, void *ptr, float opt) {
	if (plugin == NULL || plugin->dispatcher == NULL) {
		return 0;
	}
	return plugin->dispatcher(plugin, opcode, index, value, ptr, opt);
}

void plugwithProcessDoubleHostBridge(CPlugin *plugin, double **inputs, double **outputs,
                             int32_t sampleFrames) {
	if (plugin == NULL || plugin->processDouble == NULL) {
		return;
	}
	plugin->processDouble(plugin, inputs, outputs, sampleFrames);
}

void plugwithProcessFloatHostBridge(CPlugin *plugin, float **inputs, float **outputs,
                            int32_t sampleFrames) {
	if (plugin == NULL || plugin->processFloat == NULL) {
		return;
	}
	plugin->processFloat(plugin, inputs, outputs, sampleFrames);
}

float plugwithGetParameterHostBridge(CPlugin *plugin, int32_t paramIndex) {
	if (plugin == NULL || plugin->getParameter == NULL) {
		return 0;
	}
	return plugin->getParameter(plugin, paramIndex);
}

void plugwithSetParameterHostBridge(CPlugin *plugin, int32_t paramIndex, float value) {
	if (plugin == NULL || plugin->setParameter == NULL) {
		return;
	}
	plugin->setParameter(plugin, paramIndex, value);
}

int32_t plugwithEffectSizeHostBridge(void) {
	return (int32_t)sizeof(CPlugin);
}

void plugwithEffectOffsetsHostBridge(int32_t *offsets) {
	if (offsets == NULL) {
		return;
	}
	offsets[0] = (int32_t)offsetof(CPlugin, magic);
	offsets[1] = (int32_t)offsetof(CPlugin, dispatcher);
	offsets[2] = (int32_t)offsetof(CPlugin, process);
	offsets[3] = (int32_t)offsetof(CPlugin, setParameter);
	offsets[4] = (int32_t)offsetof(CPlugin, getParameter);
	offsets[5] = (int32_t)offsetof(CPlugin, numPrograms);
	offsets[6] = (int32_t)offsetof(CPlugin, numParams);
	offsets[7] = (int32_t)offsetof(CPlugin, numInputs);
	offsets[8] = (int32_t)offsetof(CPlugin, numOutputs);
	offsets[9] = (int32_t)offsetof(CPlugin, flags);
	offsets[10] = (int32_t)offsetof(CPlugin, resvd1);
	offsets[11] = (int32_t)offsetof(CPlugin, resvd2);
	offsets[12] = (int32_t)offsetof(CPlugin, initialDelay);
	offsets[13] = (int32_t)offsetof(CPlugin, realQualities);
	offsets[14] = (int32_t)offsetof(CPlugin, offQualities);
	offsets[15] = (int32_t)offsetof(CPlugin, ioRatio);
	offsets[16] = (int32_t)offsetof(CPlugin, object);
	offsets[17] = (int32_t)offsetof(CPlugin, user);
	offsets[18] = (int32_t)offsetof(CPlugin, uniqueID);
	offsets[19] = (int32_t)offsetof(CPlugin, version);
	offsets[20] = (int32_t)offsetof(CPlugin, processFloat);
	offsets[21] = (int32_t)offsetof(CPlugin, processDouble);
	offsets[22] = (int32_t)offsetof(CPlugin, future);
}
