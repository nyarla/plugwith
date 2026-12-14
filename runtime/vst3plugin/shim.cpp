// C++ plugin-side shim for the VST3 wrapper.
//
// The VST3 ABI is a set of C++ COM interfaces. This file owns the exported
// factory, component, audio processor, edit controller and editor view, and
// forwards the actual work to the Go bridge in bridge.go. The Go side hosts
// one VST2, VST3 or CLAP plugin through runtime/pluginhost.
//
// The VST3 interface headers are vendored under lib/vst3/include (MIT, see
// lib/vst3/include/LICENSE). Nothing of the SDK is compiled into the wrapper:
// only the pure interface headers are used.

#include "shim.h"

#include <algorithm>
#include <atomic>
#include <chrono>
#include <cmath>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <dlfcn.h>
#include <mutex>
#include <string>
#include <strings.h>
#include <thread>
#include <unordered_map>
#include <vector>

#include "pluginterfaces/base/funknown.h"
#include "pluginterfaces/base/ibstream.h"
#include "pluginterfaces/base/ipluginbase.h"
#include "pluginterfaces/gui/iplugview.h"
#include "pluginterfaces/vst/ivstaudioprocessor.h"
#include "pluginterfaces/vst/ivstcomponent.h"
#include "pluginterfaces/vst/ivsteditcontroller.h"
#include "pluginterfaces/vst/ivstevents.h"
#include "pluginterfaces/vst/ivstmessage.h"
#include "pluginterfaces/vst/ivstmidicontrollers.h"
#include "pluginterfaces/vst/ivstparameterchanges.h"
#include "pluginterfaces/vst/ivstunits.h"
#include "pluginterfaces/vst/vstspeaker.h"

extern "C" {
uint64_t goVST3CreateBridge(void);
int goVST3RetainBridge(uint64_t id);
void goVST3ReleaseBridge(uint64_t id);
int goVST3Description(pw_vst3_description* out);
int goVST3Initialize(uint64_t id);
void goVST3SetSampleRate(uint64_t id, double rate);
void goVST3SetBlockSize(uint64_t id, int32_t frames);
int goVST3SetActive(uint64_t id, int32_t state);
int goVST3SetProcessing(uint64_t id, int32_t state);
int32_t goVST3AudioInputs(uint64_t id);
int32_t goVST3AudioOutputs(uint64_t id);
int goVST3CanReceiveMIDI(uint64_t id);
int goVST3CanSendMIDI(uint64_t id);
uint32_t goVST3LatencySamples(uint64_t id);
uint32_t goVST3TailSamples(uint64_t id);
int32_t goVST3ParamCount(uint64_t id);
int goVST3ParamInfo(uint64_t id, int32_t index, pw_vst3_param_info* out);
double goVST3ParamValue(uint64_t id, uint32_t param);
void goVST3SetParamValue(uint64_t id, uint32_t param, double value);
int goVST3ParamDisplay(uint64_t id, uint32_t param, double value, char* out, int32_t capacity);
int goVST3CanAutomate(uint64_t id, uint32_t param);
int32_t goVST3ProgramCount(uint64_t id);
int32_t goVST3Program(uint64_t id);
int goVST3SetProgram(uint64_t id, int32_t index);
int goVST3ProgramName(uint64_t id, int32_t index, char* out, int32_t capacity);
int goVST3CurrentProgramName(uint64_t id, char* out, int32_t capacity);
int32_t goVST3GetState(uint64_t id, char** out);
int goVST3SetState(uint64_t id, char* data, int32_t length);
int goVST3HasEditor(uint64_t id);
int goVST3OpenEditor(uint64_t id, uintptr_t parent);
void goVST3CloseEditor(uint64_t id);
void goVST3EditorIdle(uint64_t id);
int goVST3EditorSize(uint64_t id, int32_t* width, int32_t* height);
int goVST3EditorCanResize(uint64_t id);
int goVST3CheckEditorSize(uint64_t id, int32_t* width, int32_t* height);
int goVST3SetEditorSize(uint64_t id, int32_t width, int32_t height);
int goVST3TakeEditorResize(uint64_t id, int32_t* width, int32_t* height);
void goVST3SetTransport(uint64_t id, const pw_vst3_transport* transport);
int goVST3ProcessFloat(uint64_t id, int32_t frames, float** inputs, int32_t inputChannels,
                       float** outputs, int32_t outputChannels, pw_vst3_midi_event* events,
                       int32_t eventCount);
int goVST3ProcessDouble(uint64_t id, int32_t frames, double** inputs, int32_t inputChannels,
                        double** outputs, int32_t outputChannels, pw_vst3_midi_event* events,
                        int32_t eventCount);
int32_t goVST3OutputEventCount(uint64_t id);
int goVST3OutputEvent(uint64_t id, int32_t index, uint32_t* frame, uint8_t* buffer,
                      uint32_t capacity, uint32_t* size);
int32_t goVST3OutputParameterChangeCount(uint64_t id);
int goVST3OutputParameterChange(uint64_t id, int32_t index, uint32_t* param, int32_t* frame, float* value);
void goVST3ClearOutputParameterChanges(uint64_t id);
int goVST3TakeAutomateEvent(uint64_t id, uint32_t* param, float* value);
int goVST3TakeControlEvent(uint64_t id, int32_t* kind, uint32_t* param, float* value);
}

namespace {

using namespace Steinberg;
using namespace Steinberg::Vst;

const TUID kPeerUID = INLINE_UID(0x504C4757, 0x49544800, 0x56535433, 0x50454552);

const pw_vst3_description& pluginDescription();

struct PluginUIDs
{
	TUID processor;
	TUID controller;

	PluginUIDs()
	{
		const auto& desc = pluginDescription();
		std::memcpy(processor, desc.processor_id, sizeof(TUID));
		std::memcpy(controller, desc.controller_id, sizeof(TUID));
	}
};

const PluginUIDs& pluginUIDs()
{
	static const PluginUIDs value;
	return value;
}

constexpr int32 kMaxParams = 4096;
constexpr int32 kMaxStateSize = 64 * 1024 * 1024;

bool sameIID(const TUID a, const TUID b)
{
	return FUnknownPrivate::iidEqual(a, b);
}

bool sameClassID(FIDString a, const TUID b)
{
	return a != nullptr && std::memcmp(a, b, sizeof(TUID)) == 0;
}

class RefCounted
{
public:
	uint32 addRef()
	{
		return ++refs_;
	}

	uint32 release()
	{
		const auto refs = --refs_;
		if (refs == 0)
			delete this;
		return refs;
	}

	int32 refCount() const { return refs_.load(); }

protected:
	virtual ~RefCounted() = default;

private:
	std::atomic<uint32> refs_{1};
};

void fixedString(const char8* data, size_t size, std::string& out)
{
	out.assign(data, strnlen(data, size));
}

template <size_t N>
std::string fixedString(const char8 (&data)[N])
{
	return std::string(data, strnlen(data, N));
}

void copyTo(char8* dst, size_t size, const std::string& value)
{
	if (size == 0)
		return;
	const size_t n = std::min(value.size(), size - 1);
	std::memcpy(dst, value.data(), n);
	dst[n] = 0;
}

void setString(String128 target, const std::string& value)
{
	std::memset(target, 0, sizeof(String128));
	size_t i = 0;
	size_t out = 0;
	while (i < value.size() && out < 127)
	{
		unsigned char c = static_cast<unsigned char>(value[i++]);
		uint32_t cp = c;
		if (c >= 0x80)
		{
			int extra = 0;
			if ((c & 0xE0) == 0xC0)
				cp = c & 0x1F, extra = 1;
			else if ((c & 0xF0) == 0xE0)
				cp = c & 0x0F, extra = 2;
			else if ((c & 0xF8) == 0xF0)
				cp = c & 0x07, extra = 3;
			else
				cp = '?';
			for (int k = 0; k < extra && i < value.size(); k++)
			{
				const unsigned char next = static_cast<unsigned char>(value[i++]);
				if ((next & 0xC0) != 0x80)
				{
					cp = '?';
					break;
				}
				cp = (cp << 6) | (next & 0x3F);
			}
		}
		if (cp >= 0xD800 && cp <= 0xDFFF)
			cp = '?';
		if (cp < 0x10000)
		{
			target[out++] = static_cast<char16>(cp);
		}
		else if (out + 1 < 127)
		{
			cp -= 0x10000;
			target[out++] = static_cast<char16>(0xD800 + (cp >> 10));
			target[out++] = static_cast<char16>(0xDC00 + (cp & 0x3FF));
		}
	}
	target[out] = 0;
}

const pw_vst3_description& pluginDescription()
{
	static const pw_vst3_description desc = [] {
		pw_vst3_description value = {};
		if (!goVST3Description(&value))
		{
			copyTo(value.name, sizeof(value.name), "plugwith-vst3");
			copyTo(value.vendor, sizeof(value.vendor), "nyarla");
			copyTo(value.product, sizeof(value.product), "plugwith-vst3");
			copyTo(value.version, sizeof(value.version), "1.0.0");
		}
		return value;
	}();
	return desc;
}

std::string descriptionName()
{
	const std::string name = fixedString(pluginDescription().name);
	return name.empty() ? "plugwith-vst3" : name;
}

std::string descriptionVendor()
{
	const std::string vendor = fixedString(pluginDescription().vendor);
	return vendor.empty() ? "nyarla" : vendor;
}

std::string descriptionVersion()
{
	const std::string version = fixedString(pluginDescription().version);
	return version.empty() ? "1.0.0" : version;
}

bool debugEnabled()
{
	const char* const value = std::getenv("PLUGWITH_VST3_DEBUG");
	return value != nullptr && value[0] != 0 && std::strcmp(value, "0") != 0 &&
	       strcasecmp(value, "false") != 0;
}

bool idleThreadEnabled()
{
	const char* const value = std::getenv("PLUGWITH_VST3_IDLE_THREAD");
	return value != nullptr && value[0] != 0 && std::strcmp(value, "0") != 0 &&
	       strcasecmp(value, "false") != 0;
}

void debugLog(const char* message)
{
	if (!debugEnabled())
		return;
	std::fprintf(stderr, "plugwith-vst3: %s\n", message);
}

bool readStream(IBStream* stream, std::vector<uint8_t>& out)
{
	out.clear();
	if (stream == nullptr)
		return false;
	std::vector<uint8_t> chunk(16384);
	while (out.size() < static_cast<size_t>(kMaxStateSize))
	{
		int32 read = 0;
		const tresult result = stream->read(chunk.data(), static_cast<int32>(chunk.size()), &read);
		if (result != kResultOk && result != kResultTrue)
			return false;
		if (read <= 0)
			break;
		out.insert(out.end(), chunk.begin(), chunk.begin() + read);
	}
	return out.size() < static_cast<size_t>(kMaxStateSize);
}

bool writeStream(IBStream* stream, const void* data, int32 size)
{
	if (stream == nullptr || size < 0)
		return false;
	int32 written = 0;
	tresult result = stream->write(const_cast<void*>(data), size, &written);
	if (result != kResultOk && result != kResultTrue)
		return false;
	return written == size;
}

int32 channelCount(SpeakerArrangement arrangement)
{
	return static_cast<int32>(__builtin_popcountll(static_cast<unsigned long long>(arrangement)));
}

SpeakerArrangement arrangementForChannels(int32 channels)
{
	switch (channels)
	{
	case 0: return SpeakerArr::kEmpty;
	case 1: return SpeakerArr::kMono;
	case 2: return SpeakerArr::kStereo;
	case 4: return SpeakerArr::k40Music;
	case 5: return SpeakerArr::k50;
	case 6: return SpeakerArr::k51;
	case 8: return SpeakerArr::k71Music;
	default:
		if (channels > 0 && channels < 64)
			return (1ULL << channels) - 1;
		return SpeakerArr::kEmpty;
	}
}

void setBusName(BusInfo& bus, const char* name)
{
	setString(bus.name, name);
}

void midiEvent(pw_vst3_midi_event& event, uint32_t frame, const uint8_t* data, size_t size)
{
	event.frame = frame;
	event.size = static_cast<uint32_t>(std::min<size_t>(size, PW_VST3_EVENT_DATA_SIZE));
	if (event.size > 0)
		std::memcpy(event.data, data, event.size);
}

bool eventToMIDI(const Event& e, pw_vst3_midi_event& out)
{
	switch (e.type)
	{
	case Event::kNoteOnEvent:
	{
		const uint8_t data[3] = {
			static_cast<uint8_t>(0x90 | (e.noteOn.channel & 0x0F)),
			static_cast<uint8_t>(std::max<int>(0, std::min<int>(127, e.noteOn.pitch))),
			static_cast<uint8_t>(std::max(0.0f, std::min(1.0f, e.noteOn.velocity)) * 127.0f + 0.5f),
		};
		midiEvent(out, std::max<int32>(0, e.sampleOffset), data, sizeof(data));
		return true;
	}
	case Event::kNoteOffEvent:
	{
		const uint8_t data[3] = {
			static_cast<uint8_t>(0x80 | (e.noteOff.channel & 0x0F)),
			static_cast<uint8_t>(std::max<int>(0, std::min<int>(127, e.noteOff.pitch))),
			static_cast<uint8_t>(std::max(0.0f, std::min(1.0f, e.noteOff.velocity)) * 127.0f + 0.5f),
		};
		midiEvent(out, std::max<int32>(0, e.sampleOffset), data, sizeof(data));
		return true;
	}
	case Event::kPolyPressureEvent:
	{
		const uint8_t data[3] = {
			static_cast<uint8_t>(0xA0 | (e.polyPressure.channel & 0x0F)),
			static_cast<uint8_t>(std::max<int>(0, std::min<int>(127, e.polyPressure.pitch))),
			static_cast<uint8_t>(std::max(0.0f, std::min(1.0f, e.polyPressure.pressure)) * 127.0f + 0.5f),
		};
		midiEvent(out, std::max<int32>(0, e.sampleOffset), data, sizeof(data));
		return true;
	}
	case Event::kDataEvent:
	{
		if (e.data.bytes == nullptr || e.data.size == 0)
			return false;
		midiEvent(out, std::max<int32>(0, e.sampleOffset), e.data.bytes, e.data.size);
		return true;
	}
	case Event::kLegacyMIDICCOutEvent:
	{
		const auto& cc = e.midiCCOut;
		uint8_t data[3] = {0, 0, 0};
		size_t size = 0;
		if (cc.controlNumber < 128)
		{
			data[0] = static_cast<uint8_t>(0xB0 | (cc.channel & 0x0F));
			data[1] = cc.controlNumber;
			data[2] = static_cast<uint8_t>(cc.value & 0x7F);
			size = 3;
		}
		else if (cc.controlNumber == kPitchBend)
		{
			data[0] = static_cast<uint8_t>(0xE0 | (cc.channel & 0x0F));
			data[1] = static_cast<uint8_t>(cc.value & 0x7F);
			data[2] = static_cast<uint8_t>(cc.value2 & 0x7F);
			size = 3;
		}
		else if (cc.controlNumber == kAfterTouch)
		{
			data[0] = static_cast<uint8_t>(0xD0 | (cc.channel & 0x0F));
			data[1] = static_cast<uint8_t>(cc.value & 0x7F);
			size = 2;
		}
		else if (cc.controlNumber == kCtrlProgramChange)
		{
			data[0] = static_cast<uint8_t>(0xC0 | (cc.channel & 0x0F));
			data[1] = static_cast<uint8_t>(cc.value & 0x7F);
			size = 2;
		}
		else if (cc.controlNumber == kCtrlPolyPressure)
		{
			data[0] = static_cast<uint8_t>(0xA0 | (cc.channel & 0x0F));
			data[1] = static_cast<uint8_t>(cc.value & 0x7F);
			data[2] = static_cast<uint8_t>(cc.value2 & 0x7F);
			size = 3;
		}
		if (size == 0)
			return false;
		midiEvent(out, std::max<int32>(0, e.sampleOffset), data, size);
		return true;
	}
	default:
		return false;
	}
}

} // namespace

namespace {

class Component;
class Controller;
class View;

/* g_controllers lets the Go bridge flush the controller's queued gestures
 * without an editor view (X-20). A View only exists while the outer host has
 * an editor, so its timer cannot be the only delivery path for beginEdit /
 * endEdit / restartComponent. The Go main-thread service calls
 * pw_vst3_flush_control_edits, which looks the controller up here. */
namespace
{
std::mutex g_controllerMutex;
std::unordered_map<uint64_t, Controller*> g_controllers;
}

static void registerController(uint64_t id, Controller* controller)
{
	if (id == 0 || controller == nullptr)
		return;
	std::lock_guard<std::mutex> lock(g_controllerMutex);
	g_controllers[id] = controller;
}

static bool removeControllerIfLast(uint64_t id, Controller* controller);

static void unregisterController(uint64_t id, Controller* controller)
{
	if (id == 0)
		return;
	std::lock_guard<std::mutex> lock(g_controllerMutex);
	auto it = g_controllers.find(id);
	if (it != g_controllers.end() && it->second == controller)
		g_controllers.erase(it);
}

/* A private interface used only inside this module. When the host connects
 * the component and controller through IConnectionPoint, the controller asks
 * the component for its bridge id and adopts the same plugin instance. */
class IPWCorePeer : public FUnknown
{
public:
	virtual uint64_t PLUGIN_API bridgeID() = 0;
};

class Component final : public IComponent, public IAudioProcessor, public IConnectionPoint,
                        public IPWCorePeer, public RefCounted
{
public:
	Component()
	{
		bridge_ = goVST3CreateBridge();
	}

	~Component() override
	{
		if (bridge_ != 0)
		{
			goVST3SetActive(bridge_, 0);
			goVST3ReleaseBridge(bridge_);
			bridge_ = 0;
		}
	}

	tresult PLUGIN_API queryInterface(const TUID iid, void** obj) override
	{
		if (obj == nullptr)
			return kInvalidArgument;
		if (sameIID(iid, FUnknown_iid) || sameIID(iid, IComponent_iid))
		{
			*obj = static_cast<IComponent*>(this);
			addRef();
			return kResultOk;
		}
		if (sameIID(iid, IPluginBase_iid))
		{
			*obj = static_cast<IPluginBase*>(static_cast<IComponent*>(this));
			addRef();
			return kResultOk;
		}
		if (sameIID(iid, IAudioProcessor_iid))
		{
			*obj = static_cast<IAudioProcessor*>(this);
			addRef();
			return kResultOk;
		}
		if (sameIID(iid, IConnectionPoint_iid))
		{
			*obj = static_cast<IConnectionPoint*>(this);
			addRef();
			return kResultOk;
		}
		if (sameIID(iid, kPeerUID))
		{
			*obj = static_cast<IPWCorePeer*>(this);
			addRef();
			return kResultOk;
		}
		*obj = nullptr;
		return kNoInterface;
	}

	uint32 PLUGIN_API addRef() override { return RefCounted::addRef(); }
	uint32 PLUGIN_API release() override { return RefCounted::release(); }

	tresult PLUGIN_API initialize(FUnknown*) override
	{
		if (bridge_ == 0 || !goVST3Initialize(bridge_))
			return kResultFalse;
		refreshBuses();
		return kResultOk;
	}

	tresult PLUGIN_API terminate() override { return kResultOk; }

	tresult PLUGIN_API getControllerClassId(TUID classId) override
	{
		std::memcpy(classId, pluginUIDs().controller, sizeof(TUID));
		return kResultOk;
	}

	tresult PLUGIN_API setIoMode(IoMode) override { return kResultOk; }

	int32 PLUGIN_API getBusCount(MediaType type, BusDirection dir) override
	{
		refreshBuses();
		if (type == kAudio)
			return (dir == kInput ? audioInputs_ : audioOutputs_) > 0 ? 1 : 0;
		if (type == kEvent)
			return (dir == kInput ? midiInput_ : midiOutput_) ? 1 : 0;
		return 0;
	}

	tresult PLUGIN_API getBusInfo(MediaType type, BusDirection dir, int32 index,
	                              BusInfo& bus) override
	{
		refreshBuses();
		if (index != 0)
			return kInvalidArgument;
		std::memset(&bus, 0, sizeof(bus));
		bus.mediaType = type;
		bus.direction = dir;
		bus.busType = kMain;
		bus.flags = BusInfo::kDefaultActive;
		if (type == kAudio)
		{
			const int32 channels = dir == kInput ? audioInputs_ : audioOutputs_;
			if (channels <= 0)
				return kInvalidArgument;
			bus.channelCount = channels;
			setBusName(bus, dir == kInput ? "Input" : "Output");
			return kResultOk;
		}
		if (type == kEvent)
		{
			const bool enabled = dir == kInput ? midiInput_ : midiOutput_;
			if (!enabled)
				return kInvalidArgument;
			bus.channelCount = 1;
			setBusName(bus, dir == kInput ? "MIDI In" : "MIDI Out");
			return kResultOk;
		}
		return kInvalidArgument;
	}

	tresult PLUGIN_API getRoutingInfo(RoutingInfo&, RoutingInfo&) override
	{
		return kNotImplemented;
	}

	tresult PLUGIN_API activateBus(MediaType, BusDirection, int32, TBool) override
	{
		return kResultOk;
	}

	tresult PLUGIN_API setActive(TBool state) override
	{
		return goVST3SetActive(bridge_, state) ? kResultOk : kResultFalse;
	}

	tresult PLUGIN_API setState(IBStream* state) override
	{
		std::vector<uint8_t> data;
		if (!readStream(state, data))
			return kResultFalse;
		if (data.empty() || !goVST3SetState(bridge_, reinterpret_cast<char*>(data.data()),
		                                    static_cast<int32>(data.size())))
			return kResultFalse;
		refreshBuses();
		return kResultOk;
	}

	tresult PLUGIN_API getState(IBStream* state) override
	{
		char* data = nullptr;
		const int32 size = goVST3GetState(bridge_, &data);
		if (size <= 0 || data == nullptr)
			return kResultFalse;
		const bool ok = writeStream(state, data, size);
		std::free(data);
		return ok ? kResultOk : kResultFalse;
	}

	tresult PLUGIN_API setBusArrangements(SpeakerArrangement* inputs, int32 numIns,
	                                      SpeakerArrangement* outputs, int32 numOuts) override
	{
		refreshBuses();
		const int32 expectedIns = audioInputs_ > 0 ? 1 : 0;
		const int32 expectedOuts = audioOutputs_ > 0 ? 1 : 0;
		if (numIns != expectedIns || numOuts != expectedOuts)
			return kResultFalse;
		if (expectedIns > 0 && channelCount(inputs[0]) != audioInputs_)
			return kResultFalse;
		if (expectedOuts > 0 && channelCount(outputs[0]) != audioOutputs_)
			return kResultFalse;
		return kResultTrue;
	}

	tresult PLUGIN_API getBusArrangement(BusDirection dir, int32 index,
	                                      SpeakerArrangement& arr) override
	{
		refreshBuses();
		if (index != 0)
			return kInvalidArgument;
		arr = arrangementForChannels(dir == kInput ? audioInputs_ : audioOutputs_);
		return kResultOk;
	}

	tresult PLUGIN_API canProcessSampleSize(int32 symbolicSampleSize) override
	{
		return symbolicSampleSize == kSample32 || symbolicSampleSize == kSample64 ? kResultOk
		                                                                          : kResultFalse;
	}

	uint32 PLUGIN_API getLatencySamples() override
	{
		return bridge_ != 0 ? goVST3LatencySamples(bridge_) : 0;
	}

	tresult PLUGIN_API setupProcessing(ProcessSetup& setup) override
	{
		setup_ = setup;
		if (setup.sampleRate <= 0 || setup.maxSamplesPerBlock <= 0)
			return kResultFalse;
		goVST3SetSampleRate(bridge_, setup.sampleRate);
		goVST3SetBlockSize(bridge_, setup.maxSamplesPerBlock);
		return kResultOk;
	}

	tresult PLUGIN_API setProcessing(TBool state) override
	{
		return goVST3SetProcessing(bridge_, state) ? kResultOk : kResultFalse;
	}

	tresult PLUGIN_API process(ProcessData& data) override
	{
		if (data.numSamples <= 0)
			return kResultOk;

		applyProcessContext(data.processContext);
		applyInputParameterChanges(data.inputParameterChanges);

		std::vector<pw_vst3_midi_event> events;
		if (data.inputEvents != nullptr)
		{
			const int32 count = std::min<int32>(data.inputEvents->getEventCount(), 4096);
			events.reserve(count);
			for (int32 i = 0; i < count; i++)
			{
				Event event = {};
				if (data.inputEvents->getEvent(i, event) != kResultOk)
					continue;
				if (event.sampleOffset < 0 || event.sampleOffset >= data.numSamples)
					event.sampleOffset = std::max<int32>(0, std::min<int32>(data.numSamples - 1, event.sampleOffset));
				pw_vst3_midi_event midi = {};
				if (!eventToMIDI(event, midi))
					continue;
				events.push_back(midi);
			}
		}

		int32 inputChannels = 0;
		int32 outputChannels = 0;
		float** floatInputs = nullptr;
		float** floatOutputs = nullptr;
		double** doubleInputs = nullptr;
		double** doubleOutputs = nullptr;
		if (data.numInputs > 0)
		{
			inputChannels = data.inputs[0].numChannels;
			if (data.symbolicSampleSize == kSample32)
				floatInputs = data.inputs[0].channelBuffers32;
			else
				doubleInputs = data.inputs[0].channelBuffers64;
		}
		if (data.numOutputs > 0)
		{
			outputChannels = data.outputs[0].numChannels;
			if (data.symbolicSampleSize == kSample32)
				floatOutputs = data.outputs[0].channelBuffers32;
			else
				doubleOutputs = data.outputs[0].channelBuffers64;
		}

		bool ok = false;
		if (data.symbolicSampleSize == kSample32)
			ok = goVST3ProcessFloat(bridge_, data.numSamples, floatInputs, inputChannels,
			                        floatOutputs, outputChannels,
			                        events.empty() ? nullptr : events.data(),
			                        static_cast<int32>(events.size())) != 0;
		else
			ok = goVST3ProcessDouble(bridge_, data.numSamples, doubleInputs, inputChannels,
			                         doubleOutputs, outputChannels,
			                         events.empty() ? nullptr : events.data(),
			                         static_cast<int32>(events.size())) != 0;

		copyOutputEvents(data.outputEvents);
		flushOutputParameterChanges(data.outputParameterChanges, data.numSamples);
		flushParameterEdits(data.outputParameterChanges);
		return ok ? kResultOk : kResultFalse;
	}

	uint32 PLUGIN_API getTailSamples() override
	{
		return bridge_ != 0 ? goVST3TailSamples(bridge_) : kNoTail;
	}

	tresult PLUGIN_API connect(IConnectionPoint* other) override
	{
		// The controller adopts the component's bridge when it is connected.
		(void)other;
		return kResultOk;
	}

	tresult PLUGIN_API disconnect(IConnectionPoint*) override { return kResultOk; }
	tresult PLUGIN_API notify(IMessage*) override { return kNotImplemented; }

	uint64_t PLUGIN_API bridgeID() override { return bridge_; }

private:
	void refreshBuses()
	{
		audioInputs_ = goVST3AudioInputs(bridge_);
		audioOutputs_ = goVST3AudioOutputs(bridge_);
		midiInput_ = goVST3CanReceiveMIDI(bridge_) != 0;
		midiOutput_ = goVST3CanSendMIDI(bridge_) != 0;
	}

	void applyProcessContext(const ProcessContext* context)
	{
		if (context == nullptr)
		{
			goVST3SetTransport(bridge_, nullptr);
			return;
		}
		pw_vst3_transport transport = {};
		transport.sample_rate = context->sampleRate;
		transport.project_time_samples = context->projectTimeSamples;
		transport.system_time = context->systemTime;
		transport.project_time_music = context->projectTimeMusic;
		transport.bar_position_music = context->barPositionMusic;
		transport.cycle_start_music = context->cycleStartMusic;
		transport.cycle_end_music = context->cycleEndMusic;
		transport.tempo = context->tempo;
		transport.time_sig_numerator = context->timeSigNumerator;
		transport.time_sig_denominator = context->timeSigDenominator;
		transport.smpte_offset_subframes = context->smpteOffsetSubframes;
		transport.frame_rate_fps = context->frameRate.framesPerSecond;
		transport.samples_to_next_clock = context->samplesToNextClock;
		transport.state = context->state;
		goVST3SetTransport(bridge_, &transport);
	}

	void applyInputParameterChanges(IParameterChanges* changes)
	{
		if (changes == nullptr)
			return;
		const int32 count = std::min<int32>(changes->getParameterCount(), kMaxParams);
		for (int32 i = 0; i < count; i++)
		{
			IParamValueQueue* queue = changes->getParameterData(i);
			if (queue == nullptr)
				continue;
			const int32 points = queue->getPointCount();
			if (points <= 0)
				continue;
			int32 offset = 0;
			ParamValue value = 0;
			if (queue->getPoint(points - 1, offset, value) == kResultOk)
				goVST3SetParamValue(bridge_, queue->getParameterId(), value);
		}
	}

	void flushOutputParameterChanges(IParameterChanges* changes, int32 numSamples)
	{
		// A null output list must not consume the queue: the next process call
		// with a valid list can still return the automation.
		if (changes == nullptr)
			return;
		const int32 count = std::min<int32>(goVST3OutputParameterChangeCount(bridge_), kMaxParams);
		for (int32 i = 0; i < count; i++)
		{
			uint32 param = 0;
			int32 frame = 0;
			float value = 0;
			if (!goVST3OutputParameterChange(bridge_, i, &param, &frame, &value))
				continue;
			if (frame < 0)
				frame = 0;
			if (numSamples > 0 && frame >= numSamples)
				frame = numSamples - 1;
			int32 index = 0;
			IParamValueQueue* queue = changes->addParameterData(static_cast<ParamID>(param), index);
			if (queue == nullptr)
				continue;
			int32 pointIndex = 0;
			queue->addPoint(frame, value, pointIndex);
		}
		goVST3ClearOutputParameterChanges(bridge_);
	}

	void flushParameterEdits(IParameterChanges* changes)
	{
		// A null output list must not consume the queue: the next process call
		// with a valid list can still return the automation.
		if (changes == nullptr)
			return;
		uint32 param = 0;
		float value = 0;
		while (goVST3TakeAutomateEvent(bridge_, &param, &value))
		{
			int32 index = 0;
			IParamValueQueue* queue = changes->addParameterData(static_cast<ParamID>(param), index);
			if (queue == nullptr)
				continue;
			int32 pointIndex = 0;
			queue->addPoint(0, value, pointIndex);
		}
	}

	void copyOutputEvents(IEventList* output)
	{
		sysexBuffers_.clear();
		if (output == nullptr)
			return;
		const int32 count = std::min<int32>(goVST3OutputEventCount(bridge_), 4096);
		for (int32 i = 0; i < count; i++)
		{
			uint32_t frame = 0;
			uint32_t size = 0;
			uint8_t buffer[PW_VST3_EVENT_DATA_SIZE] = {};
			if (!goVST3OutputEvent(bridge_, i, &frame, buffer, PW_VST3_EVENT_DATA_SIZE, &size) ||
			    size == 0)
				continue;
			addMIDIEvent(output, frame, buffer, size);
		}
	}

	void addMIDIEvent(IEventList* output, uint32_t frame, const uint8_t* data, uint32_t size)
	{
		if (size == 0)
			return;
		const uint8_t status = data[0];
		Event event = {};
		event.busIndex = 0;
		event.sampleOffset = static_cast<int32>(frame);
		event.ppqPosition = 0;
		event.flags = 0;
		switch (status & 0xF0)
		{
		case 0x80:
			if (size < 3)
				return;
			event.type = Event::kNoteOffEvent;
			event.noteOff.channel = status & 0x0F;
			event.noteOff.pitch = data[1];
			event.noteOff.velocity = data[2] / 127.0f;
			event.noteOff.noteId = -1;
			event.noteOff.tuning = 0;
			break;
		case 0x90:
			if (size < 3)
				return;
			if (data[2] == 0)
			{
				event.type = Event::kNoteOffEvent;
				event.noteOff.channel = status & 0x0F;
				event.noteOff.pitch = data[1];
				event.noteOff.velocity = 0;
				event.noteOff.noteId = -1;
			}
			else
			{
				event.type = Event::kNoteOnEvent;
				event.noteOn.channel = status & 0x0F;
				event.noteOn.pitch = data[1];
				event.noteOn.velocity = data[2] / 127.0f;
				event.noteOn.tuning = 0;
				event.noteOn.length = 0;
				event.noteOn.noteId = -1;
			}
			break;
		case 0xA0:
			if (size < 3)
				return;
			event.type = Event::kPolyPressureEvent;
			event.polyPressure.channel = status & 0x0F;
			event.polyPressure.pitch = data[1];
			event.polyPressure.pressure = data[2] / 127.0f;
			event.polyPressure.noteId = -1;
			break;
		case 0xB0:
			if (size < 3)
				return;
			event.type = Event::kLegacyMIDICCOutEvent;
			event.midiCCOut.controlNumber = data[1];
			event.midiCCOut.channel = status & 0x0F;
			event.midiCCOut.value = data[2];
			event.midiCCOut.value2 = 0;
			break;
		case 0xC0:
			if (size < 2)
				return;
			event.type = Event::kLegacyMIDICCOutEvent;
			event.midiCCOut.controlNumber = kCtrlProgramChange;
			event.midiCCOut.channel = status & 0x0F;
			event.midiCCOut.value = data[1];
			event.midiCCOut.value2 = 0;
			break;
		case 0xD0:
			if (size < 2)
				return;
			event.type = Event::kLegacyMIDICCOutEvent;
			event.midiCCOut.controlNumber = kAfterTouch;
			event.midiCCOut.channel = status & 0x0F;
			event.midiCCOut.value = data[1];
			event.midiCCOut.value2 = 0;
			break;
		case 0xE0:
			if (size < 3)
				return;
			event.type = Event::kLegacyMIDICCOutEvent;
			event.midiCCOut.controlNumber = kPitchBend;
			event.midiCCOut.channel = status & 0x0F;
			event.midiCCOut.value = data[1];
			event.midiCCOut.value2 = data[2];
			break;
		case 0xF0:
		{
			event.type = Event::kDataEvent;
			event.data.type = DataEvent::kMidiSysEx;
			event.data.size = size;
			sysexBuffers_.emplace_back(data, data + size);
			event.data.bytes = sysexBuffers_.back().data();
			break;
		}
		default:
			return;
		}
		output->addEvent(event);
	}

	uint64_t bridge_ = 0;
	int32 audioInputs_ = 0;
	int32 audioOutputs_ = 0;
	bool midiInput_ = false;
	bool midiOutput_ = false;
	ProcessSetup setup_ = {};
	std::vector<std::vector<uint8_t>> sysexBuffers_;
};

class Controller final : public IEditController, public IUnitInfo, public IConnectionPoint,
                         public IPWCorePeer, public RefCounted
{
public:
	~Controller() override
	{
		{
			std::lock_guard<std::mutex> lock(stateMutex_);
			if (handler_ != nullptr)
			{
				handler_->release();
				handler_ = nullptr;
			}
		}
		if (bridge_ != 0)
		{
			unregisterController(bridge_, this);
			goVST3ReleaseBridge(bridge_);
			bridge_ = 0;
		}
	}

	bool ensureBridge()
	{
		uint64_t bridge = 0;
		{
			std::lock_guard<std::mutex> lock(stateMutex_);
			bridge = bridge_;
		}
		if (bridge == 0)
		{
			uint64_t created = goVST3CreateBridge();
			if (created == 0)
				return false;
			{
				std::lock_guard<std::mutex> lock(stateMutex_);
				if (bridge_ == 0)
				{
					bridge_ = created;
					created = 0;
					registerController(bridge_, this);
				}
				bridge = bridge_;
			}
			if (created != 0)
				goVST3ReleaseBridge(created);
		}
		return bridge != 0 && goVST3Initialize(bridge) != 0;
	}

	uint64_t bridgeID() const
	{
		std::lock_guard<std::mutex> lock(stateMutex_);
		return bridge_;
	}

	tresult PLUGIN_API queryInterface(const TUID iid, void** obj) override
	{
		if (obj == nullptr)
			return kInvalidArgument;
		if (sameIID(iid, FUnknown_iid) || sameIID(iid, IEditController_iid))
		{
			*obj = static_cast<IEditController*>(this);
			addRef();
			return kResultOk;
		}
		if (sameIID(iid, IPluginBase_iid))
		{
			*obj = static_cast<IPluginBase*>(static_cast<IEditController*>(this));
			addRef();
			return kResultOk;
		}
		if (sameIID(iid, IUnitInfo_iid))
		{
			*obj = static_cast<IUnitInfo*>(this);
			addRef();
			return kResultOk;
		}
		if (sameIID(iid, IConnectionPoint_iid))
		{
			*obj = static_cast<IConnectionPoint*>(this);
			addRef();
			return kResultOk;
		}
		if (sameIID(iid, kPeerUID))
		{
			*obj = static_cast<IPWCorePeer*>(this);
			addRef();
			return kResultOk;
		}
		*obj = nullptr;
		return kNoInterface;
	}

	uint32 PLUGIN_API addRef() override { return RefCounted::addRef(); }
	uint32 PLUGIN_API release() override
	{
		// Remove the gesture-service lookup entry before the last reference
		// can delete the controller. A flush that already looked the pointer
		// up holds its own reference, so this ordering closes the window
		// where the service could resurrect an object during destruction.
		if (refCount() == 1)
		{
			// The registry entry is removed under the same mutex a flush
			// uses to addRef, so a concurrent flush cannot resurrect an
			// object that is already being destroyed.
			uint64_t bridge = 0;
			{
				std::lock_guard<std::mutex> lock(stateMutex_);
				bridge = bridge_;
			}
			removeControllerIfLast(bridge, this);
		}
		return RefCounted::release();
	}

	tresult PLUGIN_API initialize(FUnknown*) override { return kResultOk; }
	tresult PLUGIN_API terminate() override { return kResultOk; }

	tresult PLUGIN_API setComponentState(IBStream* state) override
	{
		if (!ensureBridge())
			return kResultFalse;
		std::vector<uint8_t> data;
		if (!readStream(state, data))
			return kResultFalse;
		if (data.empty() || !goVST3SetState(bridge_, reinterpret_cast<char*>(data.data()),
		                                    static_cast<int32>(data.size())))
			return kResultFalse;
		return kResultOk;
	}

	tresult PLUGIN_API setState(IBStream* state) override { return setComponentState(state); }

	tresult PLUGIN_API getState(IBStream* state) override
	{
		if (!ensureBridge())
			return kResultFalse;
		char* data = nullptr;
		const int32 size = goVST3GetState(bridge_, &data);
		if (size <= 0 || data == nullptr)
			return kResultFalse;
		const bool ok = writeStream(state, data, size);
		std::free(data);
		return ok ? kResultOk : kResultFalse;
	}

	int32 PLUGIN_API getParameterCount() override
	{
		return ensureBridge() ? goVST3ParamCount(bridge_) : 0;
	}

	tresult PLUGIN_API getParameterInfo(int32 index, ParameterInfo& info) override
	{
		if (!ensureBridge())
			return kResultFalse;
		pw_vst3_param_info param = {};
		if (!goVST3ParamInfo(bridge_, index, &param))
			return kInvalidArgument;
		std::memset(&info, 0, sizeof(info));
		info.id = param.id;
		info.stepCount = param.step_count;
		info.defaultNormalizedValue = param.default_normalized;
		info.flags = param.flags;
		// The wrapper flattens the inner unit map to a single root unit and
		// a single program list. Every parameter therefore belongs to unit
		// 0, matching getUnitInfo below.
		info.unitId = 0;
		setString(info.title, fixedString(param.name));
		setString(info.shortTitle, fixedString(param.short_name));
		setString(info.units, fixedString(param.unit));
		return kResultOk;
	}

	tresult PLUGIN_API getParamStringByValue(ParamID id, ParamValue value,
	                                          String128 string) override
	{
		if (!ensureBridge())
			return kResultFalse;
		char buffer[512] = {};
		if (!goVST3ParamDisplay(bridge_, static_cast<uint32_t>(id), value, buffer,
		                        sizeof(buffer)))
			return kResultFalse;
		setString(string, buffer);
		return kResultOk;
	}

	tresult PLUGIN_API getParamValueByString(ParamID, TChar*, ParamValue&) override
	{
		return kNotImplemented;
	}

	ParamValue PLUGIN_API normalizedParamToPlain(ParamID, ParamValue value) override
	{
		return value;
	}

	ParamValue PLUGIN_API plainParamToNormalized(ParamID, ParamValue value) override
	{
		return value;
	}

	ParamValue PLUGIN_API getParamNormalized(ParamID id) override
	{
		if (!ensureBridge())
			return 0;
		return goVST3ParamValue(bridge_, static_cast<uint32_t>(id));
	}

	tresult PLUGIN_API setParamNormalized(ParamID id, ParamValue value) override
	{
		if (!ensureBridge())
			return kResultFalse;
		goVST3SetParamValue(bridge_, static_cast<uint32_t>(id), value);
		return kResultOk;
	}

	tresult PLUGIN_API setComponentHandler(IComponentHandler* handler) override
	{
		{
			std::lock_guard<std::mutex> lock(stateMutex_);
			if (handler_ == handler)
				return kResultOk;
		}
		if (handler != nullptr)
			handler->addRef();
		IComponentHandler* previous = nullptr;
		{
			std::lock_guard<std::mutex> lock(stateMutex_);
			previous = handler_;
			handler_ = handler;
		}
		if (previous != nullptr)
			previous->release();
		return kResultOk;
	}

	IPlugView* PLUGIN_API createView(FIDString) override;

	int32 PLUGIN_API getUnitCount() override { return 1; }

	tresult PLUGIN_API getUnitInfo(int32 index, UnitInfo& info) override
	{
		if (index != 0)
			return kInvalidArgument;
		std::memset(&info, 0, sizeof(info));
		info.id = 0;
		info.parentUnitId = kNoParentUnitId;
		info.programListId = programCount() > 0 ? 0 : kNoProgramListId;
		setString(info.name, "Root");
		return kResultOk;
	}

	int32 PLUGIN_API getProgramListCount() override { return programCount() > 0 ? 1 : 0; }

	tresult PLUGIN_API getProgramListInfo(int32 index, ProgramListInfo& info) override
	{
		if (index != 0 || !ensureBridge())
			return kInvalidArgument;
		std::memset(&info, 0, sizeof(info));
		info.id = 0;
		info.programCount = goVST3ProgramCount(bridge_);
		setString(info.name, "Programs");
		return info.programCount > 0 ? kResultOk : kInvalidArgument;
	}

	tresult PLUGIN_API getProgramName(ProgramListID listId, int32 programIndex,
	                                  String128 name) override
	{
		if (listId != 0 || !ensureBridge())
			return kInvalidArgument;
		char buffer[256] = {};
		if (!goVST3ProgramName(bridge_, programIndex, buffer, sizeof(buffer)))
			return kInvalidArgument;
		setString(name, buffer);
		return kResultOk;
	}

	tresult PLUGIN_API getProgramInfo(ProgramListID, int32, Vst::CString, String128) override
	{
		return kNotImplemented;
	}

	tresult PLUGIN_API hasProgramPitchNames(ProgramListID, int32) override { return kResultFalse; }

	tresult PLUGIN_API getProgramPitchName(ProgramListID, int32, int16, String128) override
	{
		return kNotImplemented;
	}

	UnitID PLUGIN_API getSelectedUnit() override { return 0; }

	tresult PLUGIN_API selectUnit(UnitID unitId) override
	{
		return unitId == 0 ? kResultOk : kResultFalse;
	}

	tresult PLUGIN_API getUnitByBus(MediaType, BusDirection, int32, int32,
	                                 UnitID& unitId) override
	{
		unitId = 0;
		return kResultOk;
	}

	tresult PLUGIN_API setUnitProgramData(int32 listOrUnitId, int32 programIndex,
	                                      IBStream*) override
	{
		if (listOrUnitId != 0 || programIndex < 0 || !ensureBridge())
			return kResultFalse;
		goVST3SetProgram(bridge_, programIndex);
		return kResultOk;
	}

	tresult PLUGIN_API connect(IConnectionPoint* other) override
	{
		if (other == nullptr)
			return kInvalidArgument;
		IPWCorePeer* peer = nullptr;
		if (other->queryInterface(kPeerUID, reinterpret_cast<void**>(&peer)) == kResultOk &&
		    peer != nullptr)
		{
			adoptBridge(peer->bridgeID());
			peer->release();
		}
		return kResultOk;
	}

	tresult PLUGIN_API disconnect(IConnectionPoint*) override { return kResultOk; }
	tresult PLUGIN_API notify(IMessage*) override { return kNotImplemented; }

	uint64_t PLUGIN_API bridgeID() override { return bridge_; }

	void flushEdits()
	{
		// Only one thread drains and delivers at a time. If the outer handler
		// or the view timer re-enters, the second call returns and the queued
		// events stay in order for the next tick.
		bool idle = false;
		if (!delivering_.compare_exchange_strong(idle, true))
			return;
		struct DeliveryGuard
		{
			std::atomic<bool>& flag;
			~DeliveryGuard() { flag.store(false); }
		} guard{delivering_};

		// Copy the bridge and take a reference to the handler under the state
		// mutex. The handler is called with editMutex_ released: it may
		// re-enter the wrapper or the view timer, and it must not block the
		// other flush caller behind a non-recursive mutex.
		uint64_t bridge = 0;
		IComponentHandler* handler = nullptr;
		{
			std::lock_guard<std::mutex> lock(stateMutex_);
			bridge = bridge_;
			handler = handler_;
			if (handler != nullptr)
				handler->addRef();
		}
		if (bridge == 0 || handler == nullptr)
		{
			if (handler != nullptr)
				handler->release();
			return;
		}

		struct ControlEdit
		{
			int32 kind;
			uint32 param;
		};
		std::vector<ControlEdit> edits;
		{
			std::lock_guard<std::mutex> lock(editMutex_);
			int32 kind = 0;
			uint32 param = 0;
			float value = 0;
			while (goVST3TakeControlEvent(bridge, &kind, &param, &value))
				edits.push_back({kind, param});
		}
		for (const auto& edit : edits)
		{
			switch (edit.kind)
			{
			case 2:
				handler->beginEdit(static_cast<ParamID>(edit.param));
				break;
			case 3:
				handler->endEdit(static_cast<ParamID>(edit.param));
				break;
			case 4:
				handler->restartComponent(kParamValuesChanged);
				break;
			default:
				break;
			}
		}
		handler->release();
	}

private:
	int32 programCount()
	{
		if (!ensureBridge())
			return 0;
		const int32 count = goVST3ProgramCount(bridge_);
		return count > 0 ? count : 0;
	}

	void adoptBridge(uint64_t id)
	{
		if (id == 0)
			return;
		{
			std::lock_guard<std::mutex> lock(stateMutex_);
			if (id == bridge_)
				return;
		}
		if (!goVST3RetainBridge(id))
			return;
		uint64_t previous = 0;
		{
			std::lock_guard<std::mutex> lock(stateMutex_);
			previous = bridge_;
			if (previous != 0)
				unregisterController(previous, this);
			bridge_ = id;
			registerController(bridge_, this);
		}
		if (previous != 0)
			goVST3ReleaseBridge(previous);
		goVST3Initialize(id);
	}

	uint64_t bridge_ = 0;
	IComponentHandler* handler_ = nullptr;
	/* Serializes the View timer and the Go main-thread service, which can
	 * both call flushEdits. */
	std::mutex editMutex_;
	/* Guards bridge_ and handler_. flushEdits copies both under this mutex and
	 * takes its own handler reference before releasing it. */
	mutable std::mutex stateMutex_;
	/* delivering_ keeps the View timer and the service goroutine from draining
	 * and delivering the same queue concurrently, which would break FIFO. */
	std::atomic<bool> delivering_{false};
};

static bool removeControllerIfLast(uint64_t id, Controller* controller)
{
	if (id == 0 || controller == nullptr)
		return false;
	std::lock_guard<std::mutex> lock(g_controllerMutex);
	if (controller->refCount() != 1)
		return false;
	auto it = g_controllers.find(id);
	if (it != g_controllers.end() && it->second == controller)
	{
		g_controllers.erase(it);
		return true;
	}
	return false;
}

class View final : public IPlugView, public Linux::ITimerHandler, public RefCounted
{
public:
	explicit View(Controller* controller) : controller_(controller) {}

	~View() override
	{
		stopTimer();
		if (attached_ && controller_ != nullptr)
			goVST3CloseEditor(controller_->bridgeID());
	}

	tresult PLUGIN_API queryInterface(const TUID iid, void** obj) override
	{
		if (obj == nullptr)
			return kInvalidArgument;
		if (sameIID(iid, FUnknown_iid) || sameIID(iid, IPlugView_iid))
		{
			*obj = static_cast<IPlugView*>(this);
			addRef();
			return kResultOk;
		}
		if (sameIID(iid, Linux::ITimerHandler_iid))
		{
			*obj = static_cast<Linux::ITimerHandler*>(this);
			addRef();
			return kResultOk;
		}
		*obj = nullptr;
		return kNoInterface;
	}

	uint32 PLUGIN_API addRef() override { return RefCounted::addRef(); }
	uint32 PLUGIN_API release() override { return RefCounted::release(); }

	tresult PLUGIN_API isPlatformTypeSupported(FIDString type) override
	{
		return type != nullptr && std::strcmp(type, kPlatformTypeX11EmbedWindowID) == 0
		           ? kResultOk
		           : kResultFalse;
	}

	tresult PLUGIN_API attached(void* parent, FIDString type) override
	{
		if (isPlatformTypeSupported(type) != kResultOk || parent == nullptr ||
		    controller_ == nullptr)
			return kResultFalse;
		if (!controller_->ensureBridge())
			return kResultFalse;
		if (!goVST3OpenEditor(controller_->bridgeID(),
		                      reinterpret_cast<uintptr_t>(parent)))
			return kResultFalse;
		attached_ = true;
		startTimer();
		return kResultOk;
	}

	tresult PLUGIN_API removed() override
	{
		stopTimer();
		if (attached_ && controller_ != nullptr)
			goVST3CloseEditor(controller_->bridgeID());
		attached_ = false;
		frame_ = nullptr;
		return kResultOk;
	}

	tresult PLUGIN_API onWheel(float) override { return kResultFalse; }
	tresult PLUGIN_API onKeyDown(char16, int16, int16) override { return kResultFalse; }
	tresult PLUGIN_API onKeyUp(char16, int16, int16) override { return kResultFalse; }

	tresult PLUGIN_API getSize(ViewRect* size) override
	{
		if (size == nullptr)
			return kInvalidArgument;
		int32 width = 320;
		int32 height = 240;
		if (controller_ != nullptr && controller_->bridgeID() != 0)
			goVST3EditorSize(controller_->bridgeID(), &width, &height);
		width_ = width;
		height_ = height;
		size->left = 0;
		size->top = 0;
		size->right = width;
		size->bottom = height;
		return kResultOk;
	}

	tresult PLUGIN_API onSize(ViewRect* newSize) override
	{
		if (newSize == nullptr || controller_ == nullptr)
			return kInvalidArgument;
		const int32 width = newSize->right - newSize->left;
		const int32 height = newSize->bottom - newSize->top;
		if (width <= 0 || height <= 0)
			return kInvalidArgument;
		if (!goVST3SetEditorSize(controller_->bridgeID(), width, height))
			return kResultFalse;
		width_ = width;
		height_ = height;
		return kResultOk;
	}

	tresult PLUGIN_API onFocus(TBool) override { return kResultOk; }

	tresult PLUGIN_API setFrame(IPlugFrame* frame) override
	{
		frame_ = frame;
		if (attached_)
		{
			if (!timerRegistered_ && timerThread_.joinable() && frame_ != nullptr)
			{
				// A host may attach first and set the frame afterwards.
				// Stop the fallback thread and try the real host timer.
				stopThread_ = true;
				timerThread_.join();
			}
			startTimer();
		}
		return kResultOk;
	}

	tresult PLUGIN_API canResize() override
	{
		if (controller_ == nullptr || controller_->bridgeID() == 0)
			return kResultFalse;
		return goVST3EditorCanResize(controller_->bridgeID()) ? kResultTrue : kResultFalse;
	}

	tresult PLUGIN_API checkSizeConstraint(ViewRect* rect) override
	{
		if (rect == nullptr || controller_ == nullptr)
			return kInvalidArgument;
		int32 width = rect->right - rect->left;
		int32 height = rect->bottom - rect->top;
		if (!goVST3CheckEditorSize(controller_->bridgeID(), &width, &height))
			return kResultFalse;
		rect->left = 0;
		rect->top = 0;
		rect->right = width;
		rect->bottom = height;
		return kResultOk;
	}

	void PLUGIN_API onTimer() override { tick(); }

private:
	void startTimer()
	{
		if (timerRegistered_ || timerThread_.joinable())
			return;
		if (frame_ == nullptr)
		{
			// Some hosts attach the view before setting IPlugFrame. Waiting
			// for setFrame() avoids starting a GUI thread that would call
			// CLAP/JUCE main-thread callbacks from the wrong thread.
			debugLog("editor attached before setFrame; waiting for a host timer");
			return;
		}
		Linux::IRunLoop* runLoop = nullptr;
		if (frame_->queryInterface(Linux::IRunLoop_iid,
		                           reinterpret_cast<void**>(&runLoop)) == kResultOk &&
		    runLoop != nullptr)
		{
			if (runLoop->registerTimer(this, 16) == kResultOk)
			{
				runLoop_ = runLoop;
				timerRegistered_ = true;
				debugLog("registered editor timer with the host IRunLoop");
				return;
			}
			runLoop->release();
			debugLog("host IRunLoop rejected the editor timer");
		}
		else
		{
			debugLog("host does not provide a Linux IRunLoop");
		}
		if (!idleThreadEnabled())
		{
			debugLog("editor idle disabled; set PLUGWITH_VST3_IDLE_THREAD=1 to use a fallback thread");
			return;
		}
		debugLog("starting fallback editor idle thread");
		stopThread_ = false;
		timerThread_ = std::thread([this] {
			while (!stopThread_)
			{
				std::this_thread::sleep_for(std::chrono::milliseconds(16));
				if (!stopThread_ && attached_)
					tick();
			}
		});
	}

	void stopTimer()
	{
		if (timerRegistered_ && runLoop_ != nullptr)
		{
			runLoop_->unregisterTimer(this);
			runLoop_->release();
			runLoop_ = nullptr;
			timerRegistered_ = false;
		}
		if (timerThread_.joinable())
		{
			stopThread_ = true;
			timerThread_.join();
		}
	}

	void tick()
	{
		if (!attached_ || controller_ == nullptr || controller_->bridgeID() == 0)
			return;
		const uint64_t bridge = controller_->bridgeID();
		goVST3EditorIdle(bridge);
		controller_->flushEdits();
		int32 width = 0;
		int32 height = 0;
		while (goVST3TakeEditorResize(bridge, &width, &height))
		{
			if (width == width_ && height == height_)
				continue;
			width_ = width;
			height_ = height;
			if (frame_ != nullptr)
			{
				ViewRect rect = {0, 0, width, height};
				frame_->resizeView(this, &rect);
			}
			else
			{
				goVST3SetEditorSize(bridge, width, height);
			}
		}
	}

	Controller* controller_ = nullptr;
	IPlugFrame* frame_ = nullptr;
	int32 width_ = 0;
	int32 height_ = 0;
	Linux::IRunLoop* runLoop_ = nullptr;
	bool attached_ = false;
	bool timerRegistered_ = false;
	std::atomic<bool> stopThread_{false};
	std::thread timerThread_;
};

IPlugView* PLUGIN_API Controller::createView(FIDString)
{
	if (!ensureBridge() || !goVST3HasEditor(bridge_))
		return nullptr;
	return new View(this);
}

class Factory final : public IPluginFactory2, public RefCounted
{
public:
	tresult PLUGIN_API queryInterface(const TUID iid, void** obj) override
	{
		if (obj == nullptr)
			return kInvalidArgument;
		if (sameIID(iid, FUnknown_iid) || sameIID(iid, IPluginFactory_iid))
		{
			*obj = static_cast<IPluginFactory*>(this);
			addRef();
			return kResultOk;
		}
		if (sameIID(iid, IPluginFactory2_iid))
		{
			*obj = static_cast<IPluginFactory2*>(this);
			addRef();
			return kResultOk;
		}
		*obj = nullptr;
		return kNoInterface;
	}

	uint32 PLUGIN_API addRef() override { return RefCounted::addRef(); }
	uint32 PLUGIN_API release() override { return RefCounted::release(); }

	tresult PLUGIN_API getFactoryInfo(PFactoryInfo* info) override
	{
		if (info == nullptr)
			return kInvalidArgument;
		*info = PFactoryInfo(descriptionVendor().c_str(),
		                     "https://github.com/nyarla/plugwith", "pi@nyarla.jp",
		                     PFactoryInfo::kUnicode |
		                         PFactoryInfo::kComponentNonDiscardable);
		return kResultOk;
	}

	int32 PLUGIN_API countClasses() override { return 2; }

	tresult PLUGIN_API getClassInfo(int32 index, PClassInfo* info) override
	{
		if (info == nullptr)
			return kInvalidArgument;
		std::memset(info, 0, sizeof(*info));
		const std::string name = descriptionName();
		if (index == 0)
		{
			std::memcpy(info->cid, pluginUIDs().processor, sizeof(TUID));
			info->cardinality = PClassInfo::kManyInstances;
			std::strncpy(info->category, kVstAudioEffectClass, sizeof(info->category) - 1);
			copyTo(info->name, sizeof(info->name), name);
			return kResultOk;
		}
		if (index == 1)
		{
			std::memcpy(info->cid, pluginUIDs().controller, sizeof(TUID));
			info->cardinality = PClassInfo::kManyInstances;
			std::strncpy(info->category, kVstComponentControllerClass,
			             sizeof(info->category) - 1);
			copyTo(info->name, sizeof(info->name), name + " Controller");
			return kResultOk;
		}
		return kInvalidArgument;
	}

	tresult PLUGIN_API getClassInfo2(int32 index, PClassInfo2* info) override
	{
		if (info == nullptr)
			return kInvalidArgument;
		std::memset(info, 0, sizeof(*info));
		const std::string name = descriptionName();
		const std::string vendor = descriptionVendor();
		const std::string version = descriptionVersion();
		if (index == 0)
		{
			std::memcpy(info->cid, pluginUIDs().processor, sizeof(TUID));
			info->cardinality = PClassInfo::kManyInstances;
			std::strncpy(info->category, kVstAudioEffectClass, sizeof(info->category) - 1);
			copyTo(info->name, sizeof(info->name), name);
			info->classFlags = 0;
			copyTo(info->subCategories, sizeof(info->subCategories),
			       pluginDescription().is_instrument ? "Instrument" : "Fx");
			copyTo(info->vendor, sizeof(info->vendor), vendor);
			copyTo(info->version, sizeof(info->version), version);
			copyTo(info->sdkVersion, sizeof(info->sdkVersion), kVstVersionString);
			return kResultOk;
		}
		if (index == 1)
		{
			std::memcpy(info->cid, pluginUIDs().controller, sizeof(TUID));
			info->cardinality = PClassInfo::kManyInstances;
			std::strncpy(info->category, kVstComponentControllerClass,
			             sizeof(info->category) - 1);
			copyTo(info->name, sizeof(info->name), name + " Controller");
			copyTo(info->subCategories, sizeof(info->subCategories), "");
			copyTo(info->vendor, sizeof(info->vendor), vendor);
			copyTo(info->version, sizeof(info->version), version);
			copyTo(info->sdkVersion, sizeof(info->sdkVersion), kVstVersionString);
			return kResultOk;
		}
		return kInvalidArgument;
	}

	tresult PLUGIN_API createInstance(FIDString cid, FIDString iid, void** obj) override
	{
		if (obj == nullptr)
			return kInvalidArgument;
		*obj = nullptr;
		if (sameClassID(cid, pluginUIDs().processor) &&
		    (sameIID(iid, FUnknown_iid) || sameIID(iid, IPluginBase_iid) ||
		     sameIID(iid, IComponent_iid) || sameIID(iid, IAudioProcessor_iid)))
		{
			auto* component = new Component();
			if (sameIID(iid, IAudioProcessor_iid))
				*obj = static_cast<IAudioProcessor*>(component);
			else
				*obj = static_cast<IComponent*>(component);
			return kResultOk;
		}
		if (sameClassID(cid, pluginUIDs().controller) &&
		    (sameIID(iid, FUnknown_iid) || sameIID(iid, IPluginBase_iid) ||
		     sameIID(iid, IEditController_iid) || sameIID(iid, IUnitInfo_iid) ||
		     sameIID(iid, IConnectionPoint_iid)))
		{
			auto* controller = new Controller();
			if (sameIID(iid, IUnitInfo_iid))
				*obj = static_cast<IUnitInfo*>(controller);
			else if (sameIID(iid, IConnectionPoint_iid))
				*obj = static_cast<IConnectionPoint*>(controller);
			else
				*obj = static_cast<IEditController*>(controller);
			return kResultOk;
		}
		return kNoInterface;
	}
};

Factory gFactory;

} // namespace

extern "C" {

SMTG_EXPORT_SYMBOL IPluginFactory* PLUGIN_API GetPluginFactory()
{
	gFactory.addRef();
	return static_cast<IPluginFactory*>(&gFactory);
}

SMTG_EXPORT_SYMBOL bool ModuleEntry(void*)
{
	return true;
}

SMTG_EXPORT_SYMBOL bool ModuleExit()
{
	return true;
}

void pw_vst3_link(void)
{
	(void)&gFactory;
}

int pw_vst3_self_path(char* out, uint32_t size)
{
	if (out == nullptr || size == 0)
		return 0;
	Dl_info info = {};
	if (dladdr(reinterpret_cast<void*>(&pw_vst3_self_path), &info) == 0 ||
	    info.dli_fname == nullptr)
	{
		out[0] = '\0';
		return 0;
	}
	std::snprintf(out, size, "%s", info.dli_fname);
	return 1;
}

void pw_vst3_flush_control_edits(uint64_t id)
{
	if (id == 0)
		return;
	Controller* controller = nullptr;
	{
		std::lock_guard<std::mutex> lock(g_controllerMutex);
		auto it = g_controllers.find(id);
		if (it != g_controllers.end())
		{
			controller = it->second;
			/* The outer host may destroy the controller from its own
			 * thread while the plugin main thread is flushing. Keep it
			 * alive for the duration of the call. */
			controller->addRef();
		}
	}
	if (controller == nullptr)
		return;
	controller->flushEdits();
	controller->release();
}

} // extern "C"
