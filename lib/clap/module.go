package clap

/*
#include <stdlib.h>

#include "shim.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"sync"
	"unsafe"
)

// pluginFactoryID is the factory every CLAP plugin library is expected to
// provide (see clap/factory/plugin-factory.h).
const pluginFactoryID = "clap.plugin-factory"

// maxPlugins bounds the enumeration of a bundled library.
const maxPlugins = 4096

// maxFeatures bounds a descriptor feature scan.
const maxFeatures = 256

// Options controls how a module is loaded.
type Options struct {
	// Debug receives a line for the high-level operations of this package.
	// Lower-level shim diagnostics are written to stderr by the C host log.
	Debug func(string)
	// KeepModuleLoaded leaves the shared library mapped and initialized after
	// Module.Close. This is intended for hosts that run until process exit.
	KeepModuleLoaded bool
}

// OpenOptions controls how an instance is opened.
type OpenOptions struct {
	// PluginID selects one plugin in a bundled library. When empty, the
	// library must expose exactly one plugin; otherwise ErrMultiplePlugins is
	// returned.
	PluginID string
	// SampleRate is the default reported to the plugin by Activate. It
	// defaults to 44100.
	SampleRate float64
	// MinFrames and MaxFrames are the default process block bounds used by
	// Activate. MaxFrames defaults to 8192 and is capped at MaxBlockFrames.
	MinFrames uint32
	MaxFrames uint32
	// Debug enables progress logging for this instance.
	Debug func(string)
	// KeepModuleLoaded leaves the shared library mapped after Close.
	KeepModuleLoaded bool
}

func (o OpenOptions) withDefaults() OpenOptions {
	if o.SampleRate <= 0 {
		o.SampleRate = 44100
	}
	if o.MinFrames == 0 {
		o.MinFrames = 1
	}
	if o.MaxFrames == 0 {
		o.MaxFrames = 8192
	}
	if o.MaxFrames > MaxBlockFrames {
		o.MaxFrames = MaxBlockFrames
	}
	if o.MinFrames > o.MaxFrames {
		o.MinFrames = o.MaxFrames
	}
	return o
}

// moduleEntry owns one loaded CLAP library and its clap_entry.
type moduleEntry struct {
	handle      unsafe.Pointer
	ptr         *C.clap_plugin_entry_t
	path        string
	version     Version
	initialized bool
	closed      bool
	keepLoaded  bool
	debug       func(string)
	mu          sync.Mutex
}

func openModuleEntry(path string, keepLoaded bool, debug func(string)) (*moduleEntry, error) {
	if runtime.GOOS != "linux" {
		return nil, &Error{Path: path, Op: "open", Message: "unsupported platform", Kind: ErrUnsupported}
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, &Error{Path: path, Op: "open", Message: err.Error(), Kind: err}
	}
	if err := Preflight(abs); err != nil {
		return nil, err
	}

	cpath := cString(abs)
	defer freeC(unsafe.Pointer(cpath))
	var errbuf [512]C.char
	handle := C.pwclap_dlopen(cpath, &errbuf[0], C.size_t(len(errbuf)))
	if handle == nil {
		message := C.GoString(&errbuf[0])
		if message == "" {
			message = "dlopen failed"
		}
		return nil, &Error{Path: abs, Op: "dlopen", Message: message, Kind: ErrNotCLAP}
	}
	ptr := C.pwclap_dlsym_entry(handle, &errbuf[0], C.size_t(len(errbuf)))
	if ptr == nil {
		message := C.GoString(&errbuf[0])
		if message == "" {
			message = "missing " + EntrySymbol + " symbol"
		}
		C.pwclap_dlclose(handle)
		return nil, &Error{Path: abs, Op: "dlsym", Message: message, Kind: ErrNotCLAP}
	}
	v := Version{
		Major:    uint32(ptr.clap_version.major),
		Minor:    uint32(ptr.clap_version.minor),
		Revision: uint32(ptr.clap_version.revision),
	}
	entry := &moduleEntry{
		handle:     handle,
		ptr:        ptr,
		path:       abs,
		version:    v,
		keepLoaded: keepLoaded,
		debug:      debug,
	}
	if !v.IsCompatible() {
		entry.close()
		return nil, &Error{Path: abs, Op: "open", Message: fmt.Sprintf("incompatible CLAP version %s", v), Kind: ErrNotCLAP}
	}
	if C.pwclap_entry_init(ptr, cpath) == 0 {
		// The specification says deinit must not be called when init fails.
		C.pwclap_dlclose(handle)
		entry.handle = nil
		entry.closed = true
		return nil, &Error{Path: abs, Op: "init", Message: "clap_entry init failed"}
	}
	entry.initialized = true
	debugf(debug, "loaded CLAP library %s (%s)", abs, v)
	return entry, nil
}

func (e *moduleEntry) factory() (*C.clap_plugin_factory_t, error) {
	if e == nil || e.ptr == nil {
		return nil, &Error{Op: "factory", Message: "closed", Kind: ErrClosed}
	}
	cid := cString(pluginFactoryID)
	defer freeC(unsafe.Pointer(cid))
	factory := C.pwclap_entry_factory(e.ptr, cid)
	if factory == nil {
		return nil, &Error{Path: e.path, Op: "factory", Message: "plugin does not provide " + pluginFactoryID, Kind: ErrNotCLAP}
	}
	return factory, nil
}

// close deinitializes and unloads the library. It is safe to call more than
// once. KeepModuleLoaded leaves both the initialization and the mapping alone.
func (e *moduleEntry) close() {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	e.closed = true
	if e.keepLoaded {
		debugf(e.debug, "keeping CLAP library %s loaded", e.path)
		return
	}
	if e.initialized && e.ptr != nil {
		C.pwclap_entry_deinit(e.ptr)
		e.initialized = false
	}
	if e.handle != nil {
		C.pwclap_dlclose(e.handle)
		e.handle = nil
	}
	debugf(e.debug, "unloaded CLAP library %s", e.path)
}

// Module is a loaded .clap library and a snapshot of its plugin descriptors.
// Close is idempotent. Instances opened through the module load their own copy
// of the library, so they continue to work after the module is closed.
type Module struct {
	mu sync.Mutex

	entry      *moduleEntry
	path       string
	modulePath string
	opts       Options
	version    Version
	plugins    []Info
	closed     bool
}

// Open loads the CLAP library at path and snapshots its descriptors. Preflight
// runs before dlopen so an obvious file mismatch is reported as a CLAP error.
func Open(path string, opts Options) (*Module, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, &Error{Path: path, Op: "open", Message: err.Error(), Kind: err}
	}
	entry, err := openModuleEntry(abs, opts.KeepModuleLoaded, opts.Debug)
	if err != nil {
		return nil, err
	}
	factory, err := entry.factory()
	if err != nil {
		entry.close()
		return nil, err
	}
	count := int(C.pwclap_factory_plugin_count(factory))
	debugf(opts.Debug, "clap factory: %d plugin(s)", count)
	if count <= 0 {
		entry.close()
		return nil, &Error{Path: abs, Op: "open", Message: "plugin factory exposes no plugins", Kind: ErrNotCLAP}
	}
	if count > maxPlugins {
		entry.close()
		return nil, &Error{Path: abs, Op: "open", Message: fmt.Sprintf("plugin factory reports %d plugins (limit %d)", count, maxPlugins), Kind: ErrNotCLAP}
	}

	module := &Module{
		entry:      entry,
		path:       path,
		modulePath: abs,
		opts:       opts,
		version:    entry.version,
	}
	var failures []error
	for index := 0; index < count; index++ {
		d := C.pwclap_factory_plugin_descriptor(factory, C.uint32_t(index))
		if d == nil {
			failures = append(failures, fmt.Errorf("plugin %d: no descriptor", index))
			continue
		}
		info, err := describeDescriptor(path, d)
		if err != nil {
			failures = append(failures, fmt.Errorf("plugin %d: %w", index, err))
			continue
		}
		module.plugins = append(module.plugins, info)
	}
	if len(module.plugins) == 0 {
		entry.close()
		if err := errors.Join(failures...); err != nil {
			return nil, &Error{Path: abs, Op: "open", Message: err.Error(), Kind: ErrNotCLAP}
		}
		return nil, &Error{Path: abs, Op: "open", Message: "plugin factory exposes no usable plugins", Kind: ErrNotCLAP}
	}
	if len(failures) > 0 {
		debugf(opts.Debug, "clap factory: %d broken descriptor(s): %v", len(failures), errors.Join(failures...))
	}
	return module, nil
}

// Probe loads path, opens every plugin with a temporary instance and returns
// the descriptor and capability information. Plugins that cannot be opened are
// skipped; when every plugin fails, the errors are returned.
func Probe(path string, opts Options) ([]Info, error) {
	module, err := Open(path, opts)
	if err != nil {
		return nil, err
	}
	defer module.Close()
	return module.Probe()
}

// Probe describes every plugin of an already loaded module with a temporary
// instance.
func (m *Module) Probe() ([]Info, error) {
	if m == nil {
		return nil, &Error{Op: "probe", Message: "nil module", Kind: ErrClosed}
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, &Error{Path: m.path, Op: "probe", Message: "closed", Kind: ErrClosed}
	}
	plugins := append([]Info(nil), m.plugins...)
	opts := m.opts
	m.mu.Unlock()

	infos := make([]Info, 0, len(plugins))
	var failures []error
	for _, plugin := range plugins {
		inst, err := m.Open(plugin.ID, OpenOptions{
			SampleRate:       44100,
			MaxFrames:        8192,
			Debug:            opts.Debug,
			KeepModuleLoaded: opts.KeepModuleLoaded,
		})
		if err != nil {
			failures = append(failures, err)
			continue
		}
		infos = append(infos, inst.Describe())
		_ = inst.Close()
	}
	if len(infos) == 0 {
		if err := errors.Join(failures...); err != nil {
			return nil, withPath(err, m.path, "probe")
		}
		return nil, &Error{Path: m.path, Op: "probe", Message: "no plugin could be opened"}
	}
	return infos, nil
}

// Plugins returns the descriptor-only information collected at Open.
func (m *Module) Plugins() []Info {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil
	}
	plugins := make([]Info, len(m.plugins))
	for index, plugin := range m.plugins {
		plugins[index] = copyInfo(plugin)
	}
	return plugins
}

// PluginCount returns the number of usable plugins in the library.
func (m *Module) PluginCount() int {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return 0
	}
	return len(m.plugins)
}

// Path returns the path passed to Open.
func (m *Module) Path() string {
	if m == nil {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.path
}

// ModulePath returns the absolute library path that was loaded.
func (m *Module) ModulePath() string {
	if m == nil {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.modulePath
}

// CLAPVersion returns the version the library was built against.
func (m *Module) CLAPVersion() Version {
	if m == nil {
		return Version{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.version
}

// Close deinitializes and unloads the library. It is safe to call more than
// once. KeepModuleLoaded leaves the library mapped.
func (m *Module) Close() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil
	}
	m.closed = true
	if m.entry != nil {
		m.entry.close()
		m.entry = nil
	}
	return nil
}

// Open creates an instance of one plugin. An empty pluginID selects the only
// plugin in the library. The instance loads its own reference to the library,
// so it remains valid after the module is closed.
func (m *Module) Open(pluginID string, opts OpenOptions) (*Instance, error) {
	if m == nil {
		return nil, &Error{Op: "open instance", Message: "nil module", Kind: ErrClosed}
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, &Error{Path: m.path, Op: "open instance", Message: "closed", Kind: ErrClosed}
	}
	selected, err := selectPlugin(m.plugins, pluginID)
	if err != nil {
		m.mu.Unlock()
		return nil, withPath(err, m.path, "select plugin")
	}
	path, modulePath := m.path, m.modulePath
	moduleOpts := m.opts
	m.mu.Unlock()

	debug := opts.Debug
	if debug == nil {
		debug = moduleOpts.Debug
	}
	keepLoaded := opts.KeepModuleLoaded || moduleOpts.KeepModuleLoaded
	instance, err := openInstance(path, modulePath, selected, opts, keepLoaded, debug)
	if err != nil {
		return nil, err
	}
	debugf(debug, "opened CLAP instance %s (%s)", selected.Name, selected.ID)
	return instance, nil
}

// OpenPlugin is a convenience that opens a plugin without retaining a Module.
func OpenPlugin(path, pluginID string, opts OpenOptions) (*Instance, error) {
	module, err := Open(path, Options{Debug: opts.Debug, KeepModuleLoaded: opts.KeepModuleLoaded})
	if err != nil {
		return nil, err
	}
	defer module.Close()
	return module.Open(pluginID, opts)
}

func selectPlugin(plugins []Info, pluginID string) (Info, error) {
	if pluginID != "" {
		for _, plugin := range plugins {
			if plugin.ID == pluginID {
				return copyInfo(plugin), nil
			}
		}
		return Info{}, &Error{Op: "select plugin", Message: fmt.Sprintf("plugin %q not found", pluginID), Kind: ErrPluginNotFound}
	}
	if len(plugins) == 0 {
		return Info{}, &Error{Op: "select plugin", Message: "library exposes no plugins", Kind: ErrPluginNotFound}
	}
	if len(plugins) > 1 {
		return Info{}, &Error{Op: "select plugin", Message: fmt.Sprintf("library exposes %d plugins; pass a plugin ID", len(plugins)), Kind: ErrMultiplePlugins}
	}
	return copyInfo(plugins[0]), nil
}

func describeDescriptor(path string, d *C.clap_plugin_descriptor_t) (Info, error) {
	id := C.GoString(d.id)
	name := C.GoString(d.name)
	if id == "" || name == "" {
		return Info{}, errors.New("descriptor is missing the mandatory id or name")
	}
	features := descriptorFeatures(d)
	return Info{
		Path:        path,
		FileName:    FileNameOf(path),
		Format:      Format,
		ID:          id,
		Name:        name,
		Vendor:      C.GoString(d.vendor),
		URL:         C.GoString(d.url),
		ManualURL:   C.GoString(d.manual_url),
		SupportURL:  C.GoString(d.support_url),
		Version:     C.GoString(d.version),
		Description: C.GoString(d.description),
		CLAPVersion: Version{
			Major:    uint32(d.clap_version.major),
			Minor:    uint32(d.clap_version.minor),
			Revision: uint32(d.clap_version.revision),
		},
		Features: features,
		Kind:     KindOf(features),
	}, nil
}

func descriptorFeatures(d *C.clap_plugin_descriptor_t) []string {
	var features []string
	for index := 0; index < maxFeatures; index++ {
		feature := C.pwclap_descriptor_feature(d, C.uint32_t(index))
		if feature == nil {
			break
		}
		features = append(features, C.GoString(feature))
	}
	return features
}

func debugf(debug func(string), format string, args ...any) {
	if debug != nil {
		debug(fmt.Sprintf(format, args...))
	}
}

// OpenIndex creates an instance selected by descriptor index. It is the
// bundled-library counterpart of Open with an empty plugin ID.
func (m *Module) OpenIndex(index int, opts OpenOptions) (*Instance, error) {
	if m == nil {
		return nil, &Error{Op: "open instance", Message: "nil module", Kind: ErrClosed}
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, &Error{Path: m.path, Op: "open instance", Message: "closed", Kind: ErrClosed}
	}
	if index < 0 || index >= len(m.plugins) {
		m.mu.Unlock()
		return nil, &Error{Path: m.path, Op: "open instance", Message: fmt.Sprintf("plugin index %d out of range", index), Kind: ErrPluginNotFound}
	}
	selected := copyInfo(m.plugins[index])
	path, modulePath := m.path, m.modulePath
	moduleOpts := m.opts
	m.mu.Unlock()

	debug := opts.Debug
	if debug == nil {
		debug = moduleOpts.Debug
	}
	keepLoaded := opts.KeepModuleLoaded || moduleOpts.KeepModuleLoaded
	return openInstance(path, modulePath, selected, opts, keepLoaded, debug)
}

// OpenPluginIndex is a convenience that opens a plugin by descriptor index
// without retaining a Module.
func OpenPluginIndex(path string, index int, opts OpenOptions) (*Instance, error) {
	module, err := Open(path, Options{Debug: opts.Debug, KeepModuleLoaded: opts.KeepModuleLoaded})
	if err != nil {
		return nil, err
	}
	defer module.Close()
	return module.OpenIndex(index, opts)
}
