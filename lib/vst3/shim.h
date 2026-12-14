#ifndef PLUGWITH_LIB_VST3_SHIM_H
#define PLUGWITH_LIB_VST3_SHIM_H

/*
 * C bridge for the lib/vst3 host library.
 *
 * The VST3 API is a set of C++ COM interfaces, so it can not be used from
 * cgo directly. This header is the only C surface of the package. Every
 * function is implemented by shim.cpp, which owns the SDK objects and copies
 * all strings and buffers into caller-owned memory.
 *
 * All functions accept a NULL instance where a pointer is expected and then
 * return a zero/false result. Functions that can fail in a way worth
 * reporting take a char** out_error. A non-NULL error string is allocated
 * with malloc() and must be freed with free().
 */

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

enum
{
	/* Maximum size of one MIDI message copied through the bridge. */
	PWVST3_EVENT_DATA_SIZE = 1024,
	PWVST3_NAME_SIZE = 256,
	PWVST3_SHORT_NAME_SIZE = 128,
	PWVST3_UNIT_SIZE = 128,
	PWVST3_VERSION_SIZE = 128,
	PWVST3_CATEGORY_SIZE = 128,
	PWVST3_SUBCATEGORY_SIZE = 512,
	PWVST3_CLASS_ID_SIZE = 33,
	PWVST3_BUS_NAME_SIZE = 128,
	PWVST3_DISPLAY_SIZE = 512,
	/* Upper bounds applied by the shim. Extra output events and editor
	 * parameter edits are discarded; longer MIDI messages are truncated. */
	PWVST3_MAX_OUTPUT_EVENTS = 256,
	PWVST3_MAX_PARAMETER_CHANGES = 4096,
	PWVST3_MAX_PARAMETERS = 4096,
	PWVST3_MAX_PROGRAM_LISTS = 4096,
	/* Unit enumeration is only used to map a program list to its unit. */
	PWVST3_MAX_UNITS = 4096
};

/* pwvst3_midi_event is one raw MIDI 1.0 message at a sample offset. */
typedef struct pwvst3_midi_event
{
	uint32_t frame;
	uint32_t size;
	uint8_t data[PWVST3_EVENT_DATA_SIZE];
} pwvst3_midi_event;

/* pwvst3_parameter_change is one parameter value emitted by a plugin. */
typedef struct pwvst3_parameter_change
{
	uint32_t id;
	int32_t sample_offset;
	double value;
} pwvst3_parameter_change;

typedef struct pwvst3_factory_info
{
	char vendor[PWVST3_NAME_SIZE];
	char url[PWVST3_NAME_SIZE];
	char email[PWVST3_NAME_SIZE];
	int32_t flags;
} pwvst3_factory_info;

/* pwvst3_class_info is the static information from IPluginFactory. It does
 * not require creating a component instance. */
typedef struct pwvst3_class_info
{
	char unique_id[PWVST3_CLASS_ID_SIZE];
	char name[PWVST3_NAME_SIZE];
	char vendor[PWVST3_NAME_SIZE];
	char version[PWVST3_VERSION_SIZE];
	char sdk_version[PWVST3_VERSION_SIZE];
	char category[PWVST3_CATEGORY_SIZE];
	char sub_categories[PWVST3_SUBCATEGORY_SIZE];
	uint32_t class_flags;
	int32_t cardinality;
} pwvst3_class_info;

typedef struct pwvst3_bus_info
{
	int32_t media_type; /* 0 = audio, 1 = event */
	int32_t direction;  /* 0 = input, 1 = output */
	int32_t bus_type;   /* 0 = main, 1 = aux */
	int32_t index;      /* index within media_type/direction */
	int32_t channels;
	char name[PWVST3_BUS_NAME_SIZE];
} pwvst3_bus_info;

typedef struct pwvst3_parameter_info
{
	uint32_t id;
	int32_t index;
	int32_t flags;
	int32_t step_count;
	int32_t unit_id;
	double default_normalized;
	char name[PWVST3_NAME_SIZE];
	char short_name[PWVST3_SHORT_NAME_SIZE];
	char unit[PWVST3_UNIT_SIZE];
} pwvst3_parameter_info;

typedef struct pwvst3_program_list_info
{
	int32_t id;
	/* unit_id is the IUnitInfo unit that references this program list, or
	 * -1 when the controller does not associate the list with a unit. */
	int32_t unit_id;
	int32_t program_count;
	char name[PWVST3_NAME_SIZE];
} pwvst3_program_list_info;

/* pwvst3_process_context mirrors the Vst::ProcessContext fields exposed by
 * this package. The VST3 Chord field is intentionally omitted; it is not
 * used by the host and keeping it out of the ABI makes the C bridge smaller.
 * frame_rate uses Vst::FrameRate values. */
typedef struct pwvst3_process_context
{
	uint32_t state;
	double sample_rate;
	int64_t project_time_samples;
	int64_t system_time;
	int64_t continuous_time_samples;
	double project_time_music;
	double bar_position_music;
	double cycle_start_music;
	double cycle_end_music;
	double tempo;
	int32_t time_sig_numerator;
	int32_t time_sig_denominator;
	int32_t smpte_offset_subframes;
	int32_t frame_rate_fps;
	int32_t frame_rate_flags;
	int32_t samples_to_next_clock;
} pwvst3_process_context;

/* ------------------------------------------------------------------------- */
/* Module */

typedef struct pwvst3_module pwvst3_module;

/* pwvst3_module_open loads module_path and returns an object that owns one
 * reference to the module. keep_loaded keeps the shared library mapped after
 * close; this is useful for plugins that crash in ModuleExit or dlclose. */
pwvst3_module* pwvst3_module_open(const char* module_path, int debug, int keep_loaded,
                                  char** out_error);
void pwvst3_module_close(pwvst3_module* module);

int pwvst3_module_factory_info(pwvst3_module* module, pwvst3_factory_info* out);

int32_t pwvst3_module_class_count(pwvst3_module* module);
int pwvst3_module_class_info(pwvst3_module* module, int32_t index, pwvst3_class_info* out);

/* ------------------------------------------------------------------------- */
/* Instance */

typedef struct pwvst3_instance pwvst3_instance;

/* pwvst3_instance_open creates and initializes one audio module class. The
 * class is selected by class_id (32 hexadecimal digits) or, when class_id is
 * NULL or empty, by the only audio module class of the module. */
pwvst3_instance* pwvst3_instance_open(const char* module_path, const char* class_id, int debug,
                                      int keep_loaded, char** out_error);
void pwvst3_instance_close(pwvst3_instance* instance);

int pwvst3_instance_supports_float(pwvst3_instance* instance);
int pwvst3_instance_supports_double(pwvst3_instance* instance);
int32_t pwvst3_instance_audio_inputs(pwvst3_instance* instance);
int32_t pwvst3_instance_audio_outputs(pwvst3_instance* instance);
int32_t pwvst3_instance_midi_input_channels(pwvst3_instance* instance);
int32_t pwvst3_instance_midi_output_channels(pwvst3_instance* instance);
uint32_t pwvst3_instance_latency_samples(pwvst3_instance* instance);
uint32_t pwvst3_instance_tail_samples(pwvst3_instance* instance);
int pwvst3_instance_has_editor(pwvst3_instance* instance);
/* Probes createView("editor") + X11 embedding support once and caches it.
 * has_editor reports the edit controller presence, which is separate. */
int pwvst3_instance_has_editor_view(pwvst3_instance* instance);

int32_t pwvst3_instance_bus_count(pwvst3_instance* instance);
int pwvst3_instance_bus_info(pwvst3_instance* instance, int32_t index, pwvst3_bus_info* out);
/* Re-reads bus layout, latency and tail after kIoChanged / kLatencyChanged.
 * The caller must not be processing while this runs. */
void pwvst3_instance_refresh_info(pwvst3_instance* instance);

/* Re-reads latency and tail without changing the bus layout or activation
 * state. Valid while the component is active (kLatencyChanged). */
void pwvst3_instance_refresh_latency_tail(pwvst3_instance* instance);

/* Re-queries IMidiMapping after kMidiCCAssignmentChanged. */
void pwvst3_instance_refresh_midi_mapping(pwvst3_instance* instance);

/* symbolic_sample_size is 0 for float32 and 1 for float64. */
int pwvst3_instance_activate(pwvst3_instance* instance, double sample_rate, int32_t max_frames,
                             int32_t symbolic_sample_size, char** out_error);
void pwvst3_instance_deactivate(pwvst3_instance* instance);

/* Process one block no larger than the max_frames passed to activate. The
 * inputs/outputs arrays contain flat channel buffers in plugin bus order. */
int pwvst3_instance_process_f32(pwvst3_instance* instance, int32_t frames,
                                const float** inputs, int32_t input_channels, float** outputs,
                                int32_t output_channels, const pwvst3_midi_event* events,
                                int32_t event_count, char** out_error);
int pwvst3_instance_process_f64(pwvst3_instance* instance, int32_t frames,
                                const double** inputs, int32_t input_channels, double** outputs,
                                int32_t output_channels, const pwvst3_midi_event* events,
                                int32_t event_count, char** out_error);

void pwvst3_instance_set_process_context(pwvst3_instance* instance,
                                         const pwvst3_process_context* context);
void pwvst3_instance_get_process_context(pwvst3_instance* instance,
                                         pwvst3_process_context* context);
void pwvst3_instance_clear_process_context(pwvst3_instance* instance);
void pwvst3_instance_clear_pending_parameters(pwvst3_instance* instance);

/* Output events are valid until the next process call. */
int32_t pwvst3_instance_output_event_count(pwvst3_instance* instance);
int pwvst3_instance_output_event(pwvst3_instance* instance, int32_t index, uint32_t* frame,
                                 const uint8_t** data, uint32_t* size);

/* Output parameter changes are accumulated by the previous process call and
 * remain valid until the next process call. */
int32_t pwvst3_instance_output_parameter_change_count(pwvst3_instance* instance);
int pwvst3_instance_output_parameter_change(pwvst3_instance* instance, int32_t index,
                                            uint32_t* id, int32_t* sample_offset, double* value);

/* Parameter changes requested by the editor through IComponentHandler. They
 * stay queued until the caller clears them. */
int32_t pwvst3_instance_parameter_change_count(pwvst3_instance* instance);
int pwvst3_instance_parameter_change(pwvst3_instance* instance, int32_t index, uint32_t* id,
                                     double* value);
void pwvst3_instance_clear_parameter_changes(pwvst3_instance* instance);

/* Returns and clears the flags passed to IComponentHandler::restartComponent. */
int32_t pwvst3_instance_take_restart_flags(pwvst3_instance* instance);

/* Counts IComponentHandler::beginEdit / endEdit calls. The wrapper's
 * main-thread service delivers gestures without an editor, so a host can
 * verify the delivery with these counters (X-20). */
int32_t pwvst3_instance_begin_edit_count(pwvst3_instance* instance);
int32_t pwvst3_instance_end_edit_count(pwvst3_instance* instance);

/* ------------------------------------------------------------------------- */
/* Parameters */

int32_t pwvst3_instance_parameter_count(pwvst3_instance* instance);
int pwvst3_instance_parameter_info(pwvst3_instance* instance, int32_t index,
                                   pwvst3_parameter_info* out);
int pwvst3_instance_parameter_value(pwvst3_instance* instance, uint32_t id, double* value);
int pwvst3_instance_parameter_set(pwvst3_instance* instance, uint32_t id, double value);
int pwvst3_instance_parameter_string(pwvst3_instance* instance, uint32_t id, double value,
                                     char* out, uint32_t capacity);
int pwvst3_instance_parameter_to_plain(pwvst3_instance* instance, uint32_t id, double normalized,
                                       double* plain);
int pwvst3_instance_parameter_from_plain(pwvst3_instance* instance, uint32_t id, double plain,
                                         double* normalized);

/* ------------------------------------------------------------------------- */
/* Programs (IUnitInfo) */

int32_t pwvst3_instance_program_list_count(pwvst3_instance* instance);
int pwvst3_instance_program_list_info(pwvst3_instance* instance, int32_t index,
                                      pwvst3_program_list_info* out);
int pwvst3_instance_program_name(pwvst3_instance* instance, int32_t list_id,
                                 int32_t program_index, char* out, uint32_t capacity);
/* ------------------------------------------------------------------------- */
/* State (IComponent and IEditController) */

int pwvst3_instance_get_component_state(pwvst3_instance* instance, uint8_t** out_data,
                                        int32_t* out_size, char** out_error);
int pwvst3_instance_set_component_state(pwvst3_instance* instance, const uint8_t* data,
                                        int32_t size, char** out_error);
int pwvst3_instance_get_controller_state(pwvst3_instance* instance, uint8_t** out_data,
                                         int32_t* out_size, char** out_error);
int pwvst3_instance_set_controller_state(pwvst3_instance* instance, const uint8_t* data,
                                         int32_t size, char** out_error);

/* ------------------------------------------------------------------------- */
/* Editor view */

int pwvst3_instance_create_view(pwvst3_instance* instance, char** out_error);
void pwvst3_instance_destroy_view(pwvst3_instance* instance);
int pwvst3_instance_view_size(pwvst3_instance* instance, int32_t* width, int32_t* height);
int pwvst3_instance_view_can_resize(pwvst3_instance* instance);
int pwvst3_instance_view_check_size(pwvst3_instance* instance, int32_t* width, int32_t* height);
int pwvst3_instance_view_attach(pwvst3_instance* instance, uint64_t parent, char** out_error);
void pwvst3_instance_view_detach(pwvst3_instance* instance);
int pwvst3_instance_view_on_size(pwvst3_instance* instance, int32_t width, int32_t height,
                                 char** out_error);
void pwvst3_instance_view_focus(pwvst3_instance* instance, int focused);
int pwvst3_instance_take_view_resize(pwvst3_instance* instance, int32_t* width, int32_t* height);

/* ------------------------------------------------------------------------- */
/* Linux IRunLoop support */

int32_t pwvst3_instance_runloop_fd_count(pwvst3_instance* instance);
int32_t pwvst3_instance_runloop_fds(pwvst3_instance* instance, int32_t* fds, int32_t capacity);
void pwvst3_instance_runloop_dispatch_fd(pwvst3_instance* instance, int32_t fd);
void pwvst3_instance_runloop_pump_timers(pwvst3_instance* instance);

#ifdef __cplusplus
}
#endif

#endif
