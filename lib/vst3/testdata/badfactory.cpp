// A VST3 module whose factory entry point returns nullptr. It passes the ELF
// preflight (GetPluginFactory is exported) but must fail when the module is
// entered.
#include "pluginterfaces/base/ipluginbase.h"

extern "C" {

SMTG_EXPORT_SYMBOL Steinberg::IPluginFactory* PLUGIN_API GetPluginFactory()
{
	return nullptr;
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
