// A minimal native VST3 plugin used by the lib/vst3 tests.
//
// It exposes one audio module class with a separate edit controller, two
// parameters and one program list. Processing copies audio from input to
// output and echoes input events to the event output bus. The edit controller
// exposes a minimal X11 IPlugView with a timer and an event handler so the
// fixture also exercises the editor and IRunLoop APIs.
//
// Build (Linux):
//   g++ -std=c++17 -shared -fPIC -I../include -o minimal.vst3 minimal.cpp

#include <algorithm>
#include <atomic>
#include <cstdio>
#include <cstdlib>
#include <cstring>

#include "pluginterfaces/base/funknown.h"
#include "pluginterfaces/base/ibstream.h"
#include "pluginterfaces/base/ipluginbase.h"
#include "pluginterfaces/gui/iplugview.h"
#include "pluginterfaces/gui/iplugviewcontentscalesupport.h"
#include "pluginterfaces/vst/ivstaudioprocessor.h"
#include "pluginterfaces/vst/ivstcomponent.h"
#include "pluginterfaces/vst/ivsteditcontroller.h"
#include "pluginterfaces/vst/ivstevents.h"
#include "pluginterfaces/vst/ivstparameterchanges.h"
#include "pluginterfaces/vst/ivsthostapplication.h"
#include "pluginterfaces/vst/ivstmidicontrollers.h"
#include "pluginterfaces/vst/ivstunits.h"

namespace {

using namespace Steinberg;
using namespace Steinberg::Vst;

const TUID kProcessorUID = INLINE_UID(0x11111111, 0x22223333, 0x44445555, 0x66667777);
const TUID kProcessor2UID = INLINE_UID(0x12345678, 0x9ABCDEF0, 0x0FEDCBA9, 0x87654321);
const TUID kControllerUID = INLINE_UID(0xAAAAAAAA, 0xBBBBCCCC, 0xDDDDEEEE, 0xFFFF0000);

#ifndef PW_VST3_FIXTURE_AUDIO_IN
#define PW_VST3_FIXTURE_AUDIO_IN 2
#endif
#ifndef PW_VST3_FIXTURE_AUDIO_OUT
#define PW_VST3_FIXTURE_AUDIO_OUT 2
#endif

#if defined(PW_VST3_FIXTURE_PROGRAM_CHANGE)
// The optional fifth parameter is the program change selector for the
// controller's program list. It has two steps and is associated with the
// root unit, matching the unit that references the list in getUnitInfo.
const int32 kFixtureParameterCount = 5;
#else
const int32 kFixtureParameterCount = 4;
#endif

bool sameIID(const TUID a, const TUID b)
{
	return FUnknownPrivate::iidEqual(a, b);
}

// envInt returns the integer value of an environment variable, or fallback
// when the variable is unset or empty. Tests use it to make one call change
// its answer between two host requests without rebuilding the fixture.
int32 envInt(const char* name, int32 fallback)
{
	const char* value = std::getenv(name);
	if (value == nullptr || value[0] == 0)
		return fallback;
	return static_cast<int32>(std::strtol(value, nullptr, 0));
}

// fixtureParameterCount allows tests to hide trailing parameters after a
// restartComponent request. The default remains kFixtureParameterCount.
int32 fixtureParameterCount(bool dropLast)
{
	int32 count = envInt("PW_VST3_FIXTURE_PARAM_COUNT", kFixtureParameterCount);
	if (count < 0)
		count = 0;
	if (count > kFixtureParameterCount)
		count = kFixtureParameterCount;
	if (dropLast && count > 0)
		count--;
	return count;
}

class RefCounted
{
public:
	uint32 addRef() { return ++refs_; }
	uint32 release()
	{
		const auto refs = --refs_;
		if (refs == 0)
			delete this;
		return refs;
	}

protected:
	virtual ~RefCounted() = default;

private:
	std::atomic<uint32> refs_{1};
};

void setString(String128 target, const char* value)
{
	std::memset(target, 0, sizeof(String128));
	for (size_t i = 0; value[i] != 0 && i < 127; i++)
		target[i] = static_cast<char16>(value[i]);
}

bool writeBytes(IBStream* stream, const void* data, int32 size)
{
	if (stream == nullptr || size < 0)
		return false;
	int32 written = 0;
	return stream->write(const_cast<void*>(data), size, &written) == kResultOk && written == size;
}

bool readBytes(IBStream* stream, void* data, int32 size)
{
	if (stream == nullptr || size < 0)
		return false;
	int32 read = 0;
	return stream->read(data, size, &read) == kResultOk && read == size;
}

class Component final : public IComponent, public IAudioProcessor, public RefCounted
{
public:
	tresult PLUGIN_API queryInterface(const TUID iid, void** obj) override
	{
		if (sameIID(iid, FUnknown_iid) || sameIID(iid, IComponent_iid))
		{
			*obj = static_cast<IComponent*>(this);
			addRef();
			return kResultOk;
		}
		if (sameIID(iid, IAudioProcessor_iid))
		{
			*obj = static_cast<IAudioProcessor*>(this);
			addRef();
			return kResultOk;
		}
		*obj = nullptr;
		return kNoInterface;
	}

	uint32 PLUGIN_API addRef() override { return RefCounted::addRef(); }
	uint32 PLUGIN_API release() override { return RefCounted::release(); }

	tresult PLUGIN_API initialize(FUnknown*) override { return kResultOk; }
	tresult PLUGIN_API terminate() override { return kResultOk; }

	tresult PLUGIN_API getControllerClassId(TUID classId) override
	{
#ifdef PW_VST3_FIXTURE_NO_CONTROLLER
		(void)classId;
		return kNotImplemented;
#else
		std::memcpy(classId, kControllerUID, sizeof(TUID));
		return kResultOk;
#endif
	}

	tresult PLUGIN_API setIoMode(IoMode) override { return kNotImplemented; }

	int32 PLUGIN_API getBusCount(MediaType type, BusDirection direction) override
	{
#ifdef PW_VST3_FIXTURE_MULTI_BUS
		if (type == kAudio)
			return direction == kInput ? 2 : 1;
		if (type == kEvent)
			return direction == kInput ? 2 : 1;
#else
		if (type == kAudio)
		{
			const int32 channels = direction == kInput ? PW_VST3_FIXTURE_AUDIO_IN
			                                            : PW_VST3_FIXTURE_AUDIO_OUT;
			return channels > 0 ? 1 : 0;
		}
		if (type == kEvent)
			return 1;
#endif
		return 0;
	}

	tresult PLUGIN_API getBusInfo(MediaType type, BusDirection direction, int32 index,
	                              BusInfo& bus) override
	{
#ifdef PW_VST3_FIXTURE_MULTI_BUS
		if (index < 0 || index > 1)
			return kInvalidArgument;
		std::memset(&bus, 0, sizeof(bus));
		bus.mediaType = type;
		bus.direction = direction;
		bus.busType = index == 0 ? kMain : kAux;
		if (type == kAudio)
		{
			bus.channelCount = index == 0 || direction == kOutput ? 2 : 1;
			setString(bus.name, index == 0 ? "Stereo" : "Mono Side");
			return kResultOk;
		}
		if (type == kEvent)
		{
			if (direction == kOutput && index == 1)
				return kInvalidArgument;
			bus.channelCount = index == 0 ? 1 : 1;
			setString(bus.name, index == 0 ? "MIDI" : "MIDI 2");
			return kResultOk;
		}
		return kInvalidArgument;
#else
		(void)direction;
		if (index != 0)
			return kInvalidArgument;
		std::memset(&bus, 0, sizeof(bus));
		bus.mediaType = type;
		bus.direction = direction;
		bus.busType = kMain;
		if (type == kAudio)
		{
			const int32 fallback = direction == kInput ? PW_VST3_FIXTURE_AUDIO_IN
			                                            : PW_VST3_FIXTURE_AUDIO_OUT;
			bus.channelCount = static_cast<int32>(envInt("PW_VST3_FIXTURE_IO_CHANNELS", fallback));
			setString(bus.name, bus.channelCount == 1 ? "Mono"
			                                          : (bus.channelCount == 2 ? "Stereo" : "Audio"));
			return kResultOk;
		}
		if (type == kEvent)
		{
			bus.channelCount = 1;
			setString(bus.name, "MIDI");
			return kResultOk;
		}
		return kInvalidArgument;
#endif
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
		if (state && std::getenv("PW_VST3_FIXTURE_FAIL_SETACTIVE") != nullptr)
			return kResultFalse;
		return kResultOk;
	}

	tresult PLUGIN_API setState(IBStream* stream) override
	{
		char magic[4] = {};
		if (!readBytes(stream, magic, 4) || std::memcmp(magic, "PWC1", 4) != 0)
			return kResultFalse;
		double gain = 0.0;
		int64 projectTime = 0;
		double tempo = 0.0;
		uint32 state = 0;
		if (!readBytes(stream, &gain, sizeof(gain)) ||
		    !readBytes(stream, &projectTime, sizeof(projectTime)) ||
		    !readBytes(stream, &tempo, sizeof(tempo)) ||
		    !readBytes(stream, &state, sizeof(state)))
			return kResultFalse;
		gain_ = gain;
		lastContext_.projectTimeSamples = projectTime;
		lastContext_.tempo = tempo;
		lastContext_.state = state;
		return kResultOk;
	}

	tresult PLUGIN_API getState(IBStream* stream) override
	{
		if (!writeBytes(stream, "PWC1", 4) ||
		    !writeBytes(stream, &gain_, sizeof(gain_)) ||
		    !writeBytes(stream, &lastContext_.projectTimeSamples,
		                sizeof(lastContext_.projectTimeSamples)) ||
		    !writeBytes(stream, &lastContext_.tempo, sizeof(lastContext_.tempo)) ||
		    !writeBytes(stream, &lastContext_.state, sizeof(lastContext_.state)))
			return kResultFalse;
		return kResultOk;
	}

	tresult PLUGIN_API setBusArrangements(SpeakerArrangement*, int32, SpeakerArrangement*, int32) override
	{
		return kResultFalse;
	}

	tresult PLUGIN_API getBusArrangement(BusDirection, int32, SpeakerArrangement&) override
	{
		return kNotImplemented;
	}

	tresult PLUGIN_API canProcessSampleSize(int32 symbolicSampleSize) override
	{
#ifdef PW_VST3_FIXTURE_FLOAT_ONLY
		return symbolicSampleSize == kSample32 ? kResultOk : kResultFalse;
#else
		return symbolicSampleSize == kSample32 || symbolicSampleSize == kSample64 ? kResultOk
		                                                                          : kResultFalse;
#endif
	}

	uint32 PLUGIN_API getLatencySamples() override
	{
		return static_cast<uint32>(envInt("PW_VST3_FIXTURE_LATENCY", 7));
	}
	tresult PLUGIN_API setupProcessing(ProcessSetup&) override
	{
		if (std::getenv("PW_VST3_FIXTURE_FAIL_SETUP") != nullptr)
			return kResultFalse;
		return kResultOk;
	}
	tresult PLUGIN_API setProcessing(TBool state) override
	{
		if (state && std::getenv("PW_VST3_FIXTURE_SETPROCESSING_NOTIMPLEMENTED") != nullptr)
			return kNotImplemented;
		return kResultOk;
	}

	tresult PLUGIN_API process(ProcessData& data) override
	{
		if (data.numSamples <= 0)
			return kResultOk;
		// DPF-based plugins assert when the host omits this list.
		if (data.outputParameterChanges == nullptr)
			return kResultFalse;

		if (data.processContext != nullptr)
			lastContext_ = *data.processContext;

		ParamValue gain = gain_;
		if (data.inputParameterChanges != nullptr)
		{
			const int32 queueCount = data.inputParameterChanges->getParameterCount();
			for (int32 i = 0; i < queueCount; i++)
			{
				IParamValueQueue* queue = data.inputParameterChanges->getParameterData(i);
				if (queue == nullptr || queue->getParameterId() != 0)
					continue;
				const int32 points = queue->getPointCount();
				for (int32 point = 0; point < points; point++)
				{
					int32 offset = 0;
					ParamValue value = 0.0;
					if (queue->getPoint(point, offset, value) == kResultOk)
						gain = value;
				}
			}
		}
		gain_ = gain;
#ifdef PW_VST3_FIXTURE_PARAM_STEP
		// Advance Gain on every process block and report the new normalized value
		// as an output parameter change. The sequence is 0.75 -> 0.25 -> 0.75 ...
		gain_ = gain_ >= 0.75 ? 0.25 : gain_ + 0.25;
		gain = gain_;
#endif

		if (data.symbolicSampleSize == kSample32)
		{
			for (int32 bus = 0; bus < data.numOutputs; bus++)
			{
				AudioBusBuffers& output = data.outputs[bus];
				for (int32 channel = 0; channel < output.numChannels; channel++)
				{
					float* dst = output.channelBuffers32[channel];
					if (bus < data.numInputs && channel < data.inputs[bus].numChannels)
					{
						const float* src = data.inputs[bus].channelBuffers32[channel];
						for (int32 frame = 0; frame < data.numSamples; frame++)
							dst[frame] = static_cast<float>(src[frame] * gain);
					}
					else
					{
#if PW_VST3_FIXTURE_AUDIO_IN == 0
						// No audio input: act as a deterministic generator scaled by Gain.
						for (int32 frame = 0; frame < data.numSamples; frame++)
							dst[frame] = static_cast<float>(0.25 * gain);
#else
						std::memset(dst, 0, sizeof(float) * data.numSamples);
#endif
					}
				}
			}
		}
		else
		{
			for (int32 bus = 0; bus < data.numOutputs; bus++)
			{
				AudioBusBuffers& output = data.outputs[bus];
				for (int32 channel = 0; channel < output.numChannels; channel++)
				{
					double* dst = output.channelBuffers64[channel];
					if (bus < data.numInputs && channel < data.inputs[bus].numChannels)
					{
						const double* src = data.inputs[bus].channelBuffers64[channel];
						for (int32 frame = 0; frame < data.numSamples; frame++)
							dst[frame] = src[frame] * gain;
					}
					else
					{
#if PW_VST3_FIXTURE_AUDIO_IN == 0
						for (int32 frame = 0; frame < data.numSamples; frame++)
							dst[frame] = 0.25 * gain;
#else
						std::memset(dst, 0, sizeof(double) * data.numSamples);
#endif
					}
				}
			}
		}

		if (data.outputParameterChanges != nullptr)
		{
			int32 queueIndex = 0;
			IParamValueQueue* queue = data.outputParameterChanges->addParameterData(0, queueIndex);
			if (queue != nullptr)
			{
				int32 pointIndex = 0;
				queue->addPoint(0, gain_, pointIndex);
			}
		}

		if (data.inputEvents != nullptr && data.outputEvents != nullptr)
		{
			for (int32 i = 0; i < data.inputEvents->getEventCount(); i++)
			{
				Event event = {};
				if (data.inputEvents->getEvent(i, event) == kResultOk)
					data.outputEvents->addEvent(event);
			}
		}
#ifdef PW_VST3_FIXTURE_MIDI_CC
		// IMidiMapping maps CC 7 on channel 0 to parameter ID 1. Echo the
		// resulting input parameter changes back out as MIDI CC 7 events.
		if (data.inputParameterChanges != nullptr && data.outputEvents != nullptr)
		{
			const int32 queueCount = data.inputParameterChanges->getParameterCount();
			for (int32 i = 0; i < queueCount; i++)
			{
				IParamValueQueue* queue = data.inputParameterChanges->getParameterData(i);
				if (queue == nullptr || queue->getParameterId() != 1)
					continue;
				const int32 points = queue->getPointCount();
				for (int32 point = 0; point < points; point++)
				{
					int32 offset = 0;
					ParamValue value = 0.0;
					if (queue->getPoint(point, offset, value) != kResultOk)
						continue;
					Event event = {};
					event.busIndex = 0;
					event.sampleOffset = offset;
					event.flags = Event::kIsLive;
					event.type = Event::kLegacyMIDICCOutEvent;
					event.midiCCOut.controlNumber = kCtrlVolume;
					event.midiCCOut.channel = 0;
					event.midiCCOut.value = static_cast<int8>(
						std::clamp<int>(static_cast<int>(value * 127.0 + 0.5), 0, 127));
					event.midiCCOut.value2 = 0;
					data.outputEvents->addEvent(event);
				}
			}
		}
#endif
		return kResultOk;
	}

	uint32 PLUGIN_API getTailSamples() override { return 0; }

	double gain() const { return gain_; }

private:
	double gain_ = 0.5;
	ProcessContext lastContext_{};
};

class TestEventHandler final : public Linux::IEventHandler, public RefCounted
{
public:
	tresult PLUGIN_API queryInterface(const TUID iid, void** obj) override
	{
		if (sameIID(iid, FUnknown_iid) || sameIID(iid, Linux::IEventHandler_iid))
		{
			*obj = static_cast<Linux::IEventHandler*>(this);
			addRef();
			return kResultOk;
		}
		*obj = nullptr;
		return kNoInterface;
	}
	uint32 PLUGIN_API addRef() override { return RefCounted::addRef(); }
	uint32 PLUGIN_API release() override { return RefCounted::release(); }
	void PLUGIN_API onFDIsSet(Linux::FileDescriptor) override {}
};

class TestTimerHandler final : public Linux::ITimerHandler, public RefCounted
{
public:
	tresult PLUGIN_API queryInterface(const TUID iid, void** obj) override
	{
		if (sameIID(iid, FUnknown_iid) || sameIID(iid, Linux::ITimerHandler_iid))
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
	void PLUGIN_API onTimer() override {}
};

class TestView final : public IPlugView, public IPlugViewContentScaleSupport, public RefCounted
{
public:
	tresult PLUGIN_API queryInterface(const TUID iid, void** obj) override
	{
		if (sameIID(iid, FUnknown_iid) || sameIID(iid, IPlugView_iid))
		{
			*obj = static_cast<IPlugView*>(this);
			addRef();
			return kResultOk;
		}
		if (sameIID(iid, IPlugViewContentScaleSupport_iid))
		{
			*obj = static_cast<IPlugViewContentScaleSupport*>(this);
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
		// Tests use this to model a controller that exists but cannot create
		// an X11 view (V3-01).
		if (std::getenv("PW_VST3_FIXTURE_NO_X11_VIEW") != nullptr)
			return kResultFalse;
		return type != nullptr && std::strcmp(type, kPlatformTypeX11EmbedWindowID) == 0
		           ? kResultOk
		           : kResultFalse;
	}

	tresult PLUGIN_API attached(void*, FIDString type) override
	{
		if (isPlatformTypeSupported(type) != kResultOk)
			return kResultFalse;
		attached_ = true;
		if (frame_ != nullptr)
		{
			ViewRect requested(0, 0, 400, 300);
			frame_->resizeView(this, &requested);
			Linux::IRunLoop* runLoop = nullptr;
			if (frame_->queryInterface(Linux::IRunLoop_iid,
			                           reinterpret_cast<void**>(&runLoop)) == kResultOk &&
			    runLoop != nullptr)
			{
				runLoop->registerEventHandler(&eventHandler_, 7);
				runLoop->registerEventHandler(&eventHandler2_, 8);
				runLoop->registerTimer(&timerHandler_, 25);
				runLoop->release();
				runLoopRegistered_ = true;
			}
		}
		return kResultOk;
	}

	tresult PLUGIN_API removed() override
	{
		attached_ = false;
		if (runLoopRegistered_ && frame_ != nullptr)
		{
			Linux::IRunLoop* runLoop = nullptr;
			if (frame_->queryInterface(Linux::IRunLoop_iid,
			                           reinterpret_cast<void**>(&runLoop)) == kResultOk &&
			    runLoop != nullptr)
			{
				runLoop->unregisterEventHandler(&eventHandler_);
				runLoop->unregisterEventHandler(&eventHandler2_);
				runLoop->unregisterTimer(&timerHandler_);
				runLoop->release();
			}
			runLoopRegistered_ = false;
		}
		return kResultOk;
	}

	tresult PLUGIN_API onWheel(float) override { return kResultFalse; }
	tresult PLUGIN_API onKeyDown(char16, int16, int16) override { return kResultFalse; }
	tresult PLUGIN_API onKeyUp(char16, int16, int16) override { return kResultFalse; }

	tresult PLUGIN_API getSize(ViewRect* size) override
	{
		if (size == nullptr)
			return kInvalidArgument;
		*size = size_;
		return kResultOk;
	}

	tresult PLUGIN_API onSize(ViewRect* newSize) override
	{
		if (newSize == nullptr)
			return kInvalidArgument;
		size_ = *newSize;
		return kResultOk;
	}

	tresult PLUGIN_API onFocus(TBool) override { return kResultOk; }

	tresult PLUGIN_API setFrame(IPlugFrame* frame) override
	{
		frame_ = frame;
		return kResultOk;
	}

	tresult PLUGIN_API canResize() override { return kResultTrue; }

	tresult PLUGIN_API checkSizeConstraint(ViewRect* rect) override
	{
		if (rect == nullptr)
			return kInvalidArgument;
		const int32 width = std::max<int32>(100, std::min<int32>(2000, rect->right - rect->left));
		const int32 height = std::max<int32>(80, std::min<int32>(2000, rect->bottom - rect->top));
		rect->left = 0;
		rect->top = 0;
		rect->right = width;
		rect->bottom = height;
		return kResultOk;
	}

	tresult PLUGIN_API setContentScaleFactor(ScaleFactor factor) override
	{
		scale_ = factor;
		return kResultOk;
	}

	bool attached() const { return attached_; }
	float scale() const { return scale_; }

private:
	IPlugFrame* frame_ = nullptr;
	ViewRect size_{0, 0, 320, 240};
	float scale_ = 1.0f;
	bool attached_ = false;
	bool runLoopRegistered_ = false;
	TestEventHandler eventHandler_;
	TestEventHandler eventHandler2_;
	TestTimerHandler timerHandler_;
};

#ifdef PW_VST3_FIXTURE_MIDI_CC
class Controller final : public IEditController, public IUnitInfo, public IMidiMapping, public RefCounted
#else
class Controller final : public IEditController, public IUnitInfo, public RefCounted
#endif
{
public:
	tresult PLUGIN_API queryInterface(const TUID iid, void** obj) override
	{
		if (sameIID(iid, FUnknown_iid) || sameIID(iid, IEditController_iid))
		{
			*obj = static_cast<IEditController*>(this);
			addRef();
			return kResultOk;
		}
		if (sameIID(iid, IUnitInfo_iid))
		{
			*obj = static_cast<IUnitInfo*>(this);
			addRef();
			return kResultOk;
		}
#ifdef PW_VST3_FIXTURE_MIDI_CC
		if (sameIID(iid, IMidiMapping_iid))
		{
			*obj = static_cast<IMidiMapping*>(this);
			addRef();
			return kResultOk;
		}
#endif
		*obj = nullptr;
		return kNoInterface;
	}

	uint32 PLUGIN_API addRef() override { return RefCounted::addRef(); }
	uint32 PLUGIN_API release() override { return RefCounted::release(); }

	tresult PLUGIN_API initialize(FUnknown*) override { return kResultOk; }
	tresult PLUGIN_API terminate() override { return kResultOk; }

	tresult PLUGIN_API setComponentState(IBStream* stream) override
	{
		char magic[4] = {};
		if (!readBytes(stream, magic, 4) || std::memcmp(magic, "PWC1", 4) != 0)
			return kResultFalse;
		double gain = 0.0;
		int64 projectTime = 0;
		double tempo = 0.0;
		uint32 state = 0;
		if (!readBytes(stream, &gain, sizeof(gain)) ||
		    !readBytes(stream, &projectTime, sizeof(projectTime)) ||
		    !readBytes(stream, &tempo, sizeof(tempo)) ||
		    !readBytes(stream, &state, sizeof(state)))
			return kResultFalse;
		values_[0] = gain;
		return kResultOk;
	}

	tresult PLUGIN_API setState(IBStream* stream) override
	{
		char magic[4] = {};
		if (!readBytes(stream, magic, 4) || std::memcmp(magic, "PWS1", 4) != 0)
			return kResultFalse;
		return readBytes(stream, values_, sizeof(values_)) ? kResultOk : kResultFalse;
	}

	tresult PLUGIN_API getState(IBStream* stream) override
	{
		if (!writeBytes(stream, "PWS1", 4) ||
		    !writeBytes(stream, values_, sizeof(values_)))
			return kResultFalse;
		return kResultOk;
	}

	int32 PLUGIN_API getParameterCount() override { return fixtureParameterCount(drop_last_param_); }

	tresult PLUGIN_API getParameterInfo(int32 index, ParameterInfo& info) override
	{
		std::memset(&info, 0, sizeof(info));
		if (index < 0 || index >= fixtureParameterCount(drop_last_param_))
			return kInvalidArgument;
		if (index == 0)
		{
			info.id = 0;
			setString(info.title, "Gain");
			setString(info.shortTitle, "G");
			setString(info.units, "dB");
			info.stepCount = 100;
			info.defaultNormalizedValue = 0.5;
			info.flags = ParameterInfo::kCanAutomate;
#ifdef PW_VST3_FIXTURE_LONG_NAMES
			// One ASCII byte followed by 119 copies of U+30B2 gives 358
			// UTF-8 bytes. The bridge's 256-byte name buffer cuts at byte
			// 255, which is inside a three-byte sequence, so copyText must
			// rewind to the rune boundary at byte 253.
			info.title[0] = 'a';
			for (int i = 1; i <= 119; i++)
				info.title[i] = static_cast<char16>(0x30B2);
			info.title[120] = 0;
			// A surrogate pair exercises the UTF-16 decoder.
			info.shortTitle[0] = 'x';
			info.shortTitle[1] = static_cast<char16>(0xD83D);
			info.shortTitle[2] = static_cast<char16>(0xDE00);
			info.shortTitle[3] = 'y';
			info.shortTitle[4] = 0;
#endif
			return kResultOk;
		}
		if (index == 1)
		{
			info.id = 1;
			setString(info.title, "Mode");
			setString(info.shortTitle, "Mode");
			info.stepCount = 1;
			info.defaultNormalizedValue = 1.0;
			info.flags = ParameterInfo::kIsList;
			return kResultOk;
		}
		if (index == 2)
		{
			info.id = 2;
			const char* title = std::getenv("PW_VST3_FIXTURE_PARAM_TITLE");
			setString(info.title, title != nullptr && title[0] != 0 ? title : "Trigger");
			setString(info.shortTitle, "Trig");
			info.stepCount = 1;
			info.defaultNormalizedValue = 0.0;
			info.flags = ParameterInfo::kCanAutomate;
			return kResultOk;
		}
		if (index == 3)
		{
			info.id = 3;
			setString(info.title, "Read Only");
			setString(info.shortTitle, "RO");
			info.defaultNormalizedValue = 0.5;
			info.flags = ParameterInfo::kIsReadOnly;
			return kResultOk;
		}
#if defined(PW_VST3_FIXTURE_PROGRAM_CHANGE)
		if (index == 4)
		{
			info.id = 4;
			setString(info.title, "Program");
			setString(info.shortTitle, "Program");
			info.stepCount = 1;
			info.defaultNormalizedValue = 0.0;
			info.flags = ParameterInfo::kCanAutomate | ParameterInfo::kIsProgramChange;
			return kResultOk;
		}
#endif
		return kInvalidArgument;
	}

	tresult PLUGIN_API getParamStringByValue(ParamID id, ParamValue value, String128 string) override
	{
		if (id == 0)
		{
			char text[32];
			std::snprintf(text, sizeof(text), "%+.2f", value * 100.0);
			setString(string, text);
			return kResultOk;
		}
		if (id == 1)
		{
			setString(string, value >= 0.5 ? "B" : "A");
			return kResultOk;
		}
		if (id == 2)
		{
			setString(string, value >= 0.5 ? "On" : "Off");
			return kResultOk;
		}
		if (id == 3)
		{
			setString(string, "locked");
			return kResultOk;
		}
#if defined(PW_VST3_FIXTURE_PROGRAM_CHANGE)
		if (id == 4)
		{
			setString(string, value >= 0.5 ? "Loud" : "Init");
			return kResultOk;
		}
#endif
		return kInvalidArgument;
	}

	tresult PLUGIN_API getParamValueByString(ParamID, TChar*, ParamValue&) override
	{
		return kNotImplemented;
	}

	ParamValue PLUGIN_API normalizedParamToPlain(ParamID id, ParamValue value) override
	{
		return id == 0 ? value * 100.0 : value;
	}

	ParamValue PLUGIN_API plainParamToNormalized(ParamID id, ParamValue value) override
	{
		return id == 0 ? value / 100.0 : value;
	}

	ParamValue PLUGIN_API getParamNormalized(ParamID id) override
	{
		if (id >= static_cast<ParamID>(fixtureParameterCount(drop_last_param_)))
			return 0.0;
		return values_[id];
	}

	tresult PLUGIN_API setParamNormalized(ParamID id, ParamValue value) override
	{
		if (id >= static_cast<ParamID>(fixtureParameterCount(drop_last_param_)))
			return kInvalidArgument;
		values_[id] = std::max(0.0, std::min(1.0, value));
		if (id == 2 && value >= 0.5 && handler_ != nullptr)
		{
			if (std::getenv("PW_VST3_FIXTURE_DROP_LAST_ON_TRIGGER") != nullptr)
				drop_last_param_ = true;
			handler_->performEdit(0, 0.25);
			handler_->restartComponent(envInt("PW_VST3_FIXTURE_RESTART_FLAGS", kParamValuesChanged));
		}
		if (std::getenv("PW_VST3_FIXTURE_PARAM_FALSE") != nullptr)
			return kResultFalse;
		return kResultOk;
	}

	tresult PLUGIN_API setComponentHandler(IComponentHandler* handler) override
	{
		handler_ = handler;
		return kResultOk;
	}

	IPlugView* PLUGIN_API createView(FIDString) override { return new TestView; }

	int32 PLUGIN_API getUnitCount() override { return 1; }

	tresult PLUGIN_API getUnitInfo(int32 index, UnitInfo& info) override
	{
		if (index != 0)
			return kInvalidArgument;
		std::memset(&info, 0, sizeof(info));
		info.id = 0;
		info.parentUnitId = kNoParentUnitId;
		info.programListId = 0;
		setString(info.name, "Root");
		return kResultOk;
	}

	int32 PLUGIN_API getProgramListCount() override { return 1; }

	tresult PLUGIN_API getProgramListInfo(int32 index, ProgramListInfo& info) override
	{
		if (index != 0)
			return kInvalidArgument;
		std::memset(&info, 0, sizeof(info));
		info.id = 0;
#if defined(PW_VST3_FIXTURE_EMPTY_PROGRAM_LIST)
		info.programCount = 0;
#else
		info.programCount = 2;
#endif
		setString(info.name, "Programs");
		return kResultOk;
	}

	tresult PLUGIN_API getProgramName(ProgramListID listId, int32 programIndex,
	                                  String128 name) override
	{
		if (listId != 0)
			return kInvalidArgument;
		if (programIndex == 0)
			setString(name, "Init");
		else if (programIndex == 1)
			setString(name, "Loud");
		else
			return kInvalidArgument;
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
	tresult PLUGIN_API selectUnit(UnitID) override { return kResultOk; }
	tresult PLUGIN_API getUnitByBus(MediaType, BusDirection, int32, int32, UnitID& unitId) override
	{
		unitId = 0;
		return kResultOk;
	}
	tresult PLUGIN_API setUnitProgramData(int32, int32, IBStream*) override
	{
		return kNotImplemented;
	}

#ifdef PW_VST3_FIXTURE_MIDI_CC
	tresult PLUGIN_API getMidiControllerAssignment(int32 busIndex, int16 channel,
	                                               CtrlNumber midiControllerNumber,
	                                               ParamID& id) override
	{
		if (busIndex == 0 && channel == 0 && midiControllerNumber == kCtrlVolume)
		{
			id = 1;
			return kResultOk;
		}
		return kResultFalse;
	}
#endif

private:
	// The macro-enabled fifth element is value-initialized to zero.
	double values_[kFixtureParameterCount] = {0.5, 1.0, 0.0, 0.5};
	IComponentHandler* handler_ = nullptr;
	bool drop_last_param_ = false;
};

class Factory final : public IPluginFactory2, public RefCounted
{
public:
	tresult PLUGIN_API queryInterface(const TUID iid, void** obj) override
	{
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
		*info = PFactoryInfo("nyarla", "https://example.com/plugwith", "pi@nyarla.jp",
		                     PFactoryInfo::kUnicode);
		return kResultOk;
	}

	int32 PLUGIN_API countClasses() override
	{
#if defined(PW_VST3_FIXTURE_NO_CONTROLLER) && !defined(PW_VST3_MULTI_CLASS)
		return 1;
#elif defined(PW_VST3_MULTI_CLASS)
		return 3;
#else
		return 2;
#endif
	}

	tresult PLUGIN_API getClassInfo(int32 index, PClassInfo* info) override
	{
		std::memset(info, 0, sizeof(*info));
		if (index == 0)
		{
			std::memcpy(info->cid, kProcessorUID, sizeof(TUID));
			info->cardinality = PClassInfo::kManyInstances;
			std::strcpy(info->category, kVstAudioEffectClass);
			std::strcpy(info->name, "Gain");
			return kResultOk;
		}
		if (index == 1)
		{
			std::memcpy(info->cid, kControllerUID, sizeof(TUID));
			info->cardinality = PClassInfo::kManyInstances;
			std::strcpy(info->category, kVstComponentControllerClass);
			std::strcpy(info->name, "Gain Controller");
			return kResultOk;
		}
#ifdef PW_VST3_MULTI_CLASS
		if (index == 2)
		{
			std::memcpy(info->cid, kProcessor2UID, sizeof(TUID));
			info->cardinality = PClassInfo::kManyInstances;
			std::strcpy(info->category, kVstAudioEffectClass);
			std::strcpy(info->name, "Gain Clone");
			return kResultOk;
		}
#endif
		return kInvalidArgument;
	}

	tresult PLUGIN_API getClassInfo2(int32 index, PClassInfo2* info) override
	{
		std::memset(info, 0, sizeof(*info));
		if (index == 0)
		{
			std::memcpy(info->cid, kProcessorUID, sizeof(TUID));
			info->cardinality = PClassInfo::kManyInstances;
			std::strcpy(info->category, kVstAudioEffectClass);
			std::strcpy(info->name, "Gain");
			info->classFlags = kDistributable;
			std::strcpy(info->subCategories, "Fx|Analyzer");
			std::strcpy(info->vendor, "nyarla");
			std::strcpy(info->version, "1.2.3");
			std::strcpy(info->sdkVersion, kVstVersionString);
			return kResultOk;
		}
		if (index == 1)
		{
			std::memcpy(info->cid, kControllerUID, sizeof(TUID));
			info->cardinality = PClassInfo::kManyInstances;
			std::strcpy(info->category, kVstComponentControllerClass);
			std::strcpy(info->name, "Gain Controller");
			std::strcpy(info->vendor, "nyarla");
			std::strcpy(info->version, "1.2.3");
			std::strcpy(info->sdkVersion, kVstVersionString);
			return kResultOk;
		}
#ifdef PW_VST3_MULTI_CLASS
		if (index == 2)
		{
			std::memcpy(info->cid, kProcessor2UID, sizeof(TUID));
			info->cardinality = PClassInfo::kManyInstances;
			std::strcpy(info->category, kVstAudioEffectClass);
			std::strcpy(info->name, "Gain Clone");
			info->classFlags = kSimpleModeSupported;
			std::strcpy(info->subCategories, "Fx");
			std::strcpy(info->vendor, "nyarla");
			std::strcpy(info->version, "2.0.0");
			std::strcpy(info->sdkVersion, kVstVersionString);
			return kResultOk;
		}
#endif
		return kInvalidArgument;
	}

	tresult PLUGIN_API createInstance(FIDString cid, FIDString iid, void** obj) override
	{
		*obj = nullptr;
#ifdef PW_VST3_MULTI_CLASS
		if (sameIID(cid, kProcessor2UID) && (sameIID(iid, FUnknown_iid) ||
		                                    sameIID(iid, IComponent_iid) ||
		                                    sameIID(iid, IAudioProcessor_iid)))
		{
#ifdef PW_VST3_FIXTURE_FAIL_SECOND_CLASS
			return kNoInterface;
#else
			*obj = static_cast<IComponent*>(new Component);
			return kResultOk;
#endif
		}
#endif
		if (sameIID(cid, kProcessorUID) && (sameIID(iid, FUnknown_iid) ||
		                                    sameIID(iid, IComponent_iid) ||
		                                    sameIID(iid, IAudioProcessor_iid)))
		{
			*obj = static_cast<IComponent*>(new Component);
			return kResultOk;
		}
		if (sameIID(cid, kControllerUID) && (sameIID(iid, FUnknown_iid) ||
		                                     sameIID(iid, IEditController_iid) ||
		                                     sameIID(iid, IUnitInfo_iid)))
		{
			*obj = static_cast<IEditController*>(new Controller);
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

} // extern "C"
