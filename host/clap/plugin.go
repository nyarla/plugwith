package clap

/*
#include <stdint.h>

#include "shim.h"
*/
import "C"

import "fmt"

// maxFeatures bounds the feature list scan. CLAP requires the list to be
// NULL terminated; the cap keeps a malformed descriptor from looping
// forever.
const maxFeatures = 256

// pluginFactory is a borrowed view of a clap_plugin_factory_t. It stays
// valid until the entry is deinitialized.
type pluginFactory struct {
	ptr *C.clap_plugin_factory_t
}

func (f *pluginFactory) pluginCount() int {
	return int(C.pw_factory_plugin_count(f.ptr))
}

// descriptor returns the descriptor of the index-th plugin, or nil when the
// plugin reports an error.
func (f *pluginFactory) descriptor(index int) *descriptor {
	ptr := C.pw_factory_plugin_descriptor(f.ptr, C.uint32_t(index))
	if ptr == nil {
		return nil
	}
	return &descriptor{ptr: ptr}
}

// descriptor is a borrowed view of a clap_plugin_descriptor_t. It is owned
// by the plugin and valid until the entry is deinitialized.
type descriptor struct {
	ptr *C.clap_plugin_descriptor_t
}

func (d *descriptor) version() Version {
	v := d.ptr.clap_version
	return Version{
		Major:    uint32(v.major),
		Minor:    uint32(v.minor),
		Revision: uint32(v.revision),
	}
}

// fields returns the strings of the descriptor. Mandatory fields that are
// missing come back empty.
func (d *descriptor) fields() (id, name, vendor, url, manualURL, supportURL, version, description string) {
	return C.GoString(d.ptr.id),
		C.GoString(d.ptr.name),
		C.GoString(d.ptr.vendor),
		C.GoString(d.ptr.url),
		C.GoString(d.ptr.manual_url),
		C.GoString(d.ptr.support_url),
		C.GoString(d.ptr.version),
		C.GoString(d.ptr.description)
}

// features returns the feature keywords of the descriptor.
func (d *descriptor) features() []string {
	var features []string
	for i := 0; i < maxFeatures; i++ {
		cstr := C.pw_descriptor_feature(d.ptr, C.uint32_t(i))
		if cstr == nil {
			break
		}
		features = append(features, C.GoString(cstr))
	}
	return features
}

// String implements fmt.Stringer for debugging.
func (d *descriptor) String() string {
	_, name, _, _, _, _, _, _ := d.fields()
	if name == "" {
		return fmt.Sprintf("descriptor(%p)", d.ptr)
	}
	return name
}
