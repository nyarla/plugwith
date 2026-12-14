#ifndef PLUGWITH_RUNTIME_VST3PLUGIN_SHIM_H
#define PLUGWITH_RUNTIME_VST3PLUGIN_SHIM_H

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

enum
{
	PW_VST3_EVENT_DATA_SIZE = 1024
};

/* pw_vst3_midi_event carries one raw MIDI message from the VST3 host to the
 * inner plugin. The message is copied into the fixed-size data array by the
 * C++ shim. */
typedef struct pw_vst3_midi_event
{
	uint32_t frame;
	uint32_t size;
	uint8_t data[PW_VST3_EVENT_DATA_SIZE];
} pw_vst3_midi_event;

/* pw_vst3_param_info is the parameter description exposed to the VST3 host.
 * The Go side copies strings into the fixed-size arrays. */
typedef struct pw_vst3_param_info
{
	uint32_t id;
	int32_t flags;
	int32_t step_count;
	double default_normalized;
	int32_t automatable;
	int32_t read_only;
	int32_t switch_param;
	char name[128];
	char short_name[64];
	char unit[64];
} pw_vst3_param_info;

/* pw_vst3_transport carries the VST3 host's process context to Go. It is
 * used to supply the inner plugin's transport through Hosted.SetTimeInfo. */
typedef struct pw_vst3_transport
{
	double sample_rate;
	int64_t project_time_samples;
	int64_t system_time;
	double project_time_music;
	double bar_position_music;
	double cycle_start_music;
	double cycle_end_music;
	double tempo;
	int32_t time_sig_numerator;
	int32_t time_sig_denominator;
	int32_t smpte_offset_subframes;
	int32_t frame_rate_fps;
	int32_t samples_to_next_clock;
	uint32_t state;
} pw_vst3_transport;

/* pw_vst3_description is the identity of the wrapped plugin. It is used by
 * the factory before a component instance exists. */
typedef struct pw_vst3_description
{
	char name[128];
	char vendor[64];
	char product[128];
	char version[64];
	int32_t is_instrument;
	int32_t inputs;
	int32_t outputs;
	int32_t midi_input;
	int32_t midi_output;
	int32_t has_editor;
	uint8_t processor_id[16];
	uint8_t controller_id[16];
} pw_vst3_description;

/* pw_vst3_link is called from Go so the linker keeps this object file, which
 * also contains GetPluginFactory, ModuleEntry and ModuleExit. */
void pw_vst3_link(void);

/* Returns the path the shared library was loaded from. */
int pw_vst3_self_path(char* out, uint32_t size);

/* pw_vst3_flush_control_edits delivers the controller's queued beginEdit /
 * endEdit / restartComponent events to the outer host even when no editor
 * view exists to provide a timer. It must be called from a thread that may
 * call IComponentHandler. */
void pw_vst3_flush_control_edits(uint64_t id);

#ifdef __cplusplus
}
#endif

#endif
