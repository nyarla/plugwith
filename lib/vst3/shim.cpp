// C++ host-side core of lib/vst3.
//
// The VST3 interfaces are C++ classes, so they can not be used from cgo
// directly. This file owns all interaction with the SDK: it loads a module,
// instantiates a selected audio module class, exposes its buses, parameters,
// programs, state and editor view, and translates raw MIDI messages to and
// from VST3 events. It also owns the IPlugView / IPlugFrame / Linux IRunLoop
// objects used by the X11 editor.
//
// The VST3 interface headers are vendored under include/ (MIT, see
// include/LICENSE). Nothing of the SDK is compiled into the host: only
// the pure interface headers are used.
//
// All exported symbols use the pwvst3_ prefix so that this file can be linked
// into a process that also contains the older format/vst3 shim.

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
#include "pluginterfaces/base/ibstream.h"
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

constexpr int32 kMaxParams = PWVST3_MAX_PARAMETERS;
constexpr int32 kMaxPrograms = PWVST3_MAX_PROGRAM_LISTS;
constexpr int32 kMaxUnits = PWVST3_MAX_UNITS;
constexpr size_t kMaxStateBytes = 64u << 20;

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

void copyText(char* out, size_t capacity, const std::string& text)
{
	if (out == nullptr || capacity == 0)
		return;
	size_t size = std::min<size_t>(text.size(), capacity - 1);
	// Do not end a UTF-8 string in the middle of a multibyte sequence. If the
	// byte just after the cut is a continuation byte, walk back to the start
	// of that sequence and drop the whole code point.
	while (size > 0 && size < text.size() &&
	       (static_cast<unsigned char>(text[size]) & 0xC0) == 0x80)
		size--;
	std::memcpy(out, text.data(), size);
	out[size] = '\0';
}

// MemoryStream is the host side of IBStream. It is used to read and write
// component and controller state. VST3 plugins may seek and query the stream
// position, so the implementation keeps a single read/write cursor like the
// SDK's own memory stream.
class MemoryStream final : public IBStream
{
public:
	tresult PLUGIN_API queryInterface(const TUID iid, void** obj) override
	{
		if (sameIID(iid, FUnknown_iid) || sameIID(iid, IBStream_iid))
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

	tresult PLUGIN_API read(void* buffer, int32 numBytes, int32* numBytesRead) override
	{
		if (numBytes < 0 || (buffer == nullptr && numBytes > 0))
			return kInvalidArgument;
		if (numBytesRead != nullptr)
			*numBytesRead = 0;
		if (cursor_ < 0 || cursor_ > static_cast<int64>(data_.size()))
			return kResultFalse;
		const auto available = static_cast<int32>(data_.size() - static_cast<size_t>(cursor_));
		const auto count = std::min(numBytes, available);
		if (count > 0)
			std::memcpy(buffer, data_.data() + cursor_, static_cast<size_t>(count));
		cursor_ += count;
		if (numBytesRead != nullptr)
			*numBytesRead = count;
		return kResultOk;
	}

	tresult PLUGIN_API write(void* buffer, int32 numBytes, int32* numBytesWritten) override
	{
		if (numBytes < 0 || (buffer == nullptr && numBytes > 0))
			return kInvalidArgument;
		if (numBytesWritten != nullptr)
			*numBytesWritten = 0;
		if (cursor_ < 0)
			return kResultFalse;
		const auto end = static_cast<size_t>(cursor_) + static_cast<size_t>(numBytes);
		if (end > kMaxStateBytes)
			return kResultFalse;
		if (end > data_.size())
			data_.resize(end);
		if (numBytes > 0)
			std::memcpy(data_.data() + cursor_, buffer, static_cast<size_t>(numBytes));
		cursor_ += numBytes;
		if (numBytesWritten != nullptr)
			*numBytesWritten = numBytes;
		return kResultOk;
	}

	tresult PLUGIN_API seek(int64 pos, int32 mode, int64* result) override
	{
		int64 target = 0;
		switch (mode)
		{
		case kIBSeekSet:
			target = pos;
			break;
		case kIBSeekCur:
			target = cursor_ + pos;
			break;
		case kIBSeekEnd:
			target = static_cast<int64>(data_.size()) + pos;
			break;
		default:
			return kInvalidArgument;
		}
		if (target < 0)
			return kResultFalse;
		cursor_ = target;
		if (result != nullptr)
			*result = cursor_;
		return kResultOk;
	}

	tresult PLUGIN_API tell(int64* pos) override
	{
		if (pos == nullptr)
			return kInvalidArgument;
		*pos = cursor_;
		return kResultOk;
	}

	const std::vector<uint8_t>& data() const { return data_; }

private:
	std::atomic<uint32> refs_{1};
	std::vector<uint8_t> data_;
	int64 cursor_ = 0;
};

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

	tresult PLUGIN_API beginEdit(ParamID) override
	{
		beginEdits_.fetch_add(1);
		return kResultOk;
	}
	tresult PLUGIN_API performEdit(ParamID id, ParamValue value) override
	{
		if (performEditCallback_ != nullptr)
			performEditCallback_(performEditContext_, id, value);
		return kResultOk;
	}
	tresult PLUGIN_API endEdit(ParamID) override
	{
		endEdits_.fetch_add(1);
		return kResultOk;
	}
	tresult PLUGIN_API restartComponent(int32 flags) override
	{
		restartFlags_.fetch_or(flags);
		return kResultOk;
	}

	int32 takeRestartFlags() { return restartFlags_.exchange(0); }
	int32 beginEditCount() const { return beginEdits_.load(); }
	int32 endEditCount() const { return endEdits_.load(); }

private:
	std::atomic<int32> restartFlags_{0};
	std::atomic<int32> beginEdits_{0};
	std::atomic<int32> endEdits_{0};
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
	MediaType mediaType = kAudio;
	BusDirection direction = kInput;
	BusType type = kMain;
	int32 index = 0;
	int32 channels = 0;
	std::string name;
};

struct OutputEvent
{
	uint32 frame = 0;
	uint32 size = 0;
	std::array<uint8_t, PWVST3_EVENT_DATA_SIZE> data{};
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
				midiMapping_.store(mapping);
		}

		floatProcessing_ = processor_->canProcessSampleSize(kSample32) == kResultOk;
		doubleProcessing_ = processor_->canProcessSampleSize(kSample64) == kResultOk;
		latencySamples_ = processor_->getLatencySamples();
		tailSamples_ = processor_->getTailSamples();

		readBuses(kAudio, kInput, audioInBuses_, totalAudioInputs_);
		readBuses(kAudio, kOutput, audioOutBuses_, totalAudioOutputs_);
		readBuses(kEvent, kInput, eventInBuses_, midiInputChannels_);
		readBuses(kEvent, kOutput, eventOutBuses_, midiOutputChannels_);
		hasEventInput_ = !eventInBuses_.empty();
		hasEventOutput_ = !eventOutBuses_.empty();

		units_ = nullptr;
		if (controller_ != nullptr &&
		    controller_->queryInterface(IUnitInfo_iid, reinterpret_cast<void**>(&units_)) !=
		        kResultOk)
			units_ = nullptr;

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
			editorChanges_.clear();
		}

		if (units_ != nullptr)
		{
			units_->release();
			units_ = nullptr;
		}
		if (IMidiMapping* mapping = midiMapping_.exchange(nullptr))
			mapping->release();
		for (IMidiMapping* retired : retiredMidiMappings_)
			if (retired != nullptr)
				retired->release();
		retiredMidiMappings_.clear();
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
	                  const ::pwvst3_midi_event* events, int32 eventCount,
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
	                   const ::pwvst3_midi_event* events, int32 eventCount,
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
	int32 beginEditCount() const { return handler_.beginEditCount(); }
	int32 endEditCount() const { return handler_.endEditCount(); }

	bool supportsFloat() const { return floatProcessing_; }
	bool supportsDouble() const { return doubleProcessing_; }
	int32 audioInputs() const { return totalAudioInputs_; }
	int32 audioOutputs() const { return totalAudioOutputs_; }
	bool hasMIDIInput() const { return hasEventInput_; }
	bool hasMIDIOutput() const { return hasEventOutput_; }
	int32 midiInputChannels() const { return midiInputChannels_; }
	int32 midiOutputChannels() const { return midiOutputChannels_; }
	uint32 latencySamples() const { return latencySamples_; }
	uint32 tailSamples() const { return tailSamples_; }
	bool isActive() const { return active_; }

	int32 busCount() const
	{
		return static_cast<int32>(audioInBuses_.size() + audioOutBuses_.size() +
		                          eventInBuses_.size() + eventOutBuses_.size());
	}

	bool busInfo(int32 index, pwvst3_bus_info& out) const
	{
		if (index < 0)
			return false;
		const std::vector<BusLayout>* groups[] = {&audioInBuses_, &audioOutBuses_, &eventInBuses_,
		                                          &eventOutBuses_};
		for (const auto* group : groups)
		{
			if (index < static_cast<int32>(group->size()))
			{
				const auto& bus = (*group)[static_cast<size_t>(index)];
				std::memset(&out, 0, sizeof(out));
				out.media_type = bus.mediaType == kAudio ? 0 : 1;
				out.direction = bus.direction == kInput ? 0 : 1;
				out.bus_type = bus.type == kAux ? 1 : 0;
				out.index = bus.index;
				out.channels = bus.channels;
				copyText(out.name, sizeof(out.name), bus.name);
				return true;
			}
			index -= static_cast<int32>(group->size());
		}
		return false;
	}

	void refreshInfo()
	{
		if (component_ == nullptr || active_)
			return;
		readBuses(kAudio, kInput, audioInBuses_, totalAudioInputs_);
		readBuses(kAudio, kOutput, audioOutBuses_, totalAudioOutputs_);
		readBuses(kEvent, kInput, eventInBuses_, midiInputChannels_);
		readBuses(kEvent, kOutput, eventOutBuses_, midiOutputChannels_);
		hasEventInput_ = !eventInBuses_.empty();
		hasEventOutput_ = !eventOutBuses_.empty();
		prepareBuses(audioInBuses_, audioInBuffers_, inPtrsFloat_, inPtrsDouble_);
		prepareBuses(audioOutBuses_, audioOutBuffers_, outPtrsFloat_, outPtrsDouble_);
		if (processor_ != nullptr)
		{
			floatProcessing_ = processor_->canProcessSampleSize(kSample32) == kResultOk;
			doubleProcessing_ = processor_->canProcessSampleSize(kSample64) == kResultOk;
			latencySamples_ = processor_->getLatencySamples();
			tailSamples_ = processor_->getTailSamples();
		}
	}

	// refreshLatencyTail re-reads kLatencyChanged / tail values without a
	// deactivate / activate cycle. IAudioProcessor exposes both values on the
	// main thread and they are valid while the component is active.
	void refreshLatencyTail()
	{
		if (processor_ == nullptr)
			return;
		latencySamples_ = processor_->getLatencySamples();
		tailSamples_ = processor_->getTailSamples();
	}

	// refreshMidiMapping re-queries IMidiMapping after
	// kMidiCCAssignmentChanged. The controller may add, remove or retarget
	// MIDI CC assignments without replacing the edit controller itself.
	void refreshMidiMapping()
	{
		// Keep the previous interface alive until close: a process call that
		// loaded it just before the exchange may still be inside
		// getMidiControllerAssignment. Releasing it here would be a
		// use-after-free.
		if (IMidiMapping* previous = midiMapping_.exchange(nullptr))
			retiredMidiMappings_.push_back(previous);
		if (controller_ == nullptr)
			return;
		IMidiMapping* mapping = nullptr;
		if (controller_->queryInterface(IMidiMapping_iid, reinterpret_cast<void**>(&mapping)) ==
		        kResultOk &&
		    mapping != nullptr)
			midiMapping_.store(mapping);
	}

	void setProcessContext(const ProcessContext& context)
	{
		userContext_ = context;
		contextSet_ = true;
	}

	void clearProcessContext()
	{
		userContext_ = {};
		contextSet_ = false;
		context_ = {};
	}

	void clearPendingParameters()
	{
		std::lock_guard<std::mutex> lock(parameterMutex_);
		pendingParameters_.clear();
		editorChanges_.clear();
	}

	ProcessContext processContext() const { return context_; }

	int32 parameterCount() const
	{
		if (controller_ == nullptr)
			return 0;
		return std::min<int32>(std::max<int32>(0, controller_->getParameterCount()), kMaxParams);
	}

	bool parameterInfo(int32 index, ParameterInfo& info) const
	{
		if (controller_ == nullptr || index < 0)
			return false;
		std::memset(&info, 0, sizeof(info));
		return controller_->getParameterInfo(index, info) == kResultOk;
	}

	bool parameterById(ParamID id, ParameterInfo& info) const
	{
		if (controller_ == nullptr)
			return false;
		const int32 count = std::min<int32>(std::max<int32>(0, controller_->getParameterCount()), kMaxParams);
		for (int32 index = 0; index < count; index++)
		{
			ParameterInfo candidate;
			std::memset(&candidate, 0, sizeof(candidate));
			if (controller_->getParameterInfo(index, candidate) == kResultOk &&
			    candidate.id == id)
			{
				info = candidate;
				return true;
			}
		}
		return false;
	}

	bool parameterValue(ParamID id, ParamValue& value) const
	{
		ParameterInfo info;
		if (!parameterById(id, info))
			return false;
		value = controller_->getParamNormalized(id);
		return true;
	}

	bool parameterSet(ParamID id, ParamValue value)
	{
		ParameterInfo info;
		if (!parameterById(id, info))
			return false;
		if ((info.flags & ParameterInfo::kIsReadOnly) != 0)
			return false;
		// Update the controller immediately so the editor reflects host
		// automation, and queue the same value for the processor's next
		// process call. Some plugins return kResultFalse even after applying
		// the value, so the return value means "the host accepted and queued
		// the value", not "the plugin returned kResultOk".
		controller_->setParamNormalized(id, value);
		queueParameter(id, value);
		return true;
	}

	bool parameterToString(ParamID id, ParamValue value, std::string& text) const
	{
		ParameterInfo info;
		if (!parameterById(id, info))
			return false;
		String128 display = {};
		if (controller_->getParamStringByValue(id, value, display) != kResultOk)
			return false;
		text = utf16String(display);
		return true;
	}

	bool parameterToPlain(ParamID id, ParamValue normalized, ParamValue& plain) const
	{
		ParameterInfo info;
		if (!parameterById(id, info))
			return false;
		plain = controller_->normalizedParamToPlain(id, normalized);
		return true;
	}

	bool parameterFromPlain(ParamID id, ParamValue plain, ParamValue& normalized) const
	{
		ParameterInfo info;
		if (!parameterById(id, info))
			return false;
		normalized = controller_->plainParamToNormalized(id, plain);
		return true;
	}

	// Parameter edits requested by the plugin editor. The queue is cleared
	// by the caller after it has forwarded the values to its own UI or host.
	int32 parameterChangeCount()
	{
		std::lock_guard<std::mutex> lock(parameterMutex_);
		return static_cast<int32>(editorChanges_.size());
	}

	bool parameterChange(int32 index, uint32& id, double& value)
	{
		std::lock_guard<std::mutex> lock(parameterMutex_);
		if (index < 0 || index >= static_cast<int32>(editorChanges_.size()))
			return false;
		id = editorChanges_[static_cast<size_t>(index)].id;
		value = editorChanges_[static_cast<size_t>(index)].value;
		return true;
	}

	void clearParameterChanges()
	{
		std::lock_guard<std::mutex> lock(parameterMutex_);
		editorChanges_.clear();
	}

	// Output parameter changes from the previous process call. They are
	// flattened per point so sample-accurate automation is preserved.
	int32 outputParameterChangeCount()
	{
		int32 total = 0;
		const int32 queues = outputChanges_.getParameterCount();
		for (int32 i = 0; i < queues; i++)
		{
			IParamValueQueue* queue = outputChanges_.getParameterData(i);
			if (queue != nullptr)
				total += std::max<int32>(0, queue->getPointCount());
		}
		return total;
	}

	bool outputParameterChange(int32 index, uint32& id, int32& sampleOffset, double& value)
	{
		if (index < 0)
			return false;
		const int32 queues = outputChanges_.getParameterCount();
		for (int32 i = 0; i < queues; i++)
		{
			IParamValueQueue* queue = outputChanges_.getParameterData(i);
			if (queue == nullptr)
				continue;
			const int32 points = std::max<int32>(0, queue->getPointCount());
			if (index < points)
			{
				int32 offset = 0;
				ParamValue pointValue = 0.0;
				if (queue->getPoint(index, offset, pointValue) != kResultOk)
					return false;
				id = static_cast<uint32>(queue->getParameterId());
				sampleOffset = offset;
				value = pointValue;
				return true;
			}
			index -= points;
		}
		return false;
	}

	int32 programListCount() const
	{
		if (units_ == nullptr)
			return 0;
		return std::min<int32>(std::max<int32>(0, units_->getProgramListCount()), kMaxPrograms);
	}

	bool programListInfo(int32 index, ProgramListInfo& info) const
	{
		if (units_ == nullptr || index < 0)
			return false;
		std::memset(&info, 0, sizeof(info));
		return units_->getProgramListInfo(index, info) == kResultOk;
	}

	bool programName(int32 listID, int32 programIndex, std::string& name) const
	{
		if (units_ == nullptr || programIndex < 0)
			return false;
		String128 text = {};
		if (units_->getProgramName(listID, programIndex, text) != kResultOk)
			return false;
		name = utf16String(text);
		return true;
	}

	// programListUnitID returns the unit that references a program list. A
	// program change parameter is associated with the unit, not with the list
	// itself, so hosts need this mapping to find the parameter that selects a
	// program. -1 means the controller did not expose a matching unit.
	int32 programListUnitID(int32 listID) const
	{
		if (units_ == nullptr)
			return -1;
		const int32 count =
		    std::min<int32>(std::max<int32>(0, units_->getUnitCount()), kMaxUnits);
		for (int32 index = 0; index < count; index++)
		{
			UnitInfo info = {};
			if (units_->getUnitInfo(index, info) == kResultOk && info.programListId == listID)
				return info.id;
		}
		return -1;
	}

	bool componentState(std::vector<uint8_t>& out, std::string& error)
	{
		if (component_ == nullptr)
		{
			error = "plugin component is not open";
			return false;
		}
		std::unique_ptr<MemoryStream> stream(new MemoryStream);
		const tresult result = component_->getState(stream.get());
		out = stream->data();
		if (result != kResultOk && result != kNotImplemented)
		{
			error = "IComponent::getState failed";
			return false;
		}
		return true;
	}

	bool setComponentState(const uint8_t* data, int32 size, std::string& error)
	{
		if (component_ == nullptr)
		{
			error = "plugin component is not open";
			return false;
		}
		if (size < 0 || static_cast<size_t>(size) > kMaxStateBytes ||
		    (data == nullptr && size > 0))
		{
			error = "invalid or oversized component state buffer";
			return false;
		}
		std::unique_ptr<MemoryStream> stream(new MemoryStream);
		if (size > 0)
			stream->write(const_cast<uint8_t*>(data), size, nullptr);
		stream->seek(0, IBStream::kIBSeekSet, nullptr);
		const tresult result = component_->setState(stream.get());
		if (result != kResultOk && result != kNotImplemented)
		{
			error = "IComponent::setState failed";
			return false;
		}
		if (controller_ != nullptr && !controllerIsComponent_)
		{
			stream->seek(0, IBStream::kIBSeekSet, nullptr);
			const tresult controllerResult = controller_->setComponentState(stream.get());
			if (controllerResult != kResultOk && controllerResult != kNotImplemented)
			{
				error = "IEditController::setComponentState failed";
				return false;
			}
		}
		return true;
	}

	bool controllerState(std::vector<uint8_t>& out, std::string& error)
	{
		if (controller_ == nullptr)
		{
			error = "plugin has no edit controller";
			return false;
		}
		std::unique_ptr<MemoryStream> stream(new MemoryStream);
		const tresult result = controller_->getState(stream.get());
		out = stream->data();
		if (result != kResultOk && result != kNotImplemented)
		{
			error = "IEditController::getState failed";
			return false;
		}
		return true;
	}

	bool setControllerState(const uint8_t* data, int32 size, std::string& error)
	{
		if (controller_ == nullptr)
		{
			error = "plugin has no edit controller";
			return false;
		}
		if (size < 0 || static_cast<size_t>(size) > kMaxStateBytes ||
		    (data == nullptr && size > 0))
		{
			error = "invalid or oversized controller state buffer";
			return false;
		}
		std::unique_ptr<MemoryStream> stream(new MemoryStream);
		if (size > 0)
			stream->write(const_cast<uint8_t*>(data), size, nullptr);
		stream->seek(0, IBStream::kIBSeekSet, nullptr);
		const tresult result = controller_->setState(stream.get());
		if (result != kResultOk && result != kNotImplemented)
		{
			error = "IEditController::setState failed";
			return false;
		}
		return true;
	}

	bool hasEditor() const { return controller_ != nullptr; }

	// hasEditorView probes createView("editor") + X11 embedding support once
	// and caches the result. A controller exists for state and parameter
	// purposes even when it never produces an X11 view (V3-01).
	bool hasEditorView()
	{
		if (editorProbed_)
			return editorSupported_;
		editorProbed_ = true;
		editorSupported_ = false;
		if (controller_ == nullptr)
			return false;
		if (view_ != nullptr)
		{
			editorSupported_ = true;
			return true;
		}
		IPlugView* view = controller_->createView(ViewType::kEditor);
		if (view == nullptr)
			return false;
		const bool supported =
		    view->isPlatformTypeSupported(kPlatformTypeX11EmbedWindowID) == kResultTrue;
		view->release();
		editorSupported_ = supported;
		return supported;
	}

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
			editorProbed_ = true;
			editorSupported_ = false;
			error = "plugin does not provide an editor";
			return false;
		}
		if (view_->isPlatformTypeSupported(kPlatformTypeX11EmbedWindowID) != kResultTrue)
		{
			view_->release();
			view_ = nullptr;
			editorProbed_ = true;
			editorSupported_ = false;
			error = "plugin editor does not support X11 embedding";
			return false;
		}
		editorProbed_ = true;
		editorSupported_ = true;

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
		const tresult result = view_->checkSizeConstraint(&rect);
		width = rect.right - rect.left;
		height = rect.bottom - rect.top;
		return result == kResultOk && width > 0 && height > 0;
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


private:
	template <typename T>
	bool processSamples(int32 frames, const T** inputs, int32 inputChannels,
	                    T** outputs, int32 outputChannels,
	                    const ::pwvst3_midi_event* events, int32 eventCount,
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
		if ((totalAudioInputs_ > 0 && inputs == nullptr) ||
		    (totalAudioOutputs_ > 0 && outputs == nullptr))
		{
			error = "VST3 channel buffer pointers are missing";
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
		if (contextSet_)
		{
			userContext_.projectTimeSamples += frames;
			userContext_.continousTimeSamples += frames;
		}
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
			layout.mediaType = type;
			layout.direction = direction;
			layout.index = index;
			if (component_->getBusInfo(type, direction, index, info) == kResultOk)
			{
				layout.type = info.busType;
				layout.channels = std::max<int32>(0, info.channelCount);
				layout.name = utf16String(info.name);
			}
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
		if (contextSet_)
		{
			context_ = userContext_;
			context_.sampleRate = sampleRate_;
			return;
		}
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
		const double beatsPerSecond = context_.tempo > 0.0 ? context_.tempo / 60.0 : 0.0;
		return context_.projectTimeMusic + (static_cast<double>(frame) / sampleRate_) * beatsPerSecond;
	}

	static void performEditThunk(void* context, ParamID id, ParamValue value)
	{
		static_cast<Instance*>(context)->handlePerformEdit(id, value);
	}

	void handlePerformEdit(ParamID id, ParamValue value)
	{
		std::lock_guard<std::mutex> lock(parameterMutex_);
		if (editorChanges_.size() < PWVST3_MAX_PARAMETER_CHANGES)
			editorChanges_.push_back({static_cast<uint32>(id), 0, value});
		pendingParameters_[id] = value;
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
		IMidiMapping* mapping = midiMapping_.load();
		if (mapping == nullptr)
			return;
		ParamID id = 0;
		if (mapping->getMidiControllerAssignment(0, channel, controller, id) != kResultOk)
			return;
		int32 queueIndex = 0;
		IParamValueQueue* queue = inputChanges_.addParameterData(id, queueIndex);
		if (queue == nullptr)
			return;
		int32 pointIndex = 0;
		queue->addPoint(frame, value, pointIndex);
	}

	void fillInputEvents(const ::pwvst3_midi_event* events, int32 eventCount, int32 frames)
	{
		if (!hasEventInput_ || events == nullptr || eventCount <= 0)
			return;
		for (int32 i = 0; i < eventCount; i++)
		{
			const auto& event = events[i];
			if (event.size == 0 || event.size > PWVST3_EVENT_DATA_SIZE)
				continue;
			// Keep the frame unsigned until it has been bounded by the block
			// size. Casting to int32 first would turn Frame >= 0x80000000
			// into a negative number and incorrectly place it at frame 0.
			uint32 frame = event.frame;
			if (frames > 0 && frame >= static_cast<uint32>(frames))
				frame = static_cast<uint32>(frames - 1);
			addMIDIEvent(event.data, event.size, static_cast<int32>(frame));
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
			if (outEvents_.size() >= PWVST3_MAX_OUTPUT_EVENTS)
				break;
			outEvents_.push_back(out);
		}
	}

	bool midiFromEvent(const Event& event, OutputEvent& out, int32 frames)
	{
		uint8_t buffer[PWVST3_EVENT_DATA_SIZE] = {};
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
	bool editorProbed_ = false;
	bool editorSupported_ = false;
	bool viewAttached_ = false;
	IAudioProcessor* processor_ = nullptr;
	IConnectionPoint* componentCP_ = nullptr;
	IConnectionPoint* controllerCP_ = nullptr;
	std::atomic<IMidiMapping*> midiMapping_{nullptr};
	std::vector<IMidiMapping*> retiredMidiMappings_;
	bool controllerIsComponent_ = false;
	bool componentInitialized_ = false;
	bool controllerInitialized_ = false;
	bool debug_ = false;

	std::vector<BusLayout> audioInBuses_;
	std::vector<BusLayout> audioOutBuses_;
	std::vector<BusLayout> eventInBuses_;
	std::vector<BusLayout> eventOutBuses_;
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
	int32 midiInputChannels_ = 0;
	int32 midiOutputChannels_ = 0;
	uint32 latencySamples_ = 0;
	uint32 tailSamples_ = 0;

	EventList inputEvents_;
	EventList outputEvents_;
	ParameterChanges inputChanges_;
	ParameterChanges outputChanges_;
	ProcessContext context_ = {};
	std::vector<OutputEvent> outEvents_;

	std::mutex parameterMutex_;
	std::map<ParamID, ParamValue> pendingParameters_;
	std::vector<pwvst3_parameter_change> editorChanges_;

	ProcessContext userContext_ = {};
	bool contextSet_ = false;

	IUnitInfo* units_ = nullptr;

	bool floatProcessing_ = false;
	bool doubleProcessing_ = false;
	bool active_ = false;
	double sampleRate_ = 0.0;
	int32 maxFrames_ = 0;
	int32 sampleSize_ = kSample32;
	TSamples processedSamples_ = 0;
};


} // namespace

struct pwvst3_module
{
	Module impl;
};

struct pwvst3_instance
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

void clearOutputs(char** out_error)
{
	if (out_error != nullptr)
		*out_error = nullptr;
}

void copyTextBuffer(char* out, uint32_t capacity, const std::string& text)
{
	copyText(out, capacity, text);
}

bool classInfoAt(Module& module, int32 index, PClassInfo2& info)
{
	IPluginFactory* factory = module.factory();
	if (factory == nullptr)
		return false;
	IPluginFactory2* factory2 = nullptr;
	if (factory->queryInterface(IPluginFactory2_iid, reinterpret_cast<void**>(&factory2)) !=
	        kResultOk ||
	    factory2 == nullptr)
		factory2 = nullptr;
	PFactoryInfo factoryInfo;
	const bool ok = getClassInfo(factory, factory2, index, info, factoryInfo);
	if (factory2 != nullptr)
		factory2->release();
	return ok;
}

void fillClassInfo(const PClassInfo2& info, pwvst3_class_info& out)
{
	std::memset(&out, 0, sizeof(out));
	copyText(out.unique_id, sizeof(out.unique_id), classIDString(info.cid));
	copyText(out.name, sizeof(out.name), fixedString(info.name, sizeof(info.name)));
	copyText(out.vendor, sizeof(out.vendor), fixedString(info.vendor, sizeof(info.vendor)));
	copyText(out.version, sizeof(out.version), fixedString(info.version, sizeof(info.version)));
	copyText(out.sdk_version, sizeof(out.sdk_version),
	         fixedString(info.sdkVersion, sizeof(info.sdkVersion)));
	copyText(out.category, sizeof(out.category), fixedString(info.category, sizeof(info.category)));
	copyText(out.sub_categories, sizeof(out.sub_categories),
	         fixedString(info.subCategories, sizeof(info.subCategories)));
	out.class_flags = info.classFlags;
	out.cardinality = info.cardinality;
}

ProcessContext processContextFromC(const pwvst3_process_context& in)
{
	ProcessContext out = {};
	out.state = in.state;
	out.sampleRate = in.sample_rate;
	out.projectTimeSamples = in.project_time_samples;
	out.systemTime = in.system_time;
	out.continousTimeSamples = in.continuous_time_samples;
	out.projectTimeMusic = in.project_time_music;
	out.barPositionMusic = in.bar_position_music;
	out.cycleStartMusic = in.cycle_start_music;
	out.cycleEndMusic = in.cycle_end_music;
	out.tempo = in.tempo;
	out.timeSigNumerator = in.time_sig_numerator;
	out.timeSigDenominator = in.time_sig_denominator;
	out.smpteOffsetSubframes = in.smpte_offset_subframes;
	out.frameRate.framesPerSecond = static_cast<uint32>(std::max<int32>(0, in.frame_rate_fps));
	out.frameRate.flags = static_cast<uint32>(std::max<int32>(0, in.frame_rate_flags));
	out.samplesToNextClock = in.samples_to_next_clock;
	return out;
}

void processContextToC(const ProcessContext& in, pwvst3_process_context& out)
{
	std::memset(&out, 0, sizeof(out));
	out.state = in.state;
	out.sample_rate = in.sampleRate;
	out.project_time_samples = in.projectTimeSamples;
	out.system_time = in.systemTime;
	out.continuous_time_samples = in.continousTimeSamples;
	out.project_time_music = in.projectTimeMusic;
	out.bar_position_music = in.barPositionMusic;
	out.cycle_start_music = in.cycleStartMusic;
	out.cycle_end_music = in.cycleEndMusic;
	out.tempo = in.tempo;
	out.time_sig_numerator = in.timeSigNumerator;
	out.time_sig_denominator = in.timeSigDenominator;
	out.smpte_offset_subframes = in.smpteOffsetSubframes;
	out.frame_rate_fps = static_cast<int32>(in.frameRate.framesPerSecond);
	out.frame_rate_flags = static_cast<int32>(in.frameRate.flags);
	out.samples_to_next_clock = in.samplesToNextClock;
}

void copyBytes(const std::vector<uint8_t>& data, uint8_t** out_data, int32_t* out_size)
{
	*out_data = nullptr;
	*out_size = 0;
	if (data.empty())
		return;
	auto* memory = static_cast<uint8_t*>(std::malloc(data.size()));
	if (memory == nullptr)
		return;
	std::memcpy(memory, data.data(), data.size());
	*out_data = memory;
	*out_size = static_cast<int32_t>(data.size());
}
} // namespace

/* ------------------------------------------------------------------------- */
/* Module */

extern "C" pwvst3_module* pwvst3_module_open(const char* module_path, int debug, int keep_loaded,
                                              char** out_error)
{
	clearOutputs(out_error);
	if (module_path == nullptr)
	{
		setError(out_error, "no VST3 module path given");
		return nullptr;
	}
	try
	{
		auto module = std::make_unique<pwvst3_module>();
		std::string error;
		if (!module->impl.open(module_path, keep_loaded != 0, error))
		{
			setError(out_error, error.empty() ? "failed to load VST3 module" : error);
			return nullptr;
		}
		debugLine(debug != 0, std::string("module loaded: ") + module_path);
		return module.release();
	}
	catch (const std::exception& e)
	{
		setError(out_error, std::string("failed to load VST3 module: ") + e.what());
		return nullptr;
	}
	catch (...)
	{
		setError(out_error, "failed to load VST3 module with an unknown exception");
		return nullptr;
	}
}

extern "C" void pwvst3_module_close(pwvst3_module* module)
{
	delete module;
}

extern "C" int pwvst3_module_factory_info(pwvst3_module* module, pwvst3_factory_info* out)
{
	if (module == nullptr || out == nullptr || module->impl.factory() == nullptr)
		return 0;
	PFactoryInfo info = {};
	if (module->impl.factory()->getFactoryInfo(&info) != kResultOk)
		return 0;
	std::memset(out, 0, sizeof(*out));
	copyText(out->vendor, sizeof(out->vendor), fixedString(info.vendor, sizeof(info.vendor)));
	copyText(out->url, sizeof(out->url), fixedString(info.url, sizeof(info.url)));
	copyText(out->email, sizeof(out->email), fixedString(info.email, sizeof(info.email)));
	out->flags = info.flags;
	return 1;
}

extern "C" int32_t pwvst3_module_class_count(pwvst3_module* module)
{
	if (module == nullptr || module->impl.factory() == nullptr)
		return 0;
	return std::max<int32>(0, module->impl.factory()->countClasses());
}

extern "C" int pwvst3_module_class_info(pwvst3_module* module, int32_t index,
                                         pwvst3_class_info* out)
{
	if (module == nullptr || out == nullptr || index < 0)
		return 0;
	PClassInfo2 info;
	if (!classInfoAt(module->impl, index, info))
		return 0;
	fillClassInfo(info, *out);
	return 1;
}

/* ------------------------------------------------------------------------- */
/* Instance */

extern "C" pwvst3_instance* pwvst3_instance_open(const char* module_path, const char* class_id,
                                                  int debug, int keep_loaded, char** out_error)
{
	clearOutputs(out_error);
	if (module_path == nullptr)
	{
		setError(out_error, "no VST3 module path given");
		return nullptr;
	}
	try
	{
		auto instance = std::make_unique<pwvst3_instance>();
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

extern "C" void pwvst3_instance_close(pwvst3_instance* instance)
{
	delete instance;
}

extern "C" int pwvst3_instance_supports_float(pwvst3_instance* instance)
{
	return instance != nullptr && instance->impl.supportsFloat() ? 1 : 0;
}

extern "C" int pwvst3_instance_supports_double(pwvst3_instance* instance)
{
	return instance != nullptr && instance->impl.supportsDouble() ? 1 : 0;
}

extern "C" int32_t pwvst3_instance_audio_inputs(pwvst3_instance* instance)
{
	return instance != nullptr ? instance->impl.audioInputs() : 0;
}

extern "C" int32_t pwvst3_instance_audio_outputs(pwvst3_instance* instance)
{
	return instance != nullptr ? instance->impl.audioOutputs() : 0;
}

extern "C" int32_t pwvst3_instance_midi_input_channels(pwvst3_instance* instance)
{
	return instance != nullptr ? instance->impl.midiInputChannels() : 0;
}

extern "C" int32_t pwvst3_instance_midi_output_channels(pwvst3_instance* instance)
{
	return instance != nullptr ? instance->impl.midiOutputChannels() : 0;
}

extern "C" uint32_t pwvst3_instance_latency_samples(pwvst3_instance* instance)
{
	return instance != nullptr ? instance->impl.latencySamples() : 0;
}

extern "C" uint32_t pwvst3_instance_tail_samples(pwvst3_instance* instance)
{
	return instance != nullptr ? instance->impl.tailSamples() : 0;
}

extern "C" int pwvst3_instance_has_editor(pwvst3_instance* instance)
{
	return instance != nullptr && instance->impl.hasEditor() ? 1 : 0;
}

extern "C" int pwvst3_instance_has_editor_view(pwvst3_instance* instance)
{
	return instance != nullptr && instance->impl.hasEditorView() ? 1 : 0;
}

extern "C" int32_t pwvst3_instance_bus_count(pwvst3_instance* instance)
{
	return instance != nullptr ? instance->impl.busCount() : 0;
}

extern "C" int pwvst3_instance_bus_info(pwvst3_instance* instance, int32_t index,
                                         pwvst3_bus_info* out)
{
	if (instance == nullptr || out == nullptr)
		return 0;
	return instance->impl.busInfo(index, *out) ? 1 : 0;
}

extern "C" void pwvst3_instance_refresh_info(pwvst3_instance* instance)
{
	if (instance != nullptr)
		instance->impl.refreshInfo();
}

extern "C" void pwvst3_instance_refresh_latency_tail(pwvst3_instance* instance)
{
	if (instance != nullptr)
		instance->impl.refreshLatencyTail();
}

extern "C" void pwvst3_instance_refresh_midi_mapping(pwvst3_instance* instance)
{
	if (instance != nullptr)
		instance->impl.refreshMidiMapping();
}

extern "C" int pwvst3_instance_activate(pwvst3_instance* instance, double sample_rate,
                                         int32_t max_frames, int32_t symbolic_sample_size,
                                         char** out_error)
{
	clearOutputs(out_error);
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

extern "C" void pwvst3_instance_deactivate(pwvst3_instance* instance)
{
	if (instance != nullptr)
		instance->impl.deactivate();
}

extern "C" void pwvst3_instance_set_process_context(pwvst3_instance* instance,
                                                     const pwvst3_process_context* context)
{
	if (instance == nullptr || context == nullptr)
		return;
	instance->impl.setProcessContext(processContextFromC(*context));
}

extern "C" void pwvst3_instance_get_process_context(pwvst3_instance* instance,
                                                     pwvst3_process_context* context)
{
	if (instance == nullptr || context == nullptr)
		return;
	processContextToC(instance->impl.processContext(), *context);
}

extern "C" void pwvst3_instance_clear_process_context(pwvst3_instance* instance)
{
	if (instance != nullptr)
		instance->impl.clearProcessContext();
}

extern "C" void pwvst3_instance_clear_pending_parameters(pwvst3_instance* instance)
{
	if (instance != nullptr)
		instance->impl.clearPendingParameters();
}

extern "C" int pwvst3_instance_process_f32(pwvst3_instance* instance, int32_t frames,
                                            const float** inputs, int32_t input_channels,
                                            float** outputs, int32_t output_channels,
                                            const pwvst3_midi_event* events, int32_t event_count,
                                            char** out_error)
{
	clearOutputs(out_error);
	if (instance == nullptr)
	{
		setError(out_error, "invalid VST3 instance");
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

extern "C" int pwvst3_instance_process_f64(pwvst3_instance* instance, int32_t frames,
                                            const double** inputs, int32_t input_channels,
                                            double** outputs, int32_t output_channels,
                                            const pwvst3_midi_event* events, int32_t event_count,
                                            char** out_error)
{
	clearOutputs(out_error);
	if (instance == nullptr)
	{
		setError(out_error, "invalid VST3 instance");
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

extern "C" int32_t pwvst3_instance_output_event_count(pwvst3_instance* instance)
{
	return instance != nullptr ? instance->impl.outputEventCount() : 0;
}

extern "C" int pwvst3_instance_output_event(pwvst3_instance* instance, int32_t index,
                                             uint32_t* frame, const uint8_t** data, uint32_t* size)
{
	if (instance == nullptr)
		return 0;
	uint32_t eventFrame = 0;
	const uint8_t* eventData = nullptr;
	uint32_t eventSize = 0;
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

extern "C" int32_t pwvst3_instance_output_parameter_change_count(pwvst3_instance* instance)
{
	return instance != nullptr ? instance->impl.outputParameterChangeCount() : 0;
}

extern "C" int pwvst3_instance_output_parameter_change(pwvst3_instance* instance, int32_t index,
                                                        uint32_t* id, int32_t* sample_offset,
                                                        double* value)
{
	if (instance == nullptr)
		return 0;
	uint32 changeID = 0;
	int32 offset = 0;
	double changeValue = 0.0;
	if (!instance->impl.outputParameterChange(index, changeID, offset, changeValue))
		return 0;
	if (id != nullptr)
		*id = changeID;
	if (sample_offset != nullptr)
		*sample_offset = offset;
	if (value != nullptr)
		*value = changeValue;
	return 1;
}

extern "C" int32_t pwvst3_instance_parameter_change_count(pwvst3_instance* instance)
{
	return instance != nullptr ? instance->impl.parameterChangeCount() : 0;
}

extern "C" int pwvst3_instance_parameter_change(pwvst3_instance* instance, int32_t index,
                                                 uint32_t* id, double* value)
{
	if (instance == nullptr)
		return 0;
	uint32 changeID = 0;
	double changeValue = 0.0;
	if (!instance->impl.parameterChange(index, changeID, changeValue))
		return 0;
	if (id != nullptr)
		*id = changeID;
	if (value != nullptr)
		*value = changeValue;
	return 1;
}

extern "C" void pwvst3_instance_clear_parameter_changes(pwvst3_instance* instance)
{
	if (instance != nullptr)
		instance->impl.clearParameterChanges();
}

extern "C" int32_t pwvst3_instance_take_restart_flags(pwvst3_instance* instance)
{
	return instance != nullptr ? instance->impl.takeRestartFlags() : 0;
}

extern "C" int32_t pwvst3_instance_begin_edit_count(pwvst3_instance* instance)
{
	return instance != nullptr ? instance->impl.beginEditCount() : 0;
}

extern "C" int32_t pwvst3_instance_end_edit_count(pwvst3_instance* instance)
{
	return instance != nullptr ? instance->impl.endEditCount() : 0;
}

extern "C" int32_t pwvst3_instance_parameter_count(pwvst3_instance* instance)
{
	return instance != nullptr ? instance->impl.parameterCount() : 0;
}

extern "C" int pwvst3_instance_parameter_info(pwvst3_instance* instance, int32_t index,
                                               pwvst3_parameter_info* out)
{
	if (instance == nullptr || out == nullptr)
		return 0;
	ParameterInfo info;
	if (!instance->impl.parameterInfo(index, info))
		return 0;
	std::memset(out, 0, sizeof(*out));
	out->id = static_cast<uint32_t>(info.id);
	out->index = index;
	out->flags = static_cast<int32_t>(info.flags);
	out->step_count = info.stepCount;
	out->unit_id = info.unitId;
	out->default_normalized = info.defaultNormalizedValue;
	copyText(out->name, sizeof(out->name), utf16String(info.title));
	copyText(out->short_name, sizeof(out->short_name), utf16String(info.shortTitle));
	copyText(out->unit, sizeof(out->unit), utf16String(info.units));
	return 1;
}

extern "C" int pwvst3_instance_parameter_value(pwvst3_instance* instance, uint32_t id,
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

extern "C" int pwvst3_instance_parameter_set(pwvst3_instance* instance, uint32_t id,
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

extern "C" int pwvst3_instance_parameter_string(pwvst3_instance* instance, uint32_t id,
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

extern "C" int pwvst3_instance_parameter_to_plain(pwvst3_instance* instance, uint32_t id,
                                                   double normalized, double* plain)
{
	if (instance == nullptr || plain == nullptr)
		return 0;
	ParamValue result = 0.0;
	if (!instance->impl.parameterToPlain(static_cast<ParamID>(id), normalized, result))
		return 0;
	*plain = result;
	return 1;
}

extern "C" int pwvst3_instance_parameter_from_plain(pwvst3_instance* instance, uint32_t id,
                                                     double plain, double* normalized)
{
	if (instance == nullptr || normalized == nullptr)
		return 0;
	ParamValue result = 0.0;
	if (!instance->impl.parameterFromPlain(static_cast<ParamID>(id), plain, result))
		return 0;
	*normalized = result;
	return 1;
}

extern "C" int32_t pwvst3_instance_program_list_count(pwvst3_instance* instance)
{
	return instance != nullptr ? instance->impl.programListCount() : 0;
}

extern "C" int pwvst3_instance_program_list_info(pwvst3_instance* instance, int32_t index,
                                                  pwvst3_program_list_info* out)
{
	if (instance == nullptr || out == nullptr)
		return 0;
	ProgramListInfo info;
	if (!instance->impl.programListInfo(index, info))
		return 0;
	std::memset(out, 0, sizeof(*out));
	out->id = info.id;
	out->unit_id = instance->impl.programListUnitID(info.id);
	out->program_count = info.programCount;
	copyText(out->name, sizeof(out->name), utf16String(info.name));
	return 1;
}

extern "C" int pwvst3_instance_program_name(pwvst3_instance* instance, int32_t list_id,
                                             int32_t program_index, char* out, uint32_t capacity)
{
	if (instance == nullptr || out == nullptr || capacity == 0)
		return 0;
	std::string name;
	if (!instance->impl.programName(list_id, program_index, name))
		return 0;
	copyTextBuffer(out, capacity, name);
	return 1;
}

extern "C" int pwvst3_instance_get_component_state(pwvst3_instance* instance, uint8_t** out_data,
                                                    int32_t* out_size, char** out_error)
{
	clearOutputs(out_error);
	if (out_data != nullptr)
		*out_data = nullptr;
	if (out_size != nullptr)
		*out_size = 0;
	if (instance == nullptr)
	{
		setError(out_error, "invalid VST3 instance");
		return 0;
	}
	try
	{
		std::vector<uint8_t> data;
		std::string error;
		if (!instance->impl.componentState(data, error))
		{
			setError(out_error, error);
			return 0;
		}
		if (out_data != nullptr && out_size != nullptr)
			copyBytes(data, out_data, out_size);
		return 1;
	}
	catch (const std::exception& e)
	{
		setError(out_error, std::string("failed to read VST3 component state: ") + e.what());
		return 0;
	}
	catch (...)
	{
		setError(out_error, "failed to read VST3 component state with an unknown exception");
		return 0;
	}
}

extern "C" int pwvst3_instance_set_component_state(pwvst3_instance* instance, const uint8_t* data,
                                                    int32_t size, char** out_error)
{
	clearOutputs(out_error);
	if (instance == nullptr)
	{
		setError(out_error, "invalid VST3 instance");
		return 0;
	}
	try
	{
		std::string error;
		if (!instance->impl.setComponentState(data, size, error))
		{
			setError(out_error, error);
			return 0;
		}
		return 1;
	}
	catch (const std::exception& e)
	{
		setError(out_error, std::string("failed to write VST3 component state: ") + e.what());
		return 0;
	}
	catch (...)
	{
		setError(out_error, "failed to write VST3 component state with an unknown exception");
		return 0;
	}
}

extern "C" int pwvst3_instance_get_controller_state(pwvst3_instance* instance, uint8_t** out_data,
                                                     int32_t* out_size, char** out_error)
{
	clearOutputs(out_error);
	if (out_data != nullptr)
		*out_data = nullptr;
	if (out_size != nullptr)
		*out_size = 0;
	if (instance == nullptr)
	{
		setError(out_error, "invalid VST3 instance");
		return 0;
	}
	try
	{
		std::vector<uint8_t> data;
		std::string error;
		if (!instance->impl.controllerState(data, error))
		{
			setError(out_error, error);
			return 0;
		}
		if (out_data != nullptr && out_size != nullptr)
			copyBytes(data, out_data, out_size);
		return 1;
	}
	catch (const std::exception& e)
	{
		setError(out_error, std::string("failed to read VST3 controller state: ") + e.what());
		return 0;
	}
	catch (...)
	{
		setError(out_error, "failed to read VST3 controller state with an unknown exception");
		return 0;
	}
}

extern "C" int pwvst3_instance_set_controller_state(pwvst3_instance* instance, const uint8_t* data,
                                                     int32_t size, char** out_error)
{
	clearOutputs(out_error);
	if (instance == nullptr)
	{
		setError(out_error, "invalid VST3 instance");
		return 0;
	}
	try
	{
		std::string error;
		if (!instance->impl.setControllerState(data, size, error))
		{
			setError(out_error, error);
			return 0;
		}
		return 1;
	}
	catch (const std::exception& e)
	{
		setError(out_error, std::string("failed to write VST3 controller state: ") + e.what());
		return 0;
	}
	catch (...)
	{
		setError(out_error, "failed to write VST3 controller state with an unknown exception");
		return 0;
	}
}

extern "C" int pwvst3_instance_create_view(pwvst3_instance* instance, char** out_error)
{
	clearOutputs(out_error);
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

extern "C" void pwvst3_instance_destroy_view(pwvst3_instance* instance)
{
	if (instance != nullptr)
		instance->impl.destroyView();
}

extern "C" int pwvst3_instance_view_size(pwvst3_instance* instance, int32_t* width,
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

extern "C" int pwvst3_instance_view_can_resize(pwvst3_instance* instance)
{
	return instance != nullptr && instance->impl.viewCanResize() ? 1 : 0;
}

extern "C" int pwvst3_instance_view_check_size(pwvst3_instance* instance, int32_t* width,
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

extern "C" int pwvst3_instance_view_attach(pwvst3_instance* instance, uint64_t parent,
                                            char** out_error)
{
	clearOutputs(out_error);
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

extern "C" void pwvst3_instance_view_detach(pwvst3_instance* instance)
{
	if (instance != nullptr)
		instance->impl.detachView();
}

extern "C" int pwvst3_instance_view_on_size(pwvst3_instance* instance, int32_t width,
                                             int32_t height, char** out_error)
{
	clearOutputs(out_error);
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

extern "C" void pwvst3_instance_view_focus(pwvst3_instance* instance, int focused)
{
	if (instance != nullptr)
		instance->impl.viewFocus(focused != 0);
}

extern "C" int pwvst3_instance_take_view_resize(pwvst3_instance* instance, int32_t* width,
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

extern "C" int32_t pwvst3_instance_runloop_fd_count(pwvst3_instance* instance)
{
	return instance != nullptr ? instance->impl.runLoopFDCount() : 0;
}

extern "C" int32_t pwvst3_instance_runloop_fds(pwvst3_instance* instance, int32_t* fds,
                                                int32_t capacity)
{
	return instance != nullptr ? instance->impl.runLoopFDs(fds, capacity) : 0;
}

extern "C" void pwvst3_instance_runloop_dispatch_fd(pwvst3_instance* instance, int32_t fd)
{
	if (instance != nullptr)
		instance->impl.dispatchRunLoopFD(fd);
}

extern "C" void pwvst3_instance_runloop_pump_timers(pwvst3_instance* instance)
{
	if (instance != nullptr)
		instance->impl.pumpRunLoopTimers();
}
