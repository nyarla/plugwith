#ifndef PLUGWITH_FORMAT_VST3_SHIM_H
#define PLUGWITH_FORMAT_VST3_SHIM_H

#ifdef __cplusplus
extern "C" {
#endif

/*
 * pw_vst3_probe loads the VST3 module at path, enumerates its audio module
 * classes and returns the information the host can collect without opening an
 * editor. On success it stores a malloc'd JSON array in out_json and returns
 * 1. On failure it stores a malloc'd error message in out_error and returns 0.
 * Both outputs must be freed with free().
 */
int pw_vst3_probe(const char* path, int debug, char** out_json, char** out_error);

#ifdef __cplusplus
}
#endif

#endif
