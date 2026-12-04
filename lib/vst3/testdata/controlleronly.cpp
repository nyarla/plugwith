// A VST3 module that exports only an edit controller class and no audio
// module class. A host must reject it without trying to create a component.
#include <atomic>
#include <cstring>

#include "pluginterfaces/base/funknown.h"
#include "pluginterfaces/base/ipluginbase.h"
#include "pluginterfaces/vst/ivstcomponent.h"
#include "pluginterfaces/vst/ivsteditcontroller.h"

namespace {

using namespace Steinberg;

const TUID kControllerUID = INLINE_UID(0x01020304, 0x05060708, 0x090A0B0C, 0x0D0E0F10);

class Factory final : public IPluginFactory
{
public:
	tresult PLUGIN_API queryInterface(const TUID iid, void** obj) override
	{
		if (FUnknownPrivate::iidEqual(iid, FUnknown_iid) ||
		    FUnknownPrivate::iidEqual(iid, IPluginFactory_iid))
		{
			*obj = static_cast<IPluginFactory*>(this);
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

	tresult PLUGIN_API getFactoryInfo(PFactoryInfo* info) override
	{
		*info = PFactoryInfo("nyarla", "", "", 0);
		return kResultOk;
	}

	int32 PLUGIN_API countClasses() override { return 1; }

	tresult PLUGIN_API getClassInfo(int32 index, PClassInfo* info) override
	{
		if (index != 0)
			return kInvalidArgument;
		std::memset(info, 0, sizeof(*info));
		std::memcpy(info->cid, kControllerUID, sizeof(TUID));
		info->cardinality = PClassInfo::kManyInstances;
		std::strcpy(info->category, kVstComponentControllerClass);
		std::strcpy(info->name, "Controller Only");
		return kResultOk;
	}

	tresult PLUGIN_API createInstance(FIDString, FIDString, void** obj) override
	{
		*obj = nullptr;
		return kNoInterface;
	}

private:
	std::atomic<uint32> refs_{1};
};

Factory gFactory;

} // namespace

extern "C" {

SMTG_EXPORT_SYMBOL Steinberg::IPluginFactory* PLUGIN_API GetPluginFactory()
{
	gFactory.addRef();
	return &gFactory;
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
