// C++ host-side shim for the VST3 format implementation.
//
// The VST3 interfaces are C++ classes, so they can not be used from cgo
// directly. This file owns all interaction with the SDK: it loads a module,
// instantiates every audio module class, asks the component and edit
// controller for their information and serializes the result as JSON for the
// Go side. It also keeps a selected class alive for audio processing and
// translates JACK-style MIDI messages to and from VST3 events. It also owns
// the IPlugView / IPlugFrame / Linux IRunLoop objects used by the X11 editor.
//
// The VST3 interface headers are vendored under include/vst3 (MIT, see
// include/vst3/LICENSE). Nothing of the SDK is compiled into the host: only
// the pure interface headers are used.

#include "shim.h"

#include <algorithm>
#include <array>
#include <atomic>
#include <chrono>
#include <cmath>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <dlfcn.h>
#include <exception>
#include <map>
#include <memory>
#include <mutex>
#include <string>
#include <vector>

#include "pluginterfaces/base/funknown.h"
#include "pluginterfaces/base/ipluginbase.h"
#include "pluginterfaces/gui/iplugview.h"
#include "pluginterfaces/gui/iplugviewcontentscalesupport.h"
#include "pluginterfaces/vst/ivstattributes.h"
#include "pluginterfaces/vst/ivstaudioprocessor.h"
#include "pluginterfaces/vst/ivstcomponent.h"
#include "pluginterfaces/vst/ivsteditcontroller.h"
#include "pluginterfaces/vst/ivstevents.h"
#include "pluginterfaces/vst/ivsthostapplication.h"
#include "pluginterfaces/vst/ivstmessage.h"
#include "pluginterfaces/vst/ivstmidicontrollers.h"
#include "pluginterfaces/vst/ivstparameterchanges.h"
#include "pluginterfaces/vst/ivstpluginterfacesupport.h"
#include "pluginterfaces/vst/ivstprocesscontext.h"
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
	using PerformEditCallback = void (*)(void*, ParamID, ParamValue);

	void setPerformEditCallback(PerformEditCallback callback, void* context)
	{
		performEditCallback_ = callback;
		performEditContext_ = context;
	}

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
	tresult PLUGIN_API performEdit(ParamID id, ParamValue value) override
	{
		if (performEditCallback_ != nullptr)
			performEditCallback_(performEditContext_, id, value);
		return kResultOk;
	}
	tresult PLUGIN_API endEdit(ParamID) override { return kResultOk; }
	tresult PLUGIN_API restartComponent(int32 flags) override
	{
		restartFlags_.fetch_or(flags);
		return kResultOk;
	}

	int32 takeRestartFlags() { return restartFlags_.exchange(0); }

private:
	std::atomic<int32> restartFlags_{0};
	PerformEditCallback performEditCallback_ = nullptr;
	void* performEditContext_ = nullptr;
};

// PlugFrame is passed to IPlugView::setFrame. Besides handling resize requests
// it provides the Linux IRunLoop that VSTGUI, DPF and other toolkits use to
// drive their GUI event loops. The frame is owned by Instance and lives longer
// than any view attached to it.
class PlugFrame final : public IPlugFrame, public Steinberg::Linux::IRunLoop
{
public:
	tresult PLUGIN_API queryInterface(const TUID iid, void** obj) override
	{
		if (sameIID(iid, FUnknown_iid) || sameIID(iid, IPlugFrame_iid))
		{
			*obj = static_cast<IPlugFrame*>(this);
			return kResultOk;
		}
		if (sameIID(iid, Steinberg::Linux::IRunLoop_iid))
		{
			*obj = static_cast<Steinberg::Linux::IRunLoop*>(this);
			return kResultOk;
		}
		*obj = nullptr;
		return kNoInterface;
	}

	// The frame is a host-owned member of Instance; a view must not destroy it.
	uint32 PLUGIN_API addRef() override { return 1; }
	uint32 PLUGIN_API release() override { return 1; }

	tresult PLUGIN_API resizeView(IPlugView*, ViewRect* newSize) override
	{
		if (newSize == nullptr)
			return kInvalidArgument;
		const int32 width = newSize->right - newSize->left;
		const int32 height = newSize->bottom - newSize->top;
		if (width <= 0 || height <= 0)
			return kInvalidArgument;
		std::lock_guard<std::mutex> lock(mutex_);
		pendingWidth_ = width;
		pendingHeight_ = height;
		pendingResize_ = true;
		return kResultOk;
	}

	bool takeResize(int32& width, int32& height)
	{
		std::lock_guard<std::mutex> lock(mutex_);
		if (!pendingResize_)
			return false;
		width = pendingWidth_;
		height = pendingHeight_;
		pendingResize_ = false;
		return true;
	}

	tresult PLUGIN_API registerEventHandler(Steinberg::Linux::IEventHandler* handler,
	                                        Steinberg::Linux::FileDescriptor fd) override
	{
		if (handler == nullptr || fd < 0)
			return kInvalidArgument;
		handler->addRef();
		std::lock_guard<std::mutex> lock(mutex_);
		eventHandlers_.push_back(EventHandler{handler, fd});
		return kResultOk;
	}

	tresult PLUGIN_API unregisterEventHandler(Steinberg::Linux::IEventHandler* handler) override
	{
		if (handler == nullptr)
			return kInvalidArgument;
		Steinberg::Linux::IEventHandler* removed = nullptr;
		{
			std::lock_guard<std::mutex> lock(mutex_);
			for (auto it = eventHandlers_.begin(); it != eventHandlers_.end(); ++it)
			{
				if (it->handler == handler)
				{
					removed = it->handler;
					eventHandlers_.erase(it);
					break;
				}
			}
		}
		if (removed == nullptr)
			return kResultFalse;
		removed->release();
		return kResultOk;
	}

	tresult PLUGIN_API registerTimer(Steinberg::Linux::ITimerHandler* handler,
	                                 Steinberg::Linux::TimerInterval milliseconds) override
	{
		if (handler == nullptr)
			return kInvalidArgument;
		const auto interval = std::chrono::milliseconds(milliseconds > 0 ? milliseconds : 1);
		handler->addRef();
		std::lock_guard<std::mutex> lock(mutex_);
		timers_.push_back(Timer{handler, interval, std::chrono::steady_clock::now() + interval});
		return kResultOk;
	}

	tresult PLUGIN_API unregisterTimer(Steinberg::Linux::ITimerHandler* handler) override
	{
		if (handler == nullptr)
			return kInvalidArgument;
		Steinberg::Linux::ITimerHandler* removed = nullptr;
		{
			std::lock_guard<std::mutex> lock(mutex_);
			for (auto it = timers_.begin(); it != timers_.end(); ++it)
			{
				if (it->handler == handler)
				{
					removed = it->handler;
					timers_.erase(it);
					break;
				}
			}
		}
		if (removed == nullptr)
			return kResultFalse;
		removed->release();
		return kResultOk;
	}

	int32 fdCount()
	{
		std::lock_guard<std::mutex> lock(mutex_);
		return static_cast<int32>(eventHandlers_.size());
	}

	int32 fds(int32* out, int32 capacity)
	{
		std::lock_guard<std::mutex> lock(mutex_);
		const int32 total = static_cast<int32>(eventHandlers_.size());
		if (out != nullptr)
		{
			const int32 count = std::min(total, capacity);
			for (int32 i = 0; i < count; i++)
				out[i] = eventHandlers_[i].fd;
		}
		return total;
	}

	void dispatchFD(int32 fd)
	{
		std::vector<Steinberg::Linux::IEventHandler*> due;
		{
			std::lock_guard<std::mutex> lock(mutex_);
			for (const auto& entry : eventHandlers_)
			{
				if (entry.fd != fd)
					continue;
				entry.handler->addRef();
				due.push_back(entry.handler);
			}
		}
		for (auto* handler : due)
		{
			handler->onFDIsSet(fd);
			handler->release();
		}
	}

	void pumpTimers()
	{
		std::vector<Steinberg::Linux::ITimerHandler*> due;
		{
			std::lock_guard<std::mutex> lock(mutex_);
			const auto now = std::chrono::steady_clock::now();
			for (auto& timer : timers_)
			{
				if (now < timer.next)
					continue;
				timer.next = now + timer.interval;
				timer.handler->addRef();
				due.push_back(timer.handler);
			}
		}
		for (auto* handler : due)
		{
			handler->onTimer();
			handler->release();
		}
	}

	void clear()
	{
		std::vector<Steinberg::Linux::IEventHandler*> events;
		std::vector<Steinberg::Linux::ITimerHandler*> timers;
		{
			std::lock_guard<std::mutex> lock(mutex_);
			pendingResize_ = false;
			for (const auto& entry : eventHandlers_)
				events.push_back(entry.handler);
			for (const auto& timer : timers_)
				timers.push_back(timer.handler);
			eventHandlers_.clear();
			timers_.clear();
		}
		for (auto* handler : events)
			handler->release();
		for (auto* handler : timers)
			handler->release();
	}

private:
	struct EventHandler
	{
		Steinberg::Linux::IEventHandler* handler = nullptr;
		Steinberg::Linux::FileDescriptor fd = -1;
	};

	struct Timer
	{
		Steinberg::Linux::ITimerHandler* handler = nullptr;
		std::chrono::milliseconds interval{1};
		std::chrono::steady_clock::time_point next;
	};

	std::mutex mutex_;
	int32 pendingWidth_ = 0;
	int32 pendingHeight_ = 0;
	bool pendingResize_ = false;
	std::vector<EventHandler> eventHandlers_;
	std::vector<Timer> timers_;
};

using GetFactoryProc = IPluginFactory* (*)();
using ModuleEntryProc = bool (*)(void*);
using ModuleExitProc = bool (*)();

struct SharedModule
{
	std::string path;
	void* handle = nullptr;
	ModuleEntryProc entry = nullptr;
	ModuleExitProc exit = nullptr;
	IPluginFactory* factory = nullptr;
	int refs = 0;
	bool entered = false;
	bool keepLoaded = false;
};

// The cache is allocated once and never destroyed. VST3 modules are kept
// mapped until the process exits once a caller asks for it: some plugins
// (notably ones with GUI or audio helper threads) crash in ModuleExit or
// dlclose even after every component has been released.
std::mutex& moduleMutex()
{
	static auto* mutex = new std::mutex;
	return *mutex;
}

std::map<std::string, SharedModule*>& moduleCache()
{
	static auto* cache = new std::map<std::string, SharedModule*>;
	return *cache;
}

class Module
{
public:
	~Module() { close(); }

	bool open(const std::string& path, bool keepLoaded, std::string& error)
	{
		std::lock_guard<std::mutex> lock(moduleMutex());
		auto& cache = moduleCache();
		auto it = cache.find(path);
		if (it != cache.end())
		{
			shared_ = it->second;
			shared_->refs++;
			if (keepLoaded)
				shared_->keepLoaded = true;
			keepLoaded_ = keepLoaded;
			return true;
		}

		auto* shared = new SharedModule;
		shared->path = path;
		shared->handle = dlopen(path.c_str(), RTLD_LAZY | RTLD_LOCAL);
		if (shared->handle == nullptr)
		{
			const char* reason = dlerror();
			error = "failed to load VST3 module";
			if (reason != nullptr)
				error += std::string(": ") + reason;
			delete shared;
			return false;
		}

		shared->entry = reinterpret_cast<ModuleEntryProc>(dlsym(shared->handle, "ModuleEntry"));
		shared->exit = reinterpret_cast<ModuleExitProc>(dlsym(shared->handle, "ModuleExit"));
		auto getFactory = reinterpret_cast<GetFactoryProc>(dlsym(shared->handle, "GetPluginFactory"));
		if (shared->entry == nullptr || shared->exit == nullptr || getFactory == nullptr)
		{
			error = "missing VST3 ModuleEntry, ModuleExit or GetPluginFactory entry point";
			dlclose(shared->handle);
			delete shared;
			return false;
		}

		if (!shared->entry(shared->handle))
		{
			error = "VST3 ModuleEntry failed";
			dlclose(shared->handle);
			delete shared;
			return false;
		}
		shared->entered = true;

		shared->factory = getFactory();
		if (shared->factory == nullptr)
		{
			shared->exit();
			dlclose(shared->handle);
			delete shared;
			error = "GetPluginFactory returned nullptr";
			return false;
		}

		shared->refs = 1;
		shared->keepLoaded = keepLoaded;
		cache[path] = shared;
		shared_ = shared;
		keepLoaded_ = keepLoaded;
		return true;
	}

	void close()
	{
		if (shared_ == nullptr)
			return;

		std::lock_guard<std::mutex> lock(moduleMutex());
		SharedModule* shared = shared_;
		shared_ = nullptr;
		if (shared->refs > 0)
			shared->refs--;
		if (keepLoaded_)
			shared->keepLoaded = true;
		if (shared->refs > 0 || shared->keepLoaded)
			return;

		auto& cache = moduleCache();
		auto it = cache.find(shared->path);
		if (it != cache.end() && it->second == shared)
			cache.erase(it);

		if (shared->factory != nullptr)
		{
			shared->factory->release();
			shared->factory = nullptr;
		}
		if (shared->entered && shared->exit != nullptr)
		{
			shared->exit();
			shared->entered = false;
		}
		if (shared->handle != nullptr)
		{
			dlclose(shared->handle);
			shared->handle = nullptr;
		}
		delete shared;
	}

	IPluginFactory* factory() const { return shared_ != nullptr ? shared_->factory : nullptr; }

private:
	SharedModule* shared_ = nullptr;
	bool keepLoaded_ = false;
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
                   bool debug, bool keepAlive, JsonWriter& json, std::string& error)
{
	auto host = std::make_unique<HostApplication>();
	auto handler = std::make_unique<HostComponentHandler>();
	IPluginFactory* factory = module.factory();

	IComponent* component = nullptr;
	if (factory->createInstance(classInfo.cid, IComponent_iid, reinterpret_cast<void**>(&component)) !=
	        kResultOk ||
	    component == nullptr)
	{
		error = "failed to create component instance";
		return false;
	}
	if (component->initialize(static_cast<IHostApplication*>(host.get())) != kResultOk)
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
			if (controller != nullptr && controller->initialize(static_cast<IHostApplication*>(host.get())) != kResultOk)
			{
				controller->release();
				controller = nullptr;
			}
		}
	}

	if (controller != nullptr)
		controller->setComponentHandler(handler.get());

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

	bool floatProcessing = false;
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
		floatProcessing = processor->canProcessSampleSize(kSample32) == kResultOk;
		doubleProcessing = processor->canProcessSampleSize(kSample64) == kResultOk;
		processor->release();
	}
	json.key("floatProcessing");
	json.boolean(floatProcessing);
	json.key("doubleProcessing");
	json.boolean(doubleProcessing);

	if (controller != nullptr)
	{
		writeParameters(json, controller);
		writePrograms(json, controller);
	}
	// Do not call createView() just to discover whether an editor exists.
	// Some plugins start GUI threads or timers there and crash when the
	// view is released without a host frame. The probe therefore reports no
	// editor; Open() reports whether a controller is available and the GUI
	// host creates the view only when -gui is requested.
	json.key("hasEditor");
	json.boolean(false);
	json.endObject();

	if (keepAlive)
	{
		// Short-lived probe processes keep the whole object graph alive
		// until the process exits. Some plugins leave helper threads behind
		// which then access a controller or component that was already
		// destroyed.
		host.release();
		handler.release();
		debugLine(debug, "component kept alive: " + fixedString(classInfo.name, sizeof(classInfo.name)));
		return true;
	}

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

bool probe(const std::string& path, bool debug, bool keepLoaded, bool keepAlive,
           std::string& output, std::string& error)
{
	Module module;
	if (!module.open(path, keepLoaded, error))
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
		if (!describeClass(module, info, debug, keepAlive, json, classError))
		{
			if (described == 0)
				error = classError;
			debugLine(debug, "skipping class: " + classError);
			continue;
		}
		described++;
	}
	json.endArray();

	if (factory2 != nullptr && !keepLoaded)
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

// ---------------------------------------------------------------------------
// Audio processing instance

class ParamValueQueue final : public IParamValueQueue
{
public:
	explicit ParamValueQueue(ParamID id) : id_(id) {}

	tresult PLUGIN_API queryInterface(const TUID iid, void** obj) override
	{
		if (sameIID(iid, FUnknown_iid) || sameIID(iid, IParamValueQueue_iid))
		{
			*obj = this;
			addRef();
			return kResultOk;
		}
		*obj = nullptr;
		return kNoInterface;
	}

	// Parameter queues are owned by ParameterChanges and only valid for the
	// current process call. Returning a stable reference avoids requiring
	// plugins to release queues they receive from the host.
	uint32 PLUGIN_API addRef() override { return 1; }
	uint32 PLUGIN_API release() override { return 1; }

	ParamID PLUGIN_API getParameterId() override { return id_; }
	int32 PLUGIN_API getPointCount() override { return static_cast<int32>(points_.size()); }

	tresult PLUGIN_API getPoint(int32 index, int32& sampleOffset, ParamValue& value) override
	{
		if (index < 0 || index >= static_cast<int32>(points_.size()))
			return kInvalidArgument;
		sampleOffset = points_[index].offset;
		value = points_[index].value;
		return kResultOk;
	}

	tresult PLUGIN_API addPoint(int32 sampleOffset, ParamValue value, int32& index) override
	{
		index = static_cast<int32>(points_.size());
		points_.push_back({sampleOffset, value});
		return kResultOk;
	}

	void clear() { points_.clear(); }

private:
	struct Point
	{
		int32 offset;
		ParamValue value;
	};

	ParamID id_;
	std::vector<Point> points_;
};

class ParameterChanges final : public IParameterChanges
{
public:
	ParameterChanges() { queues_.reserve(64); }
	~ParameterChanges() { clear(); }

	tresult PLUGIN_API queryInterface(const TUID iid, void** obj) override
	{
		if (sameIID(iid, FUnknown_iid) || sameIID(iid, IParameterChanges_iid))
		{
			*obj = this;
			addRef();
			return kResultOk;
		}
		*obj = nullptr;
		return kNoInterface;
	}

	// ParameterChanges is a host-owned object that lives for the duration of
	// the VST3 instance. Plugins must not destroy it.
	uint32 PLUGIN_API addRef() override { return 1; }
	uint32 PLUGIN_API release() override { return 1; }

	int32 PLUGIN_API getParameterCount() override { return static_cast<int32>(queues_.size()); }

	IParamValueQueue* PLUGIN_API getParameterData(int32 index) override
	{
		if (index < 0 || index >= static_cast<int32>(queues_.size()))
			return nullptr;
		return queues_[index];
	}

	IParamValueQueue* PLUGIN_API addParameterData(const ParamID& id, int32& index) override
	{
		for (int32 i = 0; i < static_cast<int32>(queues_.size()); i++)
		{
			if (queues_[i]->getParameterId() == id)
			{
				index = i;
				return queues_[i];
			}
		}
		auto* queue = new ParamValueQueue(id);
		queues_.push_back(queue);
		index = static_cast<int32>(queues_.size()) - 1;
		return queue;
	}

	void clear()
	{
		for (auto* queue : queues_)
			delete queue;
		queues_.clear();
	}

private:
	std::vector<ParamValueQueue*> queues_;
};

class EventList final : public IEventList
{
public:
	EventList()
	{
		events_.reserve(1024);
		data_.reserve(16);
		dataIndex_.reserve(1024);
	}

	tresult PLUGIN_API queryInterface(const TUID iid, void** obj) override
	{
		if (sameIID(iid, FUnknown_iid) || sameIID(iid, IEventList_iid))
		{
			*obj = this;
			addRef();
			return kResultOk;
		}
		*obj = nullptr;
		return kNoInterface;
	}

	// EventList is host-owned and valid for the current process call.
	uint32 PLUGIN_API addRef() override { return 1; }
	uint32 PLUGIN_API release() override { return 1; }

	int32 PLUGIN_API getEventCount() override { return static_cast<int32>(events_.size()); }

	tresult PLUGIN_API getEvent(int32 index, Event& event) override
	{
		if (index < 0 || index >= static_cast<int32>(events_.size()))
			return kInvalidArgument;
		event = events_[index];
		if (event.type == Event::kDataEvent)
		{
			const int32 dataIndex = dataIndex_[index];
			if (dataIndex >= 0)
			{
				event.data.bytes = data_[dataIndex].data();
				event.data.size = static_cast<uint32>(data_[dataIndex].size());
			}
			else
			{
				event.data.bytes = nullptr;
				event.data.size = 0;
			}
		}
		return kResultOk;
	}

	tresult PLUGIN_API addEvent(Event& event) override
	{
		int32 dataIndex = -1;
		if (event.type == Event::kDataEvent && event.data.bytes != nullptr && event.data.size > 0)
		{
			const auto* begin = event.data.bytes;
			data_.emplace_back(begin, begin + event.data.size);
			dataIndex = static_cast<int32>(data_.size()) - 1;
		}
		events_.push_back(event);
		dataIndex_.push_back(dataIndex);
		return kResultOk;
	}

	void clear()
	{
		events_.clear();
		data_.clear();
		dataIndex_.clear();
	}

private:
	std::vector<Event> events_;
	std::vector<std::vector<uint8_t>> data_;
	std::vector<int32> dataIndex_;
};

struct BusLayout
{
	int32 index = 0;
	int32 channels = 0;
};

struct OutputEvent
{
	uint32 frame = 0;
	uint32 size = 0;
	std::array<uint8_t, PW_VST3_EVENT_DATA_SIZE> data{};
};

int hexDigit(char c)
{
	if (c >= '0' && c <= '9')
		return c - '0';
	if (c >= 'a' && c <= 'f')
		return c - 'a' + 10;
	if (c >= 'A' && c <= 'F')
		return c - 'A' + 10;
	return -1;
}

bool parseClassID(const char* text, TUID cid)
{
	if (text == nullptr || std::strlen(text) != 32)
		return false;
	for (int i = 0; i < 16; i++)
	{
		const int hi = hexDigit(text[i * 2]);
		const int lo = hexDigit(text[i * 2 + 1]);
		if (hi < 0 || lo < 0)
			return false;
		cid[i] = static_cast<char>((hi << 4) | lo);
	}
	return true;
}

class Instance
{
public:
	~Instance() { close(); }

	bool open(const std::string& path, const char* classID, bool debug, bool keepLoaded,
	          std::string& error)
	{
		debug_ = debug;
		if (!module_.open(path, keepLoaded, error))
			return false;
		debugLine(debug_, "module loaded: " + path);

		factory_ = module_.factory();
		IPluginFactory2* factory2 = nullptr;
		if (factory_->queryInterface(IPluginFactory2_iid, reinterpret_cast<void**>(&factory2)) !=
		        kResultOk ||
		    factory2 == nullptr)
			factory2 = nullptr;

		TUID wanted = {};
		const bool hasWanted = classID != nullptr && classID[0] != 0;
		if (hasWanted && !parseClassID(classID, wanted))
		{
			if (factory2 != nullptr)
				factory2->release();
			error = "invalid VST3 class ID";
			return false;
		}

		bool found = false;
		int32 matches = 0;
		PClassInfo2 selected = {};
		const int32 classCount = factory_->countClasses();
		for (int32 index = 0; index < classCount; index++)
		{
			PClassInfo2 info;
			PFactoryInfo factoryInfo;
			if (!getClassInfo(factory_, factory2, index, info, factoryInfo))
				continue;
			if (std::strcmp(info.category, kVstAudioEffectClass) != 0)
				continue;
			if (hasWanted)
			{
				if (sameIID(info.cid, wanted))
				{
					selected = info;
					found = true;
					break;
				}
				continue;
			}
			if (matches == 0)
				selected = info;
			matches++;
		}
		if (factory2 != nullptr)
			factory2->release();
		if (hasWanted && !found)
		{
			error = "VST3 audio module class not found";
			return false;
		}
		if (!hasWanted && matches == 0)
		{
			error = "module exposes no usable audio module classes";
			return false;
		}
		if (!hasWanted && matches > 1)
		{
			error = "module exposes multiple audio module classes; use a class ID";
			return false;
		}
		classInfo_ = selected;

		if (factory_->createInstance(classInfo_.cid, IComponent_iid,
		                             reinterpret_cast<void**>(&component_)) != kResultOk ||
		    component_ == nullptr)
		{
			error = "failed to create component instance";
			return false;
		}
		if (component_->initialize(static_cast<IHostApplication*>(&host_)) != kResultOk)
		{
			error = "failed to initialize component";
			close();
			return false;
		}
		componentInitialized_ = true;

		if (component_->queryInterface(IEditController_iid, reinterpret_cast<void**>(&controller_)) ==
		        kResultOk &&
		    controller_ != nullptr)
		{
			controllerIsComponent_ = true;
			controllerInitialized_ = true;
		}
		else
		{
			controller_ = nullptr;
			TUID controllerCID = {};
			if (component_->getControllerClassId(controllerCID) == kResultOk)
			{
				if (factory_->createInstance(controllerCID, IEditController_iid,
				                             reinterpret_cast<void**>(&controller_)) != kResultOk)
					controller_ = nullptr;
				if (controller_ != nullptr &&
				    controller_->initialize(static_cast<IHostApplication*>(&host_)) != kResultOk)
				{
					controller_->release();
					controller_ = nullptr;
				}
				else if (controller_ != nullptr)
				{
					controllerInitialized_ = true;
				}
			}
		}

		handler_.setPerformEditCallback(&Instance::performEditThunk, this);
		if (controller_ != nullptr)
			controller_->setComponentHandler(&handler_);

		if (controller_ != nullptr && !controllerIsComponent_ &&
		    component_->queryInterface(IConnectionPoint_iid, reinterpret_cast<void**>(&componentCP_)) ==
		        kResultOk &&
		    controller_->queryInterface(IConnectionPoint_iid, reinterpret_cast<void**>(&controllerCP_)) ==
		        kResultOk &&
		    componentCP_ != nullptr && controllerCP_ != nullptr)
		{
			componentCP_->connect(controllerCP_);
			controllerCP_->connect(componentCP_);
		}
		else
		{
			if (componentCP_ != nullptr)
			{
				componentCP_->release();
				componentCP_ = nullptr;
			}
			if (controllerCP_ != nullptr)
			{
				controllerCP_->release();
				controllerCP_ = nullptr;
			}
		}

		if (component_->queryInterface(IAudioProcessor_iid, reinterpret_cast<void**>(&processor_)) !=
		        kResultOk ||
		    processor_ == nullptr)
		{
			error = "component does not implement IAudioProcessor";
			close();
			return false;
		}

		if (controller_ != nullptr)
		{
			IMidiMapping* mapping = nullptr;
			if (controller_->queryInterface(IMidiMapping_iid, reinterpret_cast<void**>(&mapping)) ==
			        kResultOk &&
			    mapping != nullptr)
				midiMapping_ = mapping;
		}

		floatProcessing_ = processor_->canProcessSampleSize(kSample32) == kResultOk;
		doubleProcessing_ = processor_->canProcessSampleSize(kSample64) == kResultOk;

		readBuses(kAudio, kInput, audioInBuses_, totalAudioInputs_);
		readBuses(kAudio, kOutput, audioOutBuses_, totalAudioOutputs_);
		hasEventInput_ = component_->getBusCount(kEvent, kInput) > 0;
		hasEventOutput_ = component_->getBusCount(kEvent, kOutput) > 0;

		prepareBuses(audioInBuses_, audioInBuffers_, inPtrsFloat_, inPtrsDouble_);
		prepareBuses(audioOutBuses_, audioOutBuffers_, outPtrsFloat_, outPtrsDouble_);
		outEvents_.reserve(256);

		debugLine(debug_, "instance ready: " + fixedString(classInfo_.name, sizeof(classInfo_.name)));
		return true;
	}

	void close()
	{
		destroyView();
		deactivate();
		handler_.setPerformEditCallback(nullptr, nullptr);
		{
			std::lock_guard<std::mutex> lock(parameterMutex_);
			pendingParameters_.clear();
		}

		if (midiMapping_ != nullptr)
		{
			midiMapping_->release();
			midiMapping_ = nullptr;
		}
		if (controllerCP_ != nullptr && componentCP_ != nullptr)
		{
			controllerCP_->disconnect(componentCP_);
			componentCP_->disconnect(controllerCP_);
		}
		if (controllerCP_ != nullptr)
		{
			controllerCP_->release();
			controllerCP_ = nullptr;
		}
		if (componentCP_ != nullptr)
		{
			componentCP_->release();
			componentCP_ = nullptr;
		}
		if (processor_ != nullptr)
		{
			processor_->release();
			processor_ = nullptr;
		}
		if (component_ != nullptr && componentInitialized_)
		{
			component_->terminate();
			componentInitialized_ = false;
		}
		if (controller_ != nullptr && !controllerIsComponent_ && controllerInitialized_)
		{
			controller_->terminate();
			controllerInitialized_ = false;
		}
		if (controller_ != nullptr)
		{
			controller_->release();
			controller_ = nullptr;
		}
		if (component_ != nullptr)
		{
			component_->release();
			component_ = nullptr;
		}
	}

	bool activate(double sampleRate, int32 maxFrames, int32 sampleSize, std::string& error)
	{
		if (sampleRate <= 0 || maxFrames <= 0)
		{
			error = "invalid VST3 process setup";
			return false;
		}
		if (sampleSize == kSample32 && !floatProcessing_)
		{
			error = "plugin does not support float32 processing";
			return false;
		}
		if (sampleSize == kSample64 && !doubleProcessing_)
		{
			error = "plugin does not support float64 processing";
			return false;
		}
		if (sampleSize != kSample32 && sampleSize != kSample64)
		{
			error = "invalid VST3 sample size";
			return false;
		}
		if (processor_ == nullptr || component_ == nullptr)
		{
			error = "plugin is not open";
			return false;
		}

		deactivate();

		ProcessSetup setup = {};
		setup.processMode = kRealtime;
		setup.symbolicSampleSize = sampleSize;
		setup.maxSamplesPerBlock = maxFrames;
		setup.sampleRate = sampleRate;
		if (processor_->setupProcessing(setup) != kResultOk)
		{
			error = "IAudioProcessor::setupProcessing failed";
			return false;
		}

		for (const auto& bus : audioInBuses_)
			component_->activateBus(kAudio, kInput, bus.index, true);
		for (const auto& bus : audioOutBuses_)
			component_->activateBus(kAudio, kOutput, bus.index, true);

		if (component_->setActive(true) != kResultOk)
		{
			deactivateBuses();
			error = "IComponent::setActive(true) failed";
			return false;
		}
		// setProcessing() is optional in practice. The VST3 SDK's own helper
		// classes return kNotImplemented, and plugins such as Surge still do
		// their processing-state bookkeeping before returning it.
		const tresult processingResult = processor_->setProcessing(true);
		if (processingResult != kResultOk && processingResult != kNotImplemented)
		{
			component_->setActive(false);
			deactivateBuses();
			error = "IAudioProcessor::setProcessing(true) failed (" +
			        std::to_string(processingResult) + ")";
			return false;
		}

		sampleRate_ = sampleRate;
		maxFrames_ = maxFrames;
		sampleSize_ = sampleSize;
		processedSamples_ = 0;
		active_ = true;
		inputEvents_.clear();
		outputEvents_.clear();
		inputChanges_.clear();
		outputChanges_.clear();
		outEvents_.clear();
		return true;
	}

	void deactivate()
	{
		if (!active_)
			return;
		if (processor_ != nullptr)
			processor_->setProcessing(false);
		if (component_ != nullptr)
			component_->setActive(false);
		deactivateBuses();
		active_ = false;
	}

	bool processFloat(int32 frames, const float** inputs, int32 inputChannels,
	                  float** outputs, int32 outputChannels,
	                  const ::pw_vst3_midi_event* events, int32 eventCount,
	                  std::string& error)
	{
		if (sampleSize_ != kSample32)
		{
			error = "plugin is not activated for float32 processing";
			return false;
		}
		return processSamples(frames, inputs, inputChannels, outputs, outputChannels,
		                      events, eventCount, inPtrsFloat_, outPtrsFloat_, error);
	}

	bool processDouble(int32 frames, const double** inputs, int32 inputChannels,
	                   double** outputs, int32 outputChannels,
	                   const ::pw_vst3_midi_event* events, int32 eventCount,
	                   std::string& error)
	{
		if (sampleSize_ != kSample64)
		{
			error = "plugin is not activated for float64 processing";
			return false;
		}
		return processSamples(frames, inputs, inputChannels, outputs, outputChannels,
		                      events, eventCount, inPtrsDouble_, outPtrsDouble_, error);
	}

	int32 outputEventCount() const { return static_cast<int32>(outEvents_.size()); }

	bool outputEvent(int32 index, uint32& frame, const uint8_t*& data, uint32& size) const
	{
		if (index < 0 || index >= static_cast<int32>(outEvents_.size()))
			return false;
		const auto& event = outEvents_[index];
		frame = event.frame;
		data = event.data.data();
		size = event.size;
		return true;
	}

	int32 takeRestartFlags() { return handler_.takeRestartFlags(); }

	bool supportsFloat() const { return floatProcessing_; }
	bool supportsDouble() const { return doubleProcessing_; }
	int32 audioInputs() const { return totalAudioInputs_; }
	int32 audioOutputs() const { return totalAudioOutputs_; }
	bool hasMIDIInput() const { return hasEventInput_; }
	bool hasMIDIOutput() const { return hasEventOutput_; }

	int32 parameterCount() const
	{
		return controller_ != nullptr ? controller_->getParameterCount() : 0;
	}

	bool parameterInfo(int32 index, ParameterInfo& info) const
	{
		if (controller_ == nullptr || index < 0)
			return false;
		std::memset(&info, 0, sizeof(info));
		return controller_->getParameterInfo(index, info) == kResultOk;
	}

	bool parameterValue(ParamID id, ParamValue& value) const
	{
		if (controller_ == nullptr)
			return false;
		value = controller_->getParamNormalized(id);
		return true;
	}

	bool parameterSet(ParamID id, ParamValue value)
	{
		if (controller_ == nullptr)
			return false;
		// Update the controller immediately so the editor reflects host
		// automation, and queue the same value for the processor's next
		// process call.
		controller_->setParamNormalized(id, value);
		queueParameter(id, value);
		return true;
	}

	bool parameterToString(ParamID id, ParamValue value, std::string& text) const
	{
		if (controller_ == nullptr)
			return false;
		String128 display = {};
		if (controller_->getParamStringByValue(id, value, display) != kResultOk)
			return false;
		text = utf16String(display);
		return true;
	}

	bool hasEditor() const { return controller_ != nullptr; }

	bool createView(std::string& error)
	{
		if (view_ != nullptr)
			return true;
		if (controller_ == nullptr)
		{
			error = "plugin has no edit controller";
			return false;
		}

		view_ = controller_->createView(ViewType::kEditor);
		if (view_ == nullptr)
		{
			error = "plugin does not provide an editor";
			return false;
		}
		if (view_->isPlatformTypeSupported(kPlatformTypeX11EmbedWindowID) != kResultTrue)
		{
			view_->release();
			view_ = nullptr;
			error = "plugin editor does not support X11 embedding";
			return false;
		}

		view_->setFrame(&frame_);
		IPlugViewContentScaleSupport* scale = nullptr;
		if (view_->queryInterface(IPlugViewContentScaleSupport_iid,
		                          reinterpret_cast<void**>(&scale)) == kResultOk &&
		    scale != nullptr)
		{
			// X11 coordinates are physical pixels.
			scale->setContentScaleFactor(1.0f);
			scale->release();
		}
		debugLine(debug_, "editor view created: " +
		                      fixedString(classInfo_.name, sizeof(classInfo_.name)));
		return true;
	}

	void destroyView()
	{
		if (view_ == nullptr)
			return;
		if (viewAttached_)
		{
			view_->removed();
			viewAttached_ = false;
		}
		view_->setFrame(nullptr);
		view_->release();
		view_ = nullptr;
		frame_.clear();
		debugLine(debug_, "editor view destroyed: " +
		                      fixedString(classInfo_.name, sizeof(classInfo_.name)));
	}

	bool attachView(uint64_t parent, std::string& error)
	{
		if (view_ == nullptr)
		{
			error = "plugin editor view is not created";
			return false;
		}
		if (viewAttached_)
		{
			error = "plugin editor view is already attached";
			return false;
		}
		void* handle = reinterpret_cast<void*>(static_cast<uintptr_t>(parent));
		if (view_->attached(handle, kPlatformTypeX11EmbedWindowID) != kResultOk)
		{
			error = "plugin editor could not attach to the X11 window";
			return false;
		}
		viewAttached_ = true;
		return true;
	}

	void detachView()
	{
		if (view_ != nullptr && viewAttached_)
		{
			view_->removed();
			viewAttached_ = false;
		}
	}

	bool viewSize(int32& width, int32& height) const
	{
		if (view_ == nullptr)
			return false;
		ViewRect rect;
		if (view_->getSize(&rect) != kResultOk)
			return false;
		width = rect.right - rect.left;
		height = rect.bottom - rect.top;
		return width > 0 && height > 0;
	}

	bool viewCanResize() const
	{
		return view_ != nullptr && view_->canResize() == kResultTrue;
	}

	bool checkViewSize(int32& width, int32& height) const
	{
		if (view_ == nullptr || width <= 0 || height <= 0)
			return false;
		ViewRect rect(0, 0, width, height);
		view_->checkSizeConstraint(&rect);
		width = rect.right - rect.left;
		height = rect.bottom - rect.top;
		return width > 0 && height > 0;
	}

	bool viewOnSize(int32 width, int32 height, std::string& error)
	{
		if (view_ == nullptr)
		{
			error = "plugin editor view is not created";
			return false;
		}
		if (width <= 0 || height <= 0)
		{
			error = "invalid plugin editor size";
			return false;
		}
		ViewRect rect(0, 0, width, height);
		const tresult result = view_->onSize(&rect);
		if (result != kResultOk)
		{
			error = "plugin editor rejected its size";
			return false;
		}
		return true;
	}

	void viewFocus(bool focused)
	{
		if (view_ != nullptr)
			view_->onFocus(focused ? 1 : 0);
	}

	bool takeViewResize(int32& width, int32& height) { return frame_.takeResize(width, height); }
	int32 runLoopFDCount() { return frame_.fdCount(); }
	int32 runLoopFDs(int32* out, int32 capacity) { return frame_.fds(out, capacity); }
	void dispatchRunLoopFD(int32 fd) { frame_.dispatchFD(fd); }
	void pumpRunLoopTimers() { frame_.pumpTimers(); }

	bool infoJson(std::string& output, std::string& error) const
	{
		if (component_ == nullptr)
		{
			error = "VST3 instance is not open";
			return false;
		}

		JsonWriter json;
		json.beginObject();
		json.key("pluginName");
		json.string(fixedString(classInfo_.name, sizeof(classInfo_.name)));
		json.key("vendor");
		json.string(fixedString(classInfo_.vendor, sizeof(classInfo_.vendor)));
		json.key("version");
		json.string(fixedString(classInfo_.version, sizeof(classInfo_.version)));
		json.key("sdkVersion");
		json.string(fixedString(classInfo_.sdkVersion, sizeof(classInfo_.sdkVersion)));
		json.key("category");
		json.string(fixedString(classInfo_.category, sizeof(classInfo_.category)));
		json.key("subCategories");
		json.string(fixedString(classInfo_.subCategories, sizeof(classInfo_.subCategories)));
		json.key("uniqueID");
		json.string(classIDString(classInfo_.cid));
		json.key("classFlags");
		json.number(static_cast<uint32_t>(classInfo_.classFlags));
		json.key("inputs");
		json.number(static_cast<int64_t>(totalAudioInputs_));
		json.key("outputs");
		json.number(static_cast<int64_t>(totalAudioOutputs_));
		json.key("midiInputChannels");
		json.number(static_cast<int64_t>(busChannels(component_, kEvent, kInput)));
		json.key("midiOutputChannels");
		json.number(static_cast<int64_t>(busChannels(component_, kEvent, kOutput)));
		json.key("floatProcessing");
		json.boolean(floatProcessing_);
		json.key("doubleProcessing");
		json.boolean(doubleProcessing_);
		if (processor_ != nullptr)
		{
			json.key("latencySamples");
			json.number(processor_->getLatencySamples());
			json.key("tailSamples");
			json.number(processor_->getTailSamples());
		}
		json.key("hasEditor");
		json.boolean(hasEditor());
		json.endObject();
		output = json.str();
		return true;
	}

private:
	template <typename T>
	bool processSamples(int32 frames, const T** inputs, int32 inputChannels,
	                    T** outputs, int32 outputChannels,
	                    const ::pw_vst3_midi_event* events, int32 eventCount,
	                    std::vector<std::vector<T*>>& inPtrs,
	                    std::vector<std::vector<T*>>& outPtrs, std::string& error)
	{
		if (!active_ || processor_ == nullptr)
		{
			error = "plugin is not active";
			return false;
		}
		if (frames <= 0 || frames > maxFrames_)
		{
			error = "invalid VST3 block size";
			return false;
		}
		if (inputChannels != totalAudioInputs_ || outputChannels != totalAudioOutputs_)
		{
			error = "VST3 audio channel count changed";
			return false;
		}

		ProcessData data = {};
		data.processMode = kRealtime;
		data.symbolicSampleSize = sampleSize_;
		data.numSamples = frames;
		data.numInputs = static_cast<int32>(audioInBuses_.size());
		data.numOutputs = static_cast<int32>(audioOutBuses_.size());
		data.inputs = audioInBuffers_.empty() ? nullptr : audioInBuffers_.data();
		data.outputs = audioOutBuffers_.empty() ? nullptr : audioOutBuffers_.data();
		data.inputParameterChanges = &inputChanges_;
		// Some plugins (notably DPF-based ones) assert when the host does not
		// provide an output parameter list, even if they emit no changes.
		data.outputParameterChanges = &outputChanges_;
		data.inputEvents = hasEventInput_ ? &inputEvents_ : nullptr;
		data.outputEvents = hasEventOutput_ ? &outputEvents_ : nullptr;
		data.processContext = &context_;

		int32 offset = 0;
		for (size_t bus = 0; bus < audioInBuses_.size(); bus++)
		{
			const int32 channels = audioInBuses_[bus].channels;
			auto& buffer = audioInBuffers_[bus];
			buffer.numChannels = channels;
			buffer.silenceFlags = 0;
			if (channels <= 0)
			{
				buffer.channelBuffers32 = nullptr;
				buffer.channelBuffers64 = nullptr;
				continue;
			}
			for (int32 channel = 0; channel < channels; channel++)
				inPtrs[bus][channel] = const_cast<T*>(inputs[offset + channel]);
			if constexpr (sizeof(T) == sizeof(float))
				buffer.channelBuffers32 = reinterpret_cast<Sample32**>(inPtrs[bus].data());
			else
				buffer.channelBuffers64 = reinterpret_cast<Sample64**>(inPtrs[bus].data());
			offset += channels;
		}

		offset = 0;
		for (size_t bus = 0; bus < audioOutBuses_.size(); bus++)
		{
			const int32 channels = audioOutBuses_[bus].channels;
			auto& buffer = audioOutBuffers_[bus];
			buffer.numChannels = channels;
			buffer.silenceFlags = 0;
			if (channels <= 0)
			{
				buffer.channelBuffers32 = nullptr;
				buffer.channelBuffers64 = nullptr;
				continue;
			}
			for (int32 channel = 0; channel < channels; channel++)
				outPtrs[bus][channel] = outputs[offset + channel];
			if constexpr (sizeof(T) == sizeof(float))
				buffer.channelBuffers32 = reinterpret_cast<Sample32**>(outPtrs[bus].data());
			else
				buffer.channelBuffers64 = reinterpret_cast<Sample64**>(outPtrs[bus].data());
			offset += channels;
		}

		inputEvents_.clear();
		inputChanges_.clear();
		outputEvents_.clear();
		outputChanges_.clear();
		outEvents_.clear();
		updateContext();
		applyPendingParameters();
		fillInputEvents(events, eventCount, frames);

		const tresult result = processor_->process(data);
		if (result != kResultOk)
		{
			error = "IAudioProcessor::process failed";
			return false;
		}
		collectOutputEvents(frames);
		processedSamples_ += frames;
		return true;
	}

	void readBuses(MediaType type, BusDirection direction, std::vector<BusLayout>& buses,
	               int32& totalChannels)
	{
		buses.clear();
		totalChannels = 0;
		const int32 count = component_->getBusCount(type, direction);
		for (int32 index = 0; index < count; index++)
		{
			BusInfo info = {};
			BusLayout layout;
			layout.index = index;
			if (component_->getBusInfo(type, direction, index, info) == kResultOk)
				layout.channels = std::max<int32>(0, info.channelCount);
			buses.push_back(layout);
			totalChannels += layout.channels;
		}
	}

	void prepareBuses(const std::vector<BusLayout>& buses,
	                  std::vector<AudioBusBuffers>& buffers,
	                  std::vector<std::vector<float*>>& floatPtrs,
	                  std::vector<std::vector<double*>>& doublePtrs)
	{
		buffers.clear();
		floatPtrs.clear();
		doublePtrs.clear();
		buffers.resize(buses.size());
		floatPtrs.resize(buses.size());
		doublePtrs.resize(buses.size());
		for (size_t i = 0; i < buses.size(); i++)
		{
			if (buses[i].channels > 0)
			{
				floatPtrs[i].resize(buses[i].channels);
				doublePtrs[i].resize(buses[i].channels);
			}
		}
	}

	void deactivateBuses()
	{
		if (component_ == nullptr)
			return;
		for (const auto& bus : audioInBuses_)
			component_->activateBus(kAudio, kInput, bus.index, false);
		for (const auto& bus : audioOutBuses_)
			component_->activateBus(kAudio, kOutput, bus.index, false);
	}

	void updateContext()
	{
		context_ = {};
		context_.state = ProcessContext::kPlaying | ProcessContext::kContTimeValid |
		                 ProcessContext::kTempoValid | ProcessContext::kTimeSigValid |
		                 ProcessContext::kProjectTimeMusicValid | ProcessContext::kBarPositionValid;
		context_.sampleRate = sampleRate_;
		context_.projectTimeSamples = processedSamples_;
		context_.continousTimeSamples = processedSamples_;
		context_.tempo = 120.0;
		context_.timeSigNumerator = 4;
		context_.timeSigDenominator = 4;
		const double beats = sampleRate_ > 0 ? (static_cast<double>(processedSamples_) / sampleRate_) * 2.0 : 0.0;
		context_.projectTimeMusic = beats;
		context_.barPositionMusic = std::floor(beats / 4.0) * 4.0;
	}

	double ppqAt(int32 frame) const
	{
		if (sampleRate_ <= 0)
			return 0.0;
		const double samples = static_cast<double>(processedSamples_ + frame);
		return (samples / sampleRate_) * 2.0;
	}

	static void performEditThunk(void* context, ParamID id, ParamValue value)
	{
		static_cast<Instance*>(context)->queueParameter(id, value);
	}

	void queueParameter(ParamID id, ParamValue value)
	{
		std::lock_guard<std::mutex> lock(parameterMutex_);
		pendingParameters_[id] = value;
	}

	void applyPendingParameters()
	{
		std::map<ParamID, ParamValue> pending;
		{
			std::lock_guard<std::mutex> lock(parameterMutex_);
			pending.swap(pendingParameters_);
		}
		for (const auto& entry : pending)
		{
			int32 queueIndex = 0;
			IParamValueQueue* queue = inputChanges_.addParameterData(entry.first, queueIndex);
			if (queue == nullptr)
				continue;
			int32 pointIndex = 0;
			queue->addPoint(0, entry.second, pointIndex);
		}
	}

	void addParameterForMIDI(int16 channel, CtrlNumber controller, int32 frame, double value)
	{
		if (midiMapping_ == nullptr)
			return;
		ParamID id = 0;
		if (midiMapping_->getMidiControllerAssignment(0, channel, controller, id) != kResultOk)
			return;
		int32 queueIndex = 0;
		IParamValueQueue* queue = inputChanges_.addParameterData(id, queueIndex);
		if (queue == nullptr)
			return;
		int32 pointIndex = 0;
		queue->addPoint(frame, value, pointIndex);
	}

	void fillInputEvents(const ::pw_vst3_midi_event* events, int32 eventCount, int32 frames)
	{
		if (!hasEventInput_ || events == nullptr || eventCount <= 0)
			return;
		for (int32 i = 0; i < eventCount; i++)
		{
			const auto& event = events[i];
			if (event.size == 0 || event.size > PW_VST3_EVENT_DATA_SIZE)
				continue;
			int32 frame = static_cast<int32>(event.frame);
			if (frame < 0)
				frame = 0;
			if (frames > 0 && frame >= frames)
				frame = frames - 1;
			addMIDIEvent(event.data, event.size, frame);
		}
	}

	void addMIDIEvent(const uint8_t* data, uint32 size, int32 frame)
	{
		if (data == nullptr || size == 0)
			return;

		const uint8_t status = data[0];
		if (status == 0xF0)
		{
			Event event = {};
			event.busIndex = 0;
			event.sampleOffset = frame;
			event.ppqPosition = ppqAt(frame);
			event.flags = Event::kIsLive;
			event.type = Event::kDataEvent;
			event.data.size = size;
			event.data.type = DataEvent::kMidiSysEx;
			event.data.bytes = data;
			inputEvents_.addEvent(event);
			return;
		}
		if (status < 0x80 || status >= 0xF0)
			return;

		const int16 channel = status & 0x0F;
		const uint8_t kind = status & 0xF0;

		if (kind == 0x90 && size >= 3)
		{
			if (data[2] == 0)
			{
				addNoteOff(channel, data[1], 0.0f, frame);
				return;
			}
			Event event = {};
			event.busIndex = 0;
			event.sampleOffset = frame;
			event.ppqPosition = ppqAt(frame);
			event.flags = Event::kIsLive;
			event.type = Event::kNoteOnEvent;
			event.noteOn.channel = channel;
			event.noteOn.pitch = data[1];
			event.noteOn.tuning = 0.0f;
			event.noteOn.velocity = static_cast<float>(data[2]) / 127.0f;
			event.noteOn.length = 0;
			event.noteOn.noteId = -1;
			inputEvents_.addEvent(event);
			return;
		}
		if (kind == 0x80 && size >= 3)
		{
			addNoteOff(channel, data[1], static_cast<float>(data[2]) / 127.0f, frame);
			return;
		}
		if (kind == 0xA0 && size >= 3)
		{
			Event event = {};
			event.busIndex = 0;
			event.sampleOffset = frame;
			event.ppqPosition = ppqAt(frame);
			event.flags = Event::kIsLive;
			event.type = Event::kPolyPressureEvent;
			event.polyPressure.channel = channel;
			event.polyPressure.pitch = data[1];
			event.polyPressure.pressure = static_cast<float>(data[2]) / 127.0f;
			event.polyPressure.noteId = -1;
			inputEvents_.addEvent(event);
			addParameterForMIDI(channel, kCtrlPolyPressure, frame,
			                    static_cast<double>(data[2]) / 127.0);
			return;
		}
		if (kind == 0xB0 && size >= 3)
		{
			addParameterForMIDI(channel, static_cast<CtrlNumber>(data[1]), frame,
			                    static_cast<double>(data[2]) / 127.0);
			return;
		}
		if (kind == 0xC0 && size >= 2)
		{
			addParameterForMIDI(channel, kCtrlProgramChange, frame,
			                    static_cast<double>(data[1]) / 127.0);
			return;
		}
		if (kind == 0xD0 && size >= 2)
		{
			addParameterForMIDI(channel, kAfterTouch, frame,
			                    static_cast<double>(data[1]) / 127.0);
			return;
		}
		if (kind == 0xE0 && size >= 3)
		{
			const double bend = ((static_cast<int>(data[2]) << 7) | data[1]) / 16383.0;
			addParameterForMIDI(channel, kPitchBend, frame, bend);
		}
	}

	void addNoteOff(int16 channel, int16 pitch, float velocity, int32 frame)
	{
		Event event = {};
		event.busIndex = 0;
		event.sampleOffset = frame;
		event.ppqPosition = ppqAt(frame);
		event.flags = Event::kIsLive;
		event.type = Event::kNoteOffEvent;
		event.noteOff.channel = channel;
		event.noteOff.pitch = pitch;
		event.noteOff.velocity = velocity;
		event.noteOff.noteId = -1;
		event.noteOff.tuning = 0.0f;
		inputEvents_.addEvent(event);
	}

	void collectOutputEvents(int32 frames)
	{
		const int32 count = outputEvents_.getEventCount();
		for (int32 i = 0; i < count; i++)
		{
			Event event = {};
			if (outputEvents_.getEvent(i, event) != kResultOk)
				continue;
			OutputEvent out;
			if (!midiFromEvent(event, out, frames))
				continue;
			if (outEvents_.size() >= 256)
				break;
			outEvents_.push_back(out);
		}
	}

	bool midiFromEvent(const Event& event, OutputEvent& out, int32 frames)
	{
		uint8_t buffer[PW_VST3_EVENT_DATA_SIZE] = {};
		uint32 size = 0;

		switch (event.type)
		{
		case Event::kNoteOnEvent:
		{
			buffer[0] = static_cast<uint8_t>(0x90 | clampChannel(event.noteOn.channel));
			buffer[1] = static_cast<uint8_t>(event.noteOn.pitch & 0x7F);
			buffer[2] = velocityByte(event.noteOn.velocity);
			size = 3;
			break;
		}
		case Event::kNoteOffEvent:
		{
			buffer[0] = static_cast<uint8_t>(0x80 | clampChannel(event.noteOff.channel));
			buffer[1] = static_cast<uint8_t>(event.noteOff.pitch & 0x7F);
			buffer[2] = velocityByte(event.noteOff.velocity);
			size = 3;
			break;
		}
		case Event::kPolyPressureEvent:
		{
			buffer[0] = static_cast<uint8_t>(0xA0 | clampChannel(event.polyPressure.channel));
			buffer[1] = static_cast<uint8_t>(event.polyPressure.pitch & 0x7F);
			buffer[2] = velocityByte(event.polyPressure.pressure);
			size = 3;
			break;
		}
		case Event::kDataEvent:
		{
			if (event.data.bytes == nullptr)
				return false;
			size = std::min(event.data.size, static_cast<uint32>(sizeof(buffer)));
			std::memcpy(buffer, event.data.bytes, size);
			break;
		}
		case Event::kLegacyMIDICCOutEvent:
		{
			const auto& cc = event.midiCCOut;
			const uint8_t channel = static_cast<uint8_t>(std::clamp<int>(cc.channel, 0, 15));
			const uint8_t value = static_cast<uint8_t>(cc.value);
			const uint8_t value2 = static_cast<uint8_t>(cc.value2);
			if (cc.controlNumber == kCtrlPolyPressure)
			{
				buffer[0] = 0xA0 | channel;
				buffer[1] = value & 0x7F;
				buffer[2] = value2 & 0x7F;
				size = 3;
			}
			else if (cc.controlNumber == kPitchBend)
			{
				buffer[0] = 0xE0 | channel;
				buffer[1] = value & 0x7F;
				buffer[2] = value2 & 0x7F;
				size = 3;
			}
			else if (cc.controlNumber == kAfterTouch)
			{
				buffer[0] = 0xD0 | channel;
				buffer[1] = value & 0x7F;
				size = 2;
			}
			else if (cc.controlNumber == kCtrlProgramChange)
			{
				buffer[0] = 0xC0 | channel;
				buffer[1] = value & 0x7F;
				size = 2;
			}
			else
			{
				buffer[0] = 0xB0 | channel;
				buffer[1] = cc.controlNumber & 0x7F;
				buffer[2] = value & 0x7F;
				size = 3;
			}
			break;
		}
		default:
			return false;
		}

		if (size == 0)
			return false;
		int32 frame = event.sampleOffset;
		if (frame < 0)
			frame = 0;
		if (frames > 0 && frame >= frames)
			frame = frames - 1;
		out.frame = static_cast<uint32>(frame);
		out.size = std::min(size, static_cast<uint32>(sizeof(out.data)));
		std::memcpy(out.data.data(), buffer, out.size);
		return true;
	}

	static uint8_t clampChannel(int16 channel)
	{
		return static_cast<uint8_t>(std::clamp<int>(channel, 0, 15));
	}

	static uint8_t velocityByte(float velocity)
	{
		return static_cast<uint8_t>(std::clamp<int>(
		    static_cast<int>(std::lround(std::clamp(velocity, 0.0f, 1.0f) * 127.0f)), 0, 127));
	}

	Module module_;
	IPluginFactory* factory_ = nullptr;
	PClassInfo2 classInfo_ = {};
	HostApplication host_;
	HostComponentHandler handler_;
	PlugFrame frame_;
	IComponent* component_ = nullptr;
	IEditController* controller_ = nullptr;
	IPlugView* view_ = nullptr;
	bool viewAttached_ = false;
	IAudioProcessor* processor_ = nullptr;
	IConnectionPoint* componentCP_ = nullptr;
	IConnectionPoint* controllerCP_ = nullptr;
	IMidiMapping* midiMapping_ = nullptr;
	bool controllerIsComponent_ = false;
	bool componentInitialized_ = false;
	bool controllerInitialized_ = false;
	bool debug_ = false;

	std::vector<BusLayout> audioInBuses_;
	std::vector<BusLayout> audioOutBuses_;
	std::vector<AudioBusBuffers> audioInBuffers_;
	std::vector<AudioBusBuffers> audioOutBuffers_;
	std::vector<std::vector<float*>> inPtrsFloat_;
	std::vector<std::vector<float*>> outPtrsFloat_;
	std::vector<std::vector<double*>> inPtrsDouble_;
	std::vector<std::vector<double*>> outPtrsDouble_;
	int32 totalAudioInputs_ = 0;
	int32 totalAudioOutputs_ = 0;
	bool hasEventInput_ = false;
	bool hasEventOutput_ = false;

	EventList inputEvents_;
	EventList outputEvents_;
	ParameterChanges inputChanges_;
	ParameterChanges outputChanges_;
	ProcessContext context_ = {};
	std::vector<OutputEvent> outEvents_;

	std::mutex parameterMutex_;
	std::map<ParamID, ParamValue> pendingParameters_;

	bool floatProcessing_ = false;
	bool doubleProcessing_ = false;
	bool active_ = false;
	double sampleRate_ = 0.0;
	int32 maxFrames_ = 0;
	int32 sampleSize_ = kSample32;
	TSamples processedSamples_ = 0;
};


} // namespace

extern "C" int pw_vst3_probe(const char* path, int debug, int keep_loaded, int keep_alive,
                             char** out_json, char** out_error)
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
		if (!probe(path, debug != 0, keep_loaded != 0, keep_alive != 0, json, error))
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

struct pw_vst3_instance
{
	Instance impl;
};

namespace
{
void setError(char** out_error, const std::string& message)
{
	if (out_error != nullptr)
		*out_error = duplicateString(message);
}
} // namespace

extern "C" pw_vst3_instance* pw_vst3_instance_open(const char* module_path, const char* class_id,
                                                   int debug, int keep_loaded, char** out_error)
{
	if (out_error != nullptr)
		*out_error = nullptr;
	if (module_path == nullptr)
	{
		setError(out_error, "no VST3 module path given");
		return nullptr;
	}

	try
	{
		auto instance = std::make_unique<pw_vst3_instance>();
		std::string error;
		if (!instance->impl.open(module_path, class_id, debug != 0, keep_loaded != 0, error))
		{
			setError(out_error, error.empty() ? "failed to open VST3 instance" : error);
			return nullptr;
		}
		return instance.release();
	}
	catch (const std::exception& e)
	{
		setError(out_error, std::string("failed to open VST3 instance: ") + e.what());
		return nullptr;
	}
	catch (...)
	{
		setError(out_error, "failed to open VST3 instance with an unknown exception");
		return nullptr;
	}
}

extern "C" void pw_vst3_instance_close(pw_vst3_instance* instance)
{
	delete instance;
}

extern "C" int pw_vst3_instance_supports_float(pw_vst3_instance* instance)
{
	return instance != nullptr && instance->impl.supportsFloat() ? 1 : 0;
}

extern "C" int pw_vst3_instance_supports_double(pw_vst3_instance* instance)
{
	return instance != nullptr && instance->impl.supportsDouble() ? 1 : 0;
}

extern "C" int pw_vst3_instance_has_midi_input(pw_vst3_instance* instance)
{
	return instance != nullptr && instance->impl.hasMIDIInput() ? 1 : 0;
}

extern "C" int pw_vst3_instance_has_midi_output(pw_vst3_instance* instance)
{
	return instance != nullptr && instance->impl.hasMIDIOutput() ? 1 : 0;
}

extern "C" int32_t pw_vst3_instance_audio_inputs(pw_vst3_instance* instance)
{
	return instance != nullptr ? instance->impl.audioInputs() : 0;
}

extern "C" int32_t pw_vst3_instance_audio_outputs(pw_vst3_instance* instance)
{
	return instance != nullptr ? instance->impl.audioOutputs() : 0;
}

extern "C" int pw_vst3_instance_has_editor(pw_vst3_instance* instance)
{
	return instance != nullptr && instance->impl.hasEditor() ? 1 : 0;
}

extern "C" int pw_vst3_instance_create_view(pw_vst3_instance* instance, char** out_error)
{
	if (out_error != nullptr)
		*out_error = nullptr;
	if (instance == nullptr)
	{
		setError(out_error, "invalid VST3 instance");
		return 0;
	}
	try
	{
		std::string error;
		if (!instance->impl.createView(error))
		{
			setError(out_error, error);
			return 0;
		}
		return 1;
	}
	catch (const std::exception& e)
	{
		setError(out_error, std::string("failed to create VST3 editor: ") + e.what());
		return 0;
	}
	catch (...)
	{
		setError(out_error, "failed to create VST3 editor with an unknown exception");
		return 0;
	}
}

extern "C" void pw_vst3_instance_destroy_view(pw_vst3_instance* instance)
{
	if (instance != nullptr)
		instance->impl.destroyView();
}

extern "C" int pw_vst3_instance_view_size(pw_vst3_instance* instance, int32_t* width,
                                           int32_t* height)
{
	if (instance == nullptr)
		return 0;
	int32 w = 0;
	int32 h = 0;
	if (!instance->impl.viewSize(w, h))
		return 0;
	if (width != nullptr)
		*width = w;
	if (height != nullptr)
		*height = h;
	return 1;
}

extern "C" int pw_vst3_instance_view_can_resize(pw_vst3_instance* instance)
{
	return instance != nullptr && instance->impl.viewCanResize() ? 1 : 0;
}

extern "C" int pw_vst3_instance_view_check_size(pw_vst3_instance* instance, int32_t* width,
                                                 int32_t* height)
{
	if (instance == nullptr || width == nullptr || height == nullptr)
		return 0;
	int32 w = *width;
	int32 h = *height;
	if (!instance->impl.checkViewSize(w, h))
		return 0;
	*width = w;
	*height = h;
	return 1;
}

extern "C" int pw_vst3_instance_view_attach(pw_vst3_instance* instance, uint64_t parent,
                                             char** out_error)
{
	if (out_error != nullptr)
		*out_error = nullptr;
	if (instance == nullptr)
	{
		setError(out_error, "invalid VST3 instance");
		return 0;
	}
	try
	{
		std::string error;
		if (!instance->impl.attachView(parent, error))
		{
			setError(out_error, error);
			return 0;
		}
		return 1;
	}
	catch (const std::exception& e)
	{
		setError(out_error, std::string("failed to attach VST3 editor: ") + e.what());
		return 0;
	}
	catch (...)
	{
		setError(out_error, "failed to attach VST3 editor with an unknown exception");
		return 0;
	}
}

extern "C" void pw_vst3_instance_view_detach(pw_vst3_instance* instance)
{
	if (instance != nullptr)
		instance->impl.detachView();
}

extern "C" int pw_vst3_instance_view_on_size(pw_vst3_instance* instance, int32_t width,
                                              int32_t height, char** out_error)
{
	if (out_error != nullptr)
		*out_error = nullptr;
	if (instance == nullptr)
	{
		setError(out_error, "invalid VST3 instance");
		return 0;
	}
	try
	{
		std::string error;
		if (!instance->impl.viewOnSize(width, height, error))
		{
			setError(out_error, error);
			return 0;
		}
		return 1;
	}
	catch (const std::exception& e)
	{
		setError(out_error, std::string("failed to resize VST3 editor: ") + e.what());
		return 0;
	}
	catch (...)
	{
		setError(out_error, "failed to resize VST3 editor with an unknown exception");
		return 0;
	}
}

extern "C" void pw_vst3_instance_view_focus(pw_vst3_instance* instance, int focused)
{
	if (instance != nullptr)
		instance->impl.viewFocus(focused != 0);
}

extern "C" int pw_vst3_instance_take_view_resize(pw_vst3_instance* instance, int32_t* width,
                                                  int32_t* height)
{
	if (instance == nullptr)
		return 0;
	int32 w = 0;
	int32 h = 0;
	if (!instance->impl.takeViewResize(w, h))
		return 0;
	if (width != nullptr)
		*width = w;
	if (height != nullptr)
		*height = h;
	return 1;
}

extern "C" int32_t pw_vst3_instance_runloop_fd_count(pw_vst3_instance* instance)
{
	return instance != nullptr ? instance->impl.runLoopFDCount() : 0;
}

extern "C" int32_t pw_vst3_instance_runloop_fds(pw_vst3_instance* instance, int32_t* fds,
                                                 int32_t capacity)
{
	return instance != nullptr ? instance->impl.runLoopFDs(fds, capacity) : 0;
}

extern "C" void pw_vst3_instance_runloop_dispatch_fd(pw_vst3_instance* instance, int32_t fd)
{
	if (instance != nullptr)
		instance->impl.dispatchRunLoopFD(fd);
}

extern "C" void pw_vst3_instance_runloop_pump_timers(pw_vst3_instance* instance)
{
	if (instance != nullptr)
		instance->impl.pumpRunLoopTimers();
}

static void copyTextBuffer(char* out, uint32_t capacity, const std::string& text)
{
	if (out == nullptr || capacity == 0)
		return;
	const size_t size = std::min<size_t>(text.size(), capacity - 1);
	std::memcpy(out, text.data(), size);
	out[size] = '\0';
}

extern "C" int32_t pw_vst3_instance_param_count(pw_vst3_instance* instance)
{
	return instance != nullptr ? instance->impl.parameterCount() : 0;
}

extern "C" int pw_vst3_instance_param_info(pw_vst3_instance* instance, int32_t index,
                                            pw_vst3_param_info* info)
{
	if (instance == nullptr || info == nullptr)
		return 0;
	ParameterInfo parameter;
	if (!instance->impl.parameterInfo(index, parameter))
		return 0;
	std::memset(info, 0, sizeof(*info));
	info->id = static_cast<uint32_t>(parameter.id);
	info->flags = static_cast<int32_t>(parameter.flags);
	info->step_count = parameter.stepCount;
	info->default_normalized = parameter.defaultNormalizedValue;
	copyTextBuffer(info->name, sizeof(info->name), utf16String(parameter.title));
	copyTextBuffer(info->short_name, sizeof(info->short_name), utf16String(parameter.shortTitle));
	copyTextBuffer(info->unit, sizeof(info->unit), utf16String(parameter.units));
	return 1;
}

extern "C" int pw_vst3_instance_param_value(pw_vst3_instance* instance, uint32_t id,
                                            double* value)
{
	if (instance == nullptr || value == nullptr)
		return 0;
	ParamValue normalized = 0.0;
	if (!instance->impl.parameterValue(static_cast<ParamID>(id), normalized))
		return 0;
	*value = normalized;
	return 1;
}

extern "C" int pw_vst3_instance_param_set(pw_vst3_instance* instance, uint32_t id,
                                           double value)
{
	if (instance == nullptr)
		return 0;
	if (value < 0.0)
		value = 0.0;
	if (value > 1.0)
		value = 1.0;
	return instance->impl.parameterSet(static_cast<ParamID>(id), value) ? 1 : 0;
}

extern "C" int pw_vst3_instance_param_to_string(pw_vst3_instance* instance, uint32_t id,
                                                 double value, char* out, uint32_t capacity)
{
	if (instance == nullptr || out == nullptr || capacity == 0)
		return 0;
	std::string text;
	if (!instance->impl.parameterToString(static_cast<ParamID>(id), value, text))
		return 0;
	copyTextBuffer(out, capacity, text);
	return 1;
}

extern "C" int pw_vst3_instance_info(pw_vst3_instance* instance, char** out_json, char** out_error)
{
	if (out_json != nullptr)
		*out_json = nullptr;
	if (out_error != nullptr)
		*out_error = nullptr;
	if (instance == nullptr)
	{
		setError(out_error, "invalid VST3 instance");
		return 0;
	}

	try
	{
		std::string json;
		std::string error;
		if (!instance->impl.infoJson(json, error))
		{
			setError(out_error, error);
			return 0;
		}
		if (out_json != nullptr)
			*out_json = duplicateString(json);
		return 1;
	}
	catch (const std::exception& e)
	{
		setError(out_error, std::string("VST3 instance info failed: ") + e.what());
		return 0;
	}
	catch (...)
	{
		setError(out_error, "VST3 instance info failed with an unknown exception");
		return 0;
	}
}

extern "C" int pw_vst3_instance_activate(pw_vst3_instance* instance, double sample_rate,
                                         int32_t max_frames, int32_t symbolic_sample_size,
                                         char** out_error)
{
	if (out_error != nullptr)
		*out_error = nullptr;
	if (instance == nullptr)
	{
		setError(out_error, "invalid VST3 instance");
		return 0;
	}

	try
	{
		std::string error;
		if (!instance->impl.activate(sample_rate, max_frames, symbolic_sample_size, error))
		{
			setError(out_error, error);
			return 0;
		}
		return 1;
	}
	catch (const std::exception& e)
	{
		setError(out_error, std::string("failed to activate VST3 instance: ") + e.what());
		return 0;
	}
	catch (...)
	{
		setError(out_error, "failed to activate VST3 instance with an unknown exception");
		return 0;
	}
}

extern "C" void pw_vst3_instance_deactivate(pw_vst3_instance* instance)
{
	if (instance != nullptr)
		instance->impl.deactivate();
}

extern "C" int pw_vst3_instance_process_f32(pw_vst3_instance* instance, int32_t frames,
                                            const float** inputs, int32_t input_channels,
                                            float** outputs, int32_t output_channels,
                                            const pw_vst3_midi_event* events, int32_t event_count,
                                            char** out_error)
{
	if (out_error != nullptr)
		*out_error = nullptr;
	if (instance == nullptr)
	{
		setError(out_error, "invalid VST3 instance");
		return 0;
	}
	if (input_channels > 0 && inputs == nullptr)
	{
		setError(out_error, "missing VST3 audio input buffers");
		return 0;
	}
	if (output_channels > 0 && outputs == nullptr)
	{
		setError(out_error, "missing VST3 audio output buffers");
		return 0;
	}

	try
	{
		std::string error;
		if (!instance->impl.processFloat(frames, inputs, input_channels, outputs, output_channels,
		                                 events, event_count, error))
		{
			setError(out_error, error);
			return 0;
		}
		return 1;
	}
	catch (const std::exception& e)
	{
		setError(out_error, std::string("VST3 process failed: ") + e.what());
		return 0;
	}
	catch (...)
	{
		setError(out_error, "VST3 process failed with an unknown exception");
		return 0;
	}
}

extern "C" int pw_vst3_instance_process_f64(pw_vst3_instance* instance, int32_t frames,
                                            const double** inputs, int32_t input_channels,
                                            double** outputs, int32_t output_channels,
                                            const pw_vst3_midi_event* events, int32_t event_count,
                                            char** out_error)
{
	if (out_error != nullptr)
		*out_error = nullptr;
	if (instance == nullptr)
	{
		setError(out_error, "invalid VST3 instance");
		return 0;
	}
	if (input_channels > 0 && inputs == nullptr)
	{
		setError(out_error, "missing VST3 audio input buffers");
		return 0;
	}
	if (output_channels > 0 && outputs == nullptr)
	{
		setError(out_error, "missing VST3 audio output buffers");
		return 0;
	}

	try
	{
		std::string error;
		if (!instance->impl.processDouble(frames, inputs, input_channels, outputs, output_channels,
		                                  events, event_count, error))
		{
			setError(out_error, error);
			return 0;
		}
		return 1;
	}
	catch (const std::exception& e)
	{
		setError(out_error, std::string("VST3 process failed: ") + e.what());
		return 0;
	}
	catch (...)
	{
		setError(out_error, "VST3 process failed with an unknown exception");
		return 0;
	}
}

extern "C" int32_t pw_vst3_instance_output_event_count(pw_vst3_instance* instance)
{
	return instance != nullptr ? instance->impl.outputEventCount() : 0;
}

extern "C" int pw_vst3_instance_output_event(pw_vst3_instance* instance, int32_t index,
                                             uint32_t* frame, const uint8_t** data, uint32_t* size)
{
	if (instance == nullptr)
		return 0;
	uint32 eventFrame = 0;
	const uint8_t* eventData = nullptr;
	uint32 eventSize = 0;
	if (!instance->impl.outputEvent(index, eventFrame, eventData, eventSize))
		return 0;
	if (frame != nullptr)
		*frame = eventFrame;
	if (data != nullptr)
		*data = eventData;
	if (size != nullptr)
		*size = eventSize;
	return 1;
}

extern "C" int32_t pw_vst3_instance_take_restart_flags(pw_vst3_instance* instance)
{
	return instance != nullptr ? instance->impl.takeRestartFlags() : 0;
}
