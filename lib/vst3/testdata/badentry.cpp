// A VST3 module whose ModuleEntry rejects initialization.
#include "pluginterfaces/base/ipluginbase.h"

extern "C" {

SMTG_EXPORT_SYMBOL Steinberg::IPluginFactory* PLUGIN_API GetPluginFactory()
{
	return nullptr;
}

SMTG_EXPORT_SYMBOL bool ModuleEntry(void*)
{
	return false;
}

SMTG_EXPORT_SYMBOL bool ModuleExit()
{
	return true;
}

} // extern "C"
