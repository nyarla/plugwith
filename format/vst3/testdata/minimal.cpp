// A minimal native VST3 plugin used by the format/vst3 tests.
//
// It exposes one audio module class with a separate edit controller, two
// parameters and one program list. Processing copies audio from input to
// output and echoes input events to the event output bus. The edit controller
// exposes a minimal X11 IPlugView with a timer and an event handler so the
// fixture also exercises the editor and IRunLoop APIs.
//
// Build (Linux):
//   g++ -std=c++17 -shared -fPIC -I../../../lib/vst3/include -o minimal.vst3 minimal.cpp

#include <algorithm>
#include <atomic>
#include <cstdio>
#include <cstdlib>
#include <cstring>

#include "pluginterfaces/base/funknown.h"
#include "pluginterfaces/base/ipluginbase.h"
#include "pluginterfaces/gui/iplugview.h"
#include "pluginterfaces/gui/iplugviewcontentscalesupport.h"
#include "pluginterfaces/vst/ivstaudioprocessor.h"
#include "pluginterfaces/vst/ivstcomponent.h"
#include "pluginterfaces/vst/ivsteditcontroller.h"
#include "pluginterfaces/vst/ivstevents.h"
#include "pluginterfaces/vst/ivsthostapplication.h"
#include "pluginterfaces/vst/ivstunits.h"

#ifndef PW_VST3_THREAD_TRACE
#define PW_VST3_THREAD_TRACE 0
#endif

#if PW_VST3_THREAD_TRACE
#include <pthread.h>
#endif

namespace {

using namespace Steinberg;
using namespace Steinberg::Vst;

const TUID kProcessorUID = INLINE_UID(0x11111111, 0x22223333, 0x44445555, 0x66667777);
const TUID kControllerUID = INLINE_UID(0xAAAAAAAA, 0xBBBBCCCC, 0xDDDDEEEE, 0xFFFF0000);

bool sameIID(const TUID a, const TUID b)
{
	return FUnknownPrivate::iidEqual(a, b);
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

#if PW_VST3_THREAD_TRACE
// pwVST3ThreadTrace appends the OS thread that ran a lifecycle callback.
// Tests use it to check that component, controller and view lifetimes stay on
// the same thread.
void pwVST3ThreadTrace(const char* event)
{
	const char* path = std::getenv("PW_VST3_THREAD_TRACE");
	if (path == nullptr || *path == '\0')
		return;
	std::FILE* file = std::fopen(path, "a");
	if (file == nullptr)
		return;
	std::fprintf(file, "%s %llu\n", event, static_cast<unsigned long long>(pthread_self()));
	std::fclose(file);
}
#define PW_VST3_TRACE(event) pwVST3ThreadTrace(event)
#else
#define PW_VST3_TRACE(event) ((void)0)
#endif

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

	tresult PLUGIN_API initialize(FUnknown*) override
	{
		PW_VST3_TRACE("component_initialize");
		return kResultOk;
	}
	tresult PLUGIN_API terminate() override
	{
		PW_VST3_TRACE("component_terminate");
		return kResultOk;
	}

	tresult PLUGIN_API getControllerClassId(TUID classId) override
	{
		std::memcpy(classId, kControllerUID, sizeof(TUID));
		return kResultOk;
	}

	tresult PLUGIN_API setIoMode(IoMode) override { return kNotImplemented; }

	int32 PLUGIN_API getBusCount(MediaType type, BusDirection direction) override
	{
		if (type == kAudio)
			return 1;
		if (type == kEvent)
			return 1;
		return 0;
	}

	tresult PLUGIN_API getBusInfo(MediaType type, BusDirection direction, int32 index,
	                              BusInfo& bus) override
	{
		(void)direction;
		if (index != 0)
			return kInvalidArgument;
		std::memset(&bus, 0, sizeof(bus));
		bus.mediaType = type;
		bus.direction = direction;
		bus.busType = kMain;
		if (type == kAudio)
		{
			bus.channelCount = 2;
			setString(bus.name, "Stereo");
			return kResultOk;
		}
		if (type == kEvent)
		{
			bus.channelCount = 1;
			setString(bus.name, "MIDI");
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
		PW_VST3_TRACE(state ? "component_set_active" : "component_set_inactive");
		return kResultOk;
	}
	tresult PLUGIN_API setState(IBStream*) override { return kNotImplemented; }
	tresult PLUGIN_API getState(IBStream*) override { return kNotImplemented; }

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
		return symbolicSampleSize == kSample32 || symbolicSampleSize == kSample64 ? kResultOk
		                                                                          : kResultFalse;
	}

	uint32 PLUGIN_API getLatencySamples() override
	{
		const char* value = std::getenv("PW_VST3_FIXTURE_LATENCY");
		return value != nullptr && value[0] != 0 ? static_cast<uint32>(std::strtol(value, nullptr, 0)) : 7;
	}
	bool rejectsSampleRate(double sampleRate) const
	{
		const char* list = std::getenv("PW_VST3_FIXTURE_REJECT_SAMPLE_RATE");
		if (list == nullptr || list[0] == '\0')
			return false;
		const char* cursor = list;
		while (*cursor != '\0')
		{
			char* end = nullptr;
			const double rate = std::strtod(cursor, &end);
			if (end == cursor)
				break;
			if (rate == sampleRate)
				return true;
			cursor = end;
			if (*cursor == ',')
				cursor++;
		}
		return false;
	}

	tresult PLUGIN_API setupProcessing(ProcessSetup& setup) override
	{
		PW_VST3_TRACE("component_setup_processing");
		if (rejectsSampleRate(setup.sampleRate))
			return kResultFalse;
		return kResultOk;
	}
	tresult PLUGIN_API setProcessing(TBool state) override
	{
		PW_VST3_TRACE(state ? "component_set_processing" : "component_stop_processing");
		if (state && std::getenv("PW_VST3_FIXTURE_SETPROCESSING_NOTIMPLEMENTED") != nullptr)
			return kNotImplemented;
		return kResultOk;
	}

	tresult PLUGIN_API process(ProcessData& data) override
	{
		PW_VST3_TRACE("component_process");
		if (data.numSamples <= 0)
			return kResultOk;
		// DPF-based plugins assert when the host omits this list.
		if (data.outputParameterChanges == nullptr)
			return kResultFalse;

		if (data.symbolicSampleSize == kSample32)
		{
			for (int32 bus = 0; bus < data.numOutputs; bus++)
			{
				AudioBusBuffers& output = data.outputs[bus];
				for (int32 channel = 0; channel < output.numChannels; channel++)
				{
					float* dst = output.channelBuffers32[channel];
					if (bus < data.numInputs && channel < data.inputs[bus].numChannels)
						std::memcpy(dst, data.inputs[bus].channelBuffers32[channel],
						            sizeof(float) * data.numSamples);
					else
						std::memset(dst, 0, sizeof(float) * data.numSamples);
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
						std::memcpy(dst, data.inputs[bus].channelBuffers64[channel],
						            sizeof(double) * data.numSamples);
					else
						std::memset(dst, 0, sizeof(double) * data.numSamples);
				}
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
		return kResultOk;
	}

	uint32 PLUGIN_API getTailSamples() override { return 0; }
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
		return type != nullptr && std::strcmp(type, kPlatformTypeX11EmbedWindowID) == 0
		           ? kResultOk
		           : kResultFalse;
	}

	tresult PLUGIN_API attached(void*, FIDString type) override
	{
		PW_VST3_TRACE("view_attached");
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
				runLoop->registerTimer(&timerHandler_, 25);
				runLoop->release();
				runLoopRegistered_ = true;
			}
		}
		return kResultOk;
	}

	tresult PLUGIN_API removed() override
	{
		PW_VST3_TRACE("view_removed");
		attached_ = false;
		if (runLoopRegistered_ && frame_ != nullptr)
		{
			Linux::IRunLoop* runLoop = nullptr;
			if (frame_->queryInterface(Linux::IRunLoop_iid,
			                           reinterpret_cast<void**>(&runLoop)) == kResultOk &&
			    runLoop != nullptr)
			{
				runLoop->unregisterEventHandler(&eventHandler_);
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
	TestTimerHandler timerHandler_;
};

class Controller final : public IEditController, public IUnitInfo, public RefCounted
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
		*obj = nullptr;
		return kNoInterface;
	}

	uint32 PLUGIN_API addRef() override { return RefCounted::addRef(); }
	uint32 PLUGIN_API release() override { return RefCounted::release(); }

	tresult PLUGIN_API initialize(FUnknown*) override
	{
		PW_VST3_TRACE("controller_initialize");
		return kResultOk;
	}
	tresult PLUGIN_API terminate() override
	{
		PW_VST3_TRACE("controller_terminate");
		return kResultOk;
	}

	tresult PLUGIN_API setComponentState(IBStream*) override { return kResultOk; }
	tresult PLUGIN_API setState(IBStream*) override { return kResultOk; }
	tresult PLUGIN_API getState(IBStream*) override { return kResultOk; }

	int32 PLUGIN_API getParameterCount() override { return 2; }

	tresult PLUGIN_API getParameterInfo(int32 index, ParameterInfo& info) override
	{
		std::memset(&info, 0, sizeof(info));
		if (index == 0)
		{
			info.id = 0;
			setString(info.title, "Gain");
			setString(info.shortTitle, "G");
			setString(info.units, "dB");
			info.stepCount = 100;
			info.defaultNormalizedValue = 0.5;
			info.flags = ParameterInfo::kCanAutomate;
			return kResultOk;
		}
		if (index == 1)
		{
			info.id = 1;
			setString(info.title, "Mode");
			setString(info.shortTitle, "Mode");
			info.stepCount = 1;
			info.flags = ParameterInfo::kIsList;
			return kResultOk;
		}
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

	ParamValue PLUGIN_API getParamNormalized(ParamID id) override { return id == 0 ? 0.5 : 1.0; }
	tresult PLUGIN_API setParamNormalized(ParamID, ParamValue) override { return kResultOk; }
	tresult PLUGIN_API setComponentHandler(IComponentHandler*) override { return kResultOk; }
	IPlugView* PLUGIN_API createView(FIDString) override
	{
		PW_VST3_TRACE("controller_create_view");
		return new TestView;
	}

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
		info.programCount = 2;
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

	int32 PLUGIN_API countClasses() override { return 2; }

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
		return kInvalidArgument;
	}

	tresult PLUGIN_API createInstance(FIDString cid, FIDString iid, void** obj) override
	{
		*obj = nullptr;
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
