#ifndef PLUGWITH_FORMAT_VST3_SHIM_H
#define PLUGWITH_FORMAT_VST3_SHIM_H

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

enum
{
	PW_VST3_EVENT_DATA_SIZE = 1024
};

/* pw_vst3_midi_event carries one raw MIDI message to the audio processing
 * shim. The message is copied into the fixed-size data array by the caller. */
typedef struct pw_vst3_midi_event
{
	uint32_t frame;
	uint32_t size;
	uint8_t data[PW_VST3_EVENT_DATA_SIZE];
} pw_vst3_midi_event;

/*
 * pw_vst3_probe loads the VST3 module at path, enumerates its audio module
 * classes and returns the information the host can collect without opening an
 * editor. On success it stores a malloc'd JSON array in out_json and returns
 * 1. On failure it stores a malloc'd error message in out_error and returns 0.
 * Both outputs must be freed with free().
 */
int pw_vst3_probe(const char* path, int debug, int keep_loaded, int keep_alive,
                  char** out_json, char** out_error);

/*
 * pw_vst3_instance is an audio-processing instance of one audio module class.
 * It is created and destroyed on the plugin's main thread. All process
 * functions must be serialized by the caller.
 */
typedef struct pw_vst3_instance pw_vst3_instance;

/* Open the audio module class selected by class_id (32 hex digits), or the
 * first audio module class when class_id is NULL or empty. */
pw_vst3_instance* pw_vst3_instance_open(const char* module_path, const char* class_id,
                                        int debug, int keep_loaded, char** out_error);

void pw_vst3_instance_close(pw_vst3_instance* instance);

int pw_vst3_instance_supports_float(pw_vst3_instance* instance);
int pw_vst3_instance_supports_double(pw_vst3_instance* instance);
int pw_vst3_instance_has_midi_input(pw_vst3_instance* instance);
int pw_vst3_instance_has_midi_output(pw_vst3_instance* instance);
int32_t pw_vst3_instance_audio_inputs(pw_vst3_instance* instance);
int32_t pw_vst3_instance_audio_outputs(pw_vst3_instance* instance);

/* symbolic_sample_size is 0 for float32 and 1 for float64. */
int pw_vst3_instance_info(pw_vst3_instance* instance, char** out_json, char** out_error);

int pw_vst3_instance_activate(pw_vst3_instance* instance, double sample_rate,
                              int32_t max_frames, int32_t symbolic_sample_size,
                              char** out_error);
void pw_vst3_instance_deactivate(pw_vst3_instance* instance);

/* Process one block no larger than the max_frames passed to activate. The
 * inputs/outputs arrays contain flat channel buffers in plugin bus order. */
int pw_vst3_instance_process_f32(pw_vst3_instance* instance, int32_t frames,
                                 const float** inputs, int32_t input_channels,
                                 float** outputs, int32_t output_channels,
                                 const pw_vst3_midi_event* events, int32_t event_count,
                                 char** out_error);
int pw_vst3_instance_process_f64(pw_vst3_instance* instance, int32_t frames,
                                 const double** inputs, int32_t input_channels,
                                 double** outputs, int32_t output_channels,
                                 const pw_vst3_midi_event* events, int32_t event_count,
                                 char** out_error);

/* Output events are valid until the next process call. */
int32_t pw_vst3_instance_output_event_count(pw_vst3_instance* instance);
int pw_vst3_instance_output_event(pw_vst3_instance* instance, int32_t index,
                                  uint32_t* frame, const uint8_t** data, uint32_t* size);

/* Returns and clears the flags passed to IComponentHandler::restartComponent. */
int32_t pw_vst3_instance_take_restart_flags(pw_vst3_instance* instance);

#ifdef __cplusplus
}
#endif

#endif
