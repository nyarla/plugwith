// C++ host-side shim for the VST3 format implementation.
//
// The VST3 interfaces are C++ classes, so they can not be used from cgo
// directly. This file owns all interaction with the SDK: it loads a module,
// instantiates every audio module class, asks the component and edit
// controller for their information and serializes the result as JSON for the
// Go side.
//
// The VST3 interface headers are vendored under include/vst3 (MIT, see
// include/vst3/LICENSE). Nothing of the SDK is compiled into the host: only
// the pure interface headers are used.

#include "shim.h"

#include <atomic>
#include <cmath>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <dlfcn.h>
#include <exception>
#include <map>
#include <string>
#include <vector>

#include "pluginterfaces/base/funknown.h"
#include "pluginterfaces/base/ipluginbase.h"
#include "pluginterfaces/gui/iplugview.h"
#include "pluginterfaces/vst/ivstattributes.h"
#include "pluginterfaces/vst/ivstaudioprocessor.h"
#include "pluginterfaces/vst/ivstcomponent.h"
#include "pluginterfaces/vst/ivsteditcontroller.h"
#include "pluginterfaces/vst/ivsthostapplication.h"
#include "pluginterfaces/vst/ivstmessage.h"
#include "pluginterfaces/vst/ivstpluginterfacesupport.h"
#include "pluginterfaces/vst/ivstunits.h"

namespace {

using namespace Steinberg;
using namespace Steinberg::Vst;

constexpr int32 kMaxParams = 4096;
constexpr int32 kMaxPrograms = 4096;

bool sameIID(const TUID a, const TUID b)
{
	return FUnknownPrivate::iidEqual(a, b);
}

std::string fixedString(const char8* data, size_t size)
{
	size_t len = 0;
	while (len < size && data[len] != 0)
		len++;
	return std::string(data, len);
}

std::string utf16ToUtf8(const char16* text)
{
	if (text == nullptr)
		return {};

	std::string out;
	for (size_t i = 0; i < 128 && text[i] != 0; i++)
	{
		uint32_t cp = static_cast<uint16_t>(text[i]);
		if (cp >= 0xD800 && cp <= 0xDBFF && i + 1 < 128 && text[i + 1] != 0)
		{
			const uint32_t low = static_cast<uint16_t>(text[i + 1]);
			if (low >= 0xDC00 && low <= 0xDFFF)
			{
				cp = 0x10000 + ((cp - 0xD800) << 10) + (low - 0xDC00);
				i++;
			}
		}

		if (cp < 0x80)
		{
			out.push_back(static_cast<char>(cp));
		}
		else if (cp < 0x800)
		{
			out.push_back(static_cast<char>(0xC0 | (cp >> 6)));
			out.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
		}
		else if (cp < 0x10000)
		{
			out.push_back(static_cast<char>(0xE0 | (cp >> 12)));
			out.push_back(static_cast<char>(0x80 | ((cp >> 6) & 0x3F)));
			out.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
		}
		else
		{
			out.push_back(static_cast<char>(0xF0 | (cp >> 18)));
			out.push_back(static_cast<char>(0x80 | ((cp >> 12) & 0x3F)));
			out.push_back(static_cast<char>(0x80 | ((cp >> 6) & 0x3F)));
			out.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
		}
	}
	return out;
}

std::string utf16String(const String128 text)
{
	return utf16ToUtf8(text);
}

std::string classIDString(const TUID cid)
{
	static constexpr char hex[] = "0123456789ABCDEF";
	std::string out;
	out.reserve(32);
	for (int i = 0; i < 16; i++)
	{
		const auto byte = static_cast<unsigned char>(cid[i]);
		out.push_back(hex[byte >> 4]);
		out.push_back(hex[byte & 0x0F]);
	}
	return out;
}

// JsonWriter emits just enough JSON for the probe result. Its API mirrors the
// shape of the result: key() must be followed by exactly one value.
class JsonWriter
{
public:
	void beginObject()
	{
		item();
		out_ += '{';
		first_.push_back(true);
	}

	void endObject()
	{
		out_ += '}';
		first_.pop_back();
	}

	void beginArray()
	{
		item();
		out_ += '[';
		first_.push_back(true);
	}

	void endArray()
	{
		out_ += ']';
		first_.pop_back();
	}

	void key(const char* name)
	{
		item();
		writeString(name);
		out_ += ':';
		afterKey_ = true;
	}

	void string(const std::string& value)
	{
		item();
		writeString(value);
	}

	void number(int64_t value)
	{
		item();
		out_ += std::to_string(value);
	}

	void number(int value)
	{
		item();
		out_ += std::to_string(value);
	}

	void number(uint32_t value)
	{
		item();
		out_ += std::to_string(value);
	}

	void number(double value)
	{
		item();
		if (!std::isfinite(value))
		{
			out_ += "null";
			return;
		}
		char buf[64];
		std::snprintf(buf, sizeof(buf), "%.17g", value);
		out_ += buf;
	}

	void boolean(bool value)
	{
		item();
		out_ += value ? "true" : "false";
	}

	const std::string& str() const { return out_; }

private:
	void item()
	{
		if (afterKey_)
		{
			afterKey_ = false;
			return;
		}
		if (first_.empty())
			return;
		if (!first_.back())
			out_ += ',';
		first_.back() = false;
	}

	void writeString(const std::string& value)
	{
		out_ += '"';
		for (unsigned char c : value)
		{
			switch (c)
			{
			case '"': out_ += "\\\""; break;
			case '\\': out_ += "\\\\"; break;
			case '\b': out_ += "\\b"; break;
			case '\f': out_ += "\\f"; break;
			case '\n': out_ += "\\n"; break;
			case '\r': out_ += "\\r"; break;
			case '\t': out_ += "\\t"; break;
			default:
				if (c < 0x20)
				{
					static constexpr char hex[] = "0123456789ABCDEF";
					out_ += "\\u00";
					out_.push_back(hex[c >> 4]);
					out_.push_back(hex[c & 0x0F]);
				}
				else
				{
					out_.push_back(static_cast<char>(c));
				}
			}
		}
		out_ += '"';
	}

	std::string out_;
	std::vector<bool> first_;
	bool afterKey_ = false;
};

// HostAttributeList is the host side of Vst::IAttributeList. VST3 plugins may
// create messages while they are initialized, so the host application must
// provide at least a functional message and attribute list.
class HostAttributeList final : public IAttributeList
{
public:
	tresult PLUGIN_API queryInterface(const TUID iid, void** obj) override
	{
		if (sameIID(iid, FUnknown_iid) || sameIID(iid, IAttributeList_iid))
		{
			*obj = this;
			addRef();
			return kResultOk;
		}
		*obj = nullptr;
		return kNoInterface;
	}

	uint32 PLUGIN_API addRef() override { return ++refs_; }

	uint32 PLUGIN_API release() override
	{
		const auto refs = --refs_;
		if (refs == 0)
			delete this;
		return refs;
	}

	tresult PLUGIN_API setInt(AttrID id, int64 value) override
	{
		if (id == nullptr)
			return kInvalidArgument;
		auto& attr = attrs_[id];
		attr.type = Attr::Type::Integer;
		attr.integer = value;
		return kResultOk;
	}

	tresult PLUGIN_API getInt(AttrID id, int64& value) override
	{
		auto it = attrs_.find(id);
		if (it == attrs_.end() || it->second.type != Attr::Type::Integer)
			return kResultFalse;
		value = it->second.integer;
		return kResultOk;
	}

	tresult PLUGIN_API setFloat(AttrID id, double value) override
	{
		if (id == nullptr)
			return kInvalidArgument;
		auto& attr = attrs_[id];
		attr.type = Attr::Type::Float;
		attr.floating = value;
		return kResultOk;
	}

	tresult PLUGIN_API getFloat(AttrID id, double& value) override
	{
		auto it = attrs_.find(id);
		if (it == attrs_.end() || it->second.type != Attr::Type::Float)
			return kResultFalse;
		value = it->second.floating;
		return kResultOk;
	}

	tresult PLUGIN_API setString(AttrID id, const TChar* string) override
	{
		if (id == nullptr || string == nullptr)
			return kInvalidArgument;
		auto& attr = attrs_[id];
		attr.type = Attr::Type::String;
		attr.string.assign(string);
		return kResultOk;
	}

	tresult PLUGIN_API getString(AttrID id, TChar* string, uint32 sizeInBytes) override
	{
		auto it = attrs_.find(id);
		if (it == attrs_.end() || it->second.type != Attr::Type::String)
			return kResultFalse;
		const auto& value = it->second.string;
		const size_t available = static_cast<size_t>(sizeInBytes) / sizeof(TChar);
		const size_t count = value.size() < available ? value.size() : available;
		if (count > 0)
			std::memcpy(string, value.data(), count * sizeof(TChar));
		return kResultOk;
	}

	tresult PLUGIN_API setBinary(AttrID id, const void* data, uint32 sizeInBytes) override
	{
		if (id == nullptr)
			return kInvalidArgument;
		auto& attr = attrs_[id];
		attr.type = Attr::Type::Binary;
		attr.binary.clear();
		if (data != nullptr && sizeInBytes > 0)
		{
			const auto* bytes = static_cast<const uint8_t*>(data);
			attr.binary.assign(bytes, bytes + sizeInBytes);
		}
		return kResultOk;
	}

	tresult PLUGIN_API getBinary(AttrID id, const void*& data, uint32& sizeInBytes) override
	{
		auto it = attrs_.find(id);
		if (it == attrs_.end() || it->second.type != Attr::Type::Binary)
			return kResultFalse;
		data = it->second.binary.data();
		sizeInBytes = static_cast<uint32>(it->second.binary.size());
		return kResultOk;
	}

private:
	struct Attr
	{
		enum class Type
		{
			Integer,
			Float,
			String,
			Binary,
		};

		Type type = Type::Integer;
		int64 integer = 0;
		double floating = 0;
		std::u16string string;
		std::vector<uint8_t> binary;
	};

	std::atomic<uint32> refs_{1};
	std::map<std::string, Attr> attrs_;
};

class HostMessage final : public IMessage
{
public:
	HostMessage() : attributes_(new HostAttributeList) {}
	~HostMessage() { attributes_->release(); }

	tresult PLUGIN_API queryInterface(const TUID iid, void** obj) override
	{
		if (sameIID(iid, FUnknown_iid) || sameIID(iid, IMessage_iid))
		{
			*obj = this;
			addRef();
			return kResultOk;
		}
		*obj = nullptr;
		return kNoInterface;
	}

	uint32 PLUGIN_API addRef() override { return ++refs_; }

	uint32 PLUGIN_API release() override
	{
		const auto refs = --refs_;
		if (refs == 0)
			delete this;
		return refs;
	}

	FIDString PLUGIN_API getMessageID() override { return id_.c_str(); }

	void PLUGIN_API setMessageID(FIDString id) override { id_ = id != nullptr ? id : ""; }

	IAttributeList* PLUGIN_API getAttributes() override { return attributes_; }

private:
	std::atomic<uint32> refs_{1};
	std::string id_;
	HostAttributeList* attributes_;
};

class HostApplication final : public IHostApplication, public IPlugInterfaceSupport
{
public:
	tresult PLUGIN_API queryInterface(const TUID iid, void** obj) override
	{
		if (sameIID(iid, FUnknown_iid) || sameIID(iid, IHostApplication_iid))
		{
			*obj = static_cast<IHostApplication*>(this);
			return kResultOk;
		}
		if (sameIID(iid, IPlugInterfaceSupport_iid))
		{
			*obj = static_cast<IPlugInterfaceSupport*>(this);
			return kResultOk;
		}
		*obj = nullptr;
		return kNoInterface;
	}

	uint32 PLUGIN_API addRef() override { return 1; }
	uint32 PLUGIN_API release() override { return 1; }

	tresult PLUGIN_API getName(String128 name) override
	{
		std::memset(name, 0, sizeof(String128));
		const char* source = "plugwith";
		for (size_t i = 0; source[i] != 0 && i < 127; i++)
			name[i] = static_cast<char16>(source[i]);
		return kResultOk;
	}

	tresult PLUGIN_API createInstance(TUID cid, TUID iid, void** obj) override
	{
		*obj = nullptr;
		if (sameIID(cid, IMessage_iid) && sameIID(iid, IMessage_iid))
		{
			*obj = new HostMessage;
			return kResultOk;
		}
		if (sameIID(cid, IAttributeList_iid) && sameIID(iid, IAttributeList_iid))
		{
			*obj = new HostAttributeList;
			return kResultOk;
		}
		return kNotImplemented;
	}

	// IPlugInterfaceSupport: the probe only needs basic host callbacks, so it
	// reports every optional plug-in interface as unsupported.
	tresult PLUGIN_API isPlugInterfaceSupported(const TUID) override { return kResultFalse; }
};

class HostComponentHandler final : public IComponentHandler
{
public:
	tresult PLUGIN_API queryInterface(const TUID iid, void** obj) override
	{
		if (sameIID(iid, FUnknown_iid) || sameIID(iid, IComponentHandler_iid))
		{
			*obj = this;
			return kResultOk;
		}
		*obj = nullptr;
		return kNoInterface;
	}

	uint32 PLUGIN_API addRef() override { return 1; }
	uint32 PLUGIN_API release() override { return 1; }

	tresult PLUGIN_API beginEdit(ParamID) override { return kResultOk; }
	tresult PLUGIN_API performEdit(ParamID, ParamValue) override { return kResultOk; }
	tresult PLUGIN_API endEdit(ParamID) override { return kResultOk; }
	tresult PLUGIN_API restartComponent(int32) override { return kResultOk; }
};

using GetFactoryProc = IPluginFactory* (*)();
using ModuleEntryProc = bool (*)(void*);
using ModuleExitProc = bool (*)();

class Module
{
public:
	~Module() { close(); }

	bool open(const std::string& path, std::string& error)
	{
		handle_ = dlopen(path.c_str(), RTLD_LAZY | RTLD_LOCAL);
		if (handle_ == nullptr)
		{
			const char* reason = dlerror();
			error = "failed to load VST3 module";
			if (reason != nullptr)
				error += std::string(": ") + reason;
			return false;
		}

		auto entry = reinterpret_cast<ModuleEntryProc>(dlsym(handle_, "ModuleEntry"));
		auto exit = reinterpret_cast<ModuleExitProc>(dlsym(handle_, "ModuleExit"));
		auto getFactory = reinterpret_cast<GetFactoryProc>(dlsym(handle_, "GetPluginFactory"));
		if (entry == nullptr || exit == nullptr || getFactory == nullptr)
		{
			error = "missing VST3 ModuleEntry, ModuleExit or GetPluginFactory entry point";
			return false;
		}
		entry_ = entry;
		exit_ = exit;
		if (!entry_(handle_))
		{
			error = "VST3 ModuleEntry failed";
			return false;
		}
		entered_ = true;

		factory_ = getFactory();
		if (factory_ == nullptr)
		{
			error = "GetPluginFactory returned nullptr";
			return false;
		}
		return true;
	}

	void close()
	{
		if (factory_ != nullptr)
		{
			factory_->release();
			factory_ = nullptr;
		}
		if (entered_ && exit_ != nullptr)
		{
			exit_();
			entered_ = false;
		}
		if (handle_ != nullptr)
		{
			dlclose(handle_);
			handle_ = nullptr;
		}
	}

	IPluginFactory* factory() const { return factory_; }

private:
	void* handle_ = nullptr;
	ModuleEntryProc entry_ = nullptr;
	ModuleExitProc exit_ = nullptr;
	IPluginFactory* factory_ = nullptr;
	bool entered_ = false;
};

void debugLine(bool debug, const std::string& line)
{
	if (debug)
		std::fprintf(stderr, "vst3: %s\n", line.c_str());
}

bool getClassInfo(IPluginFactory* factory, IPluginFactory2* factory2, int32 index,
                  PClassInfo2& info, PFactoryInfo& factoryInfo)
{
	info = PClassInfo2{};
	factory->getFactoryInfo(&factoryInfo);

	if (factory2 != nullptr)
	{
		PClassInfo2 v2;
		if (factory2->getClassInfo2(index, &v2) == kResultOk)
		{
			info = v2;
			if (info.vendor[0] == 0)
				std::strncpy(info.vendor, factoryInfo.vendor, sizeof(info.vendor) - 1);
			return info.name[0] != 0;
		}
	}

	PClassInfo basic;
	basic = PClassInfo{};
	if (factory->getClassInfo(index, &basic) != kResultOk)
		return false;

	std::memcpy(info.cid, basic.cid, sizeof(TUID));
	info.cardinality = basic.cardinality;
	std::memcpy(info.category, basic.category, sizeof(info.category));
	std::memcpy(info.name, basic.name, sizeof(info.name));
	std::strncpy(info.vendor, factoryInfo.vendor, sizeof(info.vendor) - 1);
	return info.name[0] != 0;
}

int32 busChannels(IComponent* component, MediaType type, BusDirection direction)
{
	const int32 count = component->getBusCount(type, direction);
	if (count <= 0)
		return 0;
	int32 channels = 0;
	for (int32 i = 0; i < count; i++)
	{
		BusInfo bus;
		if (component->getBusInfo(type, direction, i, bus) == kResultOk)
			channels += bus.channelCount;
	}
	return channels;
}

void writeParameters(JsonWriter& json, IEditController* controller)
{
	const int32 count = controller->getParameterCount();
	const int32 total = count < 0 ? 0 : (count > kMaxParams ? kMaxParams : count);

	json.key("numParams");
	json.number(total);

	json.key("parameters");
	json.beginArray();
	for (int32 i = 0; i < total; i++)
	{
		ParameterInfo info;
		std::memset(&info, 0, sizeof(info));
		if (controller->getParameterInfo(i, info) != kResultOk)
			continue;

		const ParamValue normalized = controller->getParamNormalized(info.id);
		const ParamValue plain = controller->normalizedParamToPlain(info.id, normalized);
		String128 display = {};
		controller->getParamStringByValue(info.id, normalized, display);

		json.beginObject();
		json.key("index");
		json.number(static_cast<int64_t>(i));
		json.key("id");
		json.number(static_cast<uint32_t>(info.id));
		json.key("name");
		json.string(utf16String(info.title));
		json.key("shortName");
		json.string(utf16String(info.shortTitle));
		json.key("unit");
		json.string(utf16String(info.units));
		json.key("value");
		json.number(normalized);
		json.key("plain");
		json.number(plain);
		json.key("display");
		json.string(utf16String(display));
		json.key("stepCount");
		json.number(static_cast<int64_t>(info.stepCount));
		json.key("defaultValue");
		json.number(info.defaultNormalizedValue);
		json.key("flags");
		json.number(static_cast<int64_t>(info.flags));
		json.endObject();
	}
	json.endArray();
}

void writePrograms(JsonWriter& json, IEditController* controller)
{
	IUnitInfo* units = nullptr;
	if (controller->queryInterface(IUnitInfo_iid, reinterpret_cast<void**>(&units)) != kResultOk ||
	    units == nullptr)
		return;

	const int32 listCount = units->getProgramListCount();
	if (listCount < 0)
	{
		units->release();
		return;
	}

	int32 totalPrograms = 0;
	json.key("programLists");
	json.beginArray();
	for (int32 listIndex = 0; listIndex < listCount; listIndex++)
	{
		ProgramListInfo info;
		std::memset(&info, 0, sizeof(info));
		if (units->getProgramListInfo(listIndex, info) != kResultOk)
			continue;

		json.beginObject();
		json.key("id");
		json.number(static_cast<int64_t>(info.id));
		json.key("name");
		json.string(utf16String(info.name));
		json.key("count");
		json.number(static_cast<int64_t>(info.programCount));
		json.key("programs");
		json.beginArray();
		const int32 limit = info.programCount > kMaxPrograms ? kMaxPrograms : info.programCount;
		for (int32 programIndex = 0; programIndex < limit; programIndex++)
		{
			String128 name = {};
			if (units->getProgramName(info.id, programIndex, name) == kResultOk)
				json.string(utf16String(name));
			else
				json.string("");
			totalPrograms++;
		}
		json.endArray();
		json.endObject();
	}
	json.endArray();
	json.key("numPrograms");
	json.number(totalPrograms);
	units->release();
}

bool describeClass(Module& module, const PClassInfo2& classInfo,
                   bool debug, JsonWriter& json, std::string& error)
{
	HostApplication host;
	HostComponentHandler handler;
	IPluginFactory* factory = module.factory();

	IComponent* component = nullptr;
	if (factory->createInstance(classInfo.cid, IComponent_iid, reinterpret_cast<void**>(&component)) !=
	        kResultOk ||
	    component == nullptr)
	{
		error = "failed to create component instance";
		return false;
	}
	if (component->initialize(static_cast<IHostApplication*>(&host)) != kResultOk)
	{
		component->release();
		error = "failed to initialize component";
		return false;
	}
	debugLine(debug, "component initialized: " + fixedString(classInfo.name, sizeof(classInfo.name)));

	IEditController* controller = nullptr;
	bool controllerIsComponent = false;
	if (component->queryInterface(IEditController_iid, reinterpret_cast<void**>(&controller)) ==
	        kResultOk &&
	    controller != nullptr)
	{
		controllerIsComponent = true;
	}
	else
	{
		controller = nullptr;
		TUID controllerCID = {};
		if (component->getControllerClassId(controllerCID) == kResultOk)
		{
			if (factory->createInstance(controllerCID, IEditController_iid,
			                            reinterpret_cast<void**>(&controller)) != kResultOk)
				controller = nullptr;
			if (controller != nullptr && controller->initialize(static_cast<IHostApplication*>(&host)) != kResultOk)
			{
				controller->release();
				controller = nullptr;
			}
		}
	}

	if (controller != nullptr)
		controller->setComponentHandler(&handler);

	IConnectionPoint* componentCP = nullptr;
	IConnectionPoint* controllerCP = nullptr;
	if (controller != nullptr && !controllerIsComponent &&
	    component->queryInterface(IConnectionPoint_iid, reinterpret_cast<void**>(&componentCP)) ==
	        kResultOk &&
	    controller->queryInterface(IConnectionPoint_iid, reinterpret_cast<void**>(&controllerCP)) ==
	        kResultOk &&
	    componentCP != nullptr && controllerCP != nullptr)
	{
		componentCP->connect(controllerCP);
		controllerCP->connect(componentCP);
	}
	else
	{
		if (componentCP != nullptr)
		{
			componentCP->release();
			componentCP = nullptr;
		}
		if (controllerCP != nullptr)
		{
			controllerCP->release();
			controllerCP = nullptr;
		}
	}

	json.beginObject();
	json.key("pluginName");
	json.string(fixedString(classInfo.name, sizeof(classInfo.name)));
	json.key("vendor");
	json.string(fixedString(classInfo.vendor, sizeof(classInfo.vendor)));
	json.key("version");
	json.string(fixedString(classInfo.version, sizeof(classInfo.version)));
	json.key("sdkVersion");
	json.string(fixedString(classInfo.sdkVersion, sizeof(classInfo.sdkVersion)));
	json.key("category");
	json.string(fixedString(classInfo.category, sizeof(classInfo.category)));
	json.key("subCategories");
	json.string(fixedString(classInfo.subCategories, sizeof(classInfo.subCategories)));
	json.key("uniqueID");
	json.string(classIDString(classInfo.cid));
	json.key("classFlags");
	json.number(static_cast<uint32_t>(classInfo.classFlags));

	json.key("inputs");
	json.number(static_cast<int64_t>(busChannels(component, kAudio, kInput)));
	json.key("outputs");
	json.number(static_cast<int64_t>(busChannels(component, kAudio, kOutput)));
	json.key("midiInputChannels");
	json.number(static_cast<int64_t>(busChannels(component, kEvent, kInput)));
	json.key("midiOutputChannels");
	json.number(static_cast<int64_t>(busChannels(component, kEvent, kOutput)));

	json.key("floatProcessing");
	json.boolean(true);
	bool doubleProcessing = false;

	IAudioProcessor* processor = nullptr;
	if (component->queryInterface(IAudioProcessor_iid, reinterpret_cast<void**>(&processor)) ==
	        kResultOk &&
	    processor != nullptr)
	{
		json.key("latencySamples");
		json.number(processor->getLatencySamples());
		json.key("tailSamples");
		json.number(processor->getTailSamples());
		doubleProcessing = processor->canProcessSampleSize(kSample64) == kResultOk;
		processor->release();
	}
	json.key("doubleProcessing");
	json.boolean(doubleProcessing);

	if (controller != nullptr)
	{
		writeParameters(json, controller);
		writePrograms(json, controller);

		IPlugView* view = controller->createView(ViewType::kEditor);
		json.key("hasEditor");
		json.boolean(view != nullptr);
		if (view != nullptr)
			view->release();
	}
	else
	{
		json.key("hasEditor");
		json.boolean(false);
	}
	json.endObject();

	if (controllerCP != nullptr)
	{
		controllerCP->disconnect(componentCP);
		componentCP->disconnect(controllerCP);
		controllerCP->release();
	}
	if (componentCP != nullptr)
		componentCP->release();

	if (component != nullptr)
		component->terminate();
	if (controller != nullptr && !controllerIsComponent)
		controller->terminate();
	if (controller != nullptr)
		controller->release();
	if (component != nullptr)
		component->release();

	debugLine(debug, "component closed: " + fixedString(classInfo.name, sizeof(classInfo.name)));
	return true;
}

bool probe(const std::string& path, bool debug, std::string& output, std::string& error)
{
	Module module;
	if (!module.open(path, error))
		return false;
	debugLine(debug, "module loaded: " + path);

	IPluginFactory* factory = module.factory();
	IPluginFactory2* factory2 = nullptr;
	if (factory->queryInterface(IPluginFactory2_iid, reinterpret_cast<void**>(&factory2)) !=
	        kResultOk ||
	    factory2 == nullptr)
		factory2 = nullptr;

	const int32 classCount = factory->countClasses();
	debugLine(debug, "factory classes: " + std::to_string(classCount));

	JsonWriter json;
	json.beginArray();
	int32 described = 0;
	for (int32 index = 0; index < classCount; index++)
	{
		PClassInfo2 info;
		PFactoryInfo factoryInfo;
		if (!getClassInfo(factory, factory2, index, info, factoryInfo))
			continue;
		if (std::strcmp(info.category, kVstAudioEffectClass) != 0)
			continue;

		debugLine(debug, "audio module class: " + fixedString(info.name, sizeof(info.name)));
		std::string classError;
		if (!describeClass(module, info, debug, json, classError))
		{
			if (described == 0)
				error = classError;
			debugLine(debug, "skipping class: " + classError);
			continue;
		}
		described++;
	}
	json.endArray();

	if (factory2 != nullptr)
		factory2->release();

	if (described == 0)
	{
		if (error.empty())
			error = "module exposes no usable audio module classes";
		return false;
	}

	output = json.str();
	return true;
}

char* duplicateString(const std::string& value)
{
	char* out = static_cast<char*>(std::malloc(value.size() + 1));
	if (out == nullptr)
		return nullptr;
	std::memcpy(out, value.c_str(), value.size() + 1);
	return out;
}

} // namespace

extern "C" int pw_vst3_probe(const char* path, int debug, char** out_json, char** out_error)
{
	if (out_json != nullptr)
		*out_json = nullptr;
	if (out_error != nullptr)
		*out_error = nullptr;

	if (path == nullptr)
	{
		if (out_error != nullptr)
			*out_error = duplicateString("no VST3 module path given");
		return 0;
	}

	try
	{
		std::string json;
		std::string error;
		if (!probe(path, debug != 0, json, error))
		{
			if (out_error != nullptr)
				*out_error = duplicateString(error);
			return 0;
		}
		if (out_json != nullptr)
			*out_json = duplicateString(json);
		return 1;
	}
	catch (const std::exception& e)
	{
		if (out_error != nullptr)
			*out_error = duplicateString(std::string("VST3 probe failed: ") + e.what());
		return 0;
	}
	catch (...)
	{
		if (out_error != nullptr)
			*out_error = duplicateString("VST3 probe failed with an unknown exception");
		return 0;
	}
}
