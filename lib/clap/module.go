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
	"strings"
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
	// SampleRate, MinFrames and MaxFrames override the defaults used when
	// Module.Probe opens temporary instances. Zero values use the standard
	// defaults (44100 Hz, 1 and 8192 frames).
	SampleRate float64
	MinFrames  uint32
	MaxFrames  uint32
	// KeepModuleLoaded leaves the shared library mapped and initialized after
	// Module.Close. The policy is sticky per absolute path: once any Module
	// requests it for a path, later Modules and Instances for the same path
	// leave the library loaded too (CL-17). This is intended for hosts that run
	// until process exit.
	KeepModuleLoaded bool
}

// OpenOptions controls how an instance is opened.
type OpenOptions struct {
	// PluginID selects one plugin in a bundled library. When empty, the
	// library must expose exactly one plugin; otherwise ErrMultiplePlugins is
	// returned.
	PluginID string
	// SampleRate is the default passed to Activate when its sample rate is
	// zero or invalid. It defaults to 44100.
	SampleRate float64
	// MinFrames and MaxFrames are the defaults Activate uses when its frame
	// arguments are zero. MaxFrames defaults to 8192 and is capped at
	// MaxBlockFrames. An explicit Activate argument always wins (CL-02).
	MinFrames uint32
	MaxFrames uint32
	// Debug enables progress logging for this instance.
	Debug func(string)
	// KeepModuleLoaded leaves the shared library mapped after Close when no
	// other Module or Instance still uses it. The policy is sticky per
	// absolute path, so a later Open for the same path reuses the initialized
	// entry without calling clap_entry.init again (CL-17).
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
	refs        int
	mu          sync.Mutex
}

// moduleEntries shares one moduleEntry per absolute .clap path. CLAP calls
// clap_entry.init once per library and deinit once when the last user is gone;
// opening the same library through two independent Modules must therefore
// share the entry instead of calling init twice (CL-17).
//
// The registry lock is held while an entry is loaded so two concurrent Opens
// cannot both initialize the same library. Entry methods never take the
// registry lock while holding entry.mu: release forgets the entry only after
// unlocking it.
var moduleEntries = struct {
	sync.Mutex
	byPath map[string]*moduleEntry
}{byPath: make(map[string]*moduleEntry)}

// acquireModuleEntry returns a retained entry for path. A new entry is loaded
// only when no usable entry is registered; a dormant KeepModuleLoaded entry is
// reused without calling clap_entry.init again.
func acquireModuleEntry(path string, keepLoaded bool, debug func(string)) (*moduleEntry, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, &Error{Path: path, Op: "open", Message: err.Error(), Kind: err}
	}

	moduleEntries.Lock()
	defer moduleEntries.Unlock()

	if entry := moduleEntries.byPath[abs]; entry != nil {
		entry.mu.Lock()
		if !entry.closed && entry.ptr != nil {
			entry.refs++
			if keepLoaded {
				entry.keepLoaded = true
			}
			entry.mu.Unlock()
			return entry, nil
		}
		entry.mu.Unlock()
		delete(moduleEntries.byPath, abs)
	}

	entry, err := openModuleEntry(abs, keepLoaded, debug)
	if err != nil {
		return nil, err
	}
	moduleEntries.byPath[abs] = entry
	return entry, nil
}

// forgetModuleEntry removes e from the registry if it is still the registered
// entry for its path. A new entry may have replaced it while release was
// closing the old one.
func forgetModuleEntry(e *moduleEntry) {
	if e == nil {
		return
	}
	moduleEntries.Lock()
	defer moduleEntries.Unlock()
	if moduleEntries.byPath[e.path] == e {
		delete(moduleEntries.byPath, e.path)
	}
}

func openModuleEntry(path string, keepLoaded bool, debug func(string)) (*moduleEntry, error) {
	if !platformSupported(runtime.GOOS) {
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
		refs:       1,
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

// retain takes one reference to the entry. It reports false when the entry has
// already been released.
func (e *moduleEntry) retain() bool {
	if e == nil {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || e.ptr == nil {
		return false
	}
	e.refs++
	return true
}

// markKeepLoaded makes the keep-loaded policy sticky. Callers use it only
// after an operation that needs the mapping to survive has succeeded, so a
// failed Open cannot leave the library initialized by accident.
func (e *moduleEntry) markKeepLoaded() {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.closed {
		e.keepLoaded = true
	}
}

// release drops one reference. When the last reference is gone, the entry is
// either kept initialized for a later Open (KeepModuleLoaded) or deinitialized
// and unloaded and removed from the path registry. It is safe to call more
// than once. The closing work runs under the same mutex as retain, so a
// concurrent retain can never observe an entry that is in the middle of being
// torn down.
func (e *moduleEntry) release() {
	if e == nil {
		return
	}
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	if e.refs > 0 {
		e.refs--
	}
	if e.refs > 0 {
		e.mu.Unlock()
		return
	}
	if e.keepLoaded {
		debugf(e.debug, "keeping CLAP library %s loaded", e.path)
		e.mu.Unlock()
		return
	}
	e.closeLocked()
	e.mu.Unlock()
	forgetModuleEntry(e)
}

// close force-closes the entry. It is used for entries that never left the
// open path, before any sharing is possible.
func (e *moduleEntry) close() {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closeLocked()
}

// closeLocked deinitializes and unloads the library. A KeepModuleLoaded entry
// is never closed through this path; release leaves it initialized instead.
func (e *moduleEntry) closeLocked() {
	if e.closed {
		return
	}
	e.closed = true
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
// Close is idempotent. Instances opened through the module share the module's
// initialized clap_entry: the library is deinitialized only after the module
// and every instance created from it have been closed. An instance therefore
// remains usable after Module.Close. Modules opened for the same absolute path
// also share one clap_entry, so clap_entry.init/deinit run once per library
// even when independent Modules open it (CL-17).
type Module struct {
	mu sync.Mutex

	entry      *moduleEntry
	path       string
	modulePath string
	opts       Options
	version    Version
	plugins    []Info
	// descriptorErrors records descriptors that could not be decoded. They
	// are reported separately so a bundled library with one broken plugin
	// still exposes its usable plugins.
	descriptorErrors []error
	closed           bool
}

// Open loads the CLAP library at path and snapshots its descriptors. Preflight
// runs before dlopen so an obvious file mismatch is reported as a CLAP error.
//
// The path is made absolute and cleaned before it is stored. Module.Path,
// Instance.Path and Info.Path therefore do not depend on how the caller
// spelled the path or on the process working directory (X-12).
func Open(path string, opts Options) (*Module, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, &Error{Path: path, Op: "open", Message: err.Error(), Kind: err}
	}
	entry, err := acquireModuleEntry(abs, opts.KeepModuleLoaded, opts.Debug)
	if err != nil {
		return nil, err
	}
	factory, err := entry.factory()
	if err != nil {
		entry.release()
		return nil, err
	}
	count := int(C.pwclap_factory_plugin_count(factory))
	debugf(opts.Debug, "clap factory: %d plugin(s)", count)
	if count <= 0 {
		entry.release()
		return nil, &Error{Path: abs, Op: "open", Message: "plugin factory exposes no plugins", Kind: ErrNotCLAP}
	}
	if count > maxPlugins {
		entry.release()
		return nil, &Error{Path: abs, Op: "open", Message: fmt.Sprintf("plugin factory reports %d plugins (limit %d)", count, maxPlugins), Kind: ErrNotCLAP}
	}

	module := &Module{
		entry:      entry,
		path:       abs,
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
		info, err := describeDescriptor(abs, d)
		if err != nil {
			failures = append(failures, fmt.Errorf("plugin %d: %w", index, err))
			continue
		}
		module.plugins = append(module.plugins, info)
	}
	if len(module.plugins) == 0 {
		entry.release()
		if err := errors.Join(failures...); err != nil {
			return nil, &Error{Path: abs, Op: "open", Message: err.Error(), Kind: ErrNotCLAP}
		}
		return nil, &Error{Path: abs, Op: "open", Message: "plugin factory exposes no usable plugins", Kind: ErrNotCLAP}
	}
	module.descriptorErrors = append([]error(nil), failures...)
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
			SampleRate:       opts.SampleRate,
			MinFrames:        opts.MinFrames,
			MaxFrames:        opts.MaxFrames,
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

// DescriptorErrors returns the descriptors that Open skipped because they
// were missing a mandatory id or name. The errors are informational: the
// module is still usable when at least one descriptor was valid. A closed
// module returns nil.
func (m *Module) DescriptorErrors() []error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil
	}
	return append([]error(nil), m.descriptorErrors...)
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

// Path returns the absolute, cleaned path passed to Open.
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
		m.entry.release()
		m.entry = nil
	}
	return nil
}

// Open creates an instance of one plugin. An empty pluginID selects the only
// plugin in the library. The instance takes its own reference to the module's
// shared clap_entry, so it remains valid after the module is closed.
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
	entry := m.entry
	m.mu.Unlock()

	debug := opts.Debug
	if debug == nil {
		debug = moduleOpts.Debug
	}
	keepLoaded := opts.KeepModuleLoaded || moduleOpts.KeepModuleLoaded
	if !entry.retain() {
		return nil, &Error{Path: m.path, Op: "open instance", Message: "closed", Kind: ErrClosed}
	}
	instance, err := openInstance(path, modulePath, selected, opts, entry, debug)
	if err != nil {
		return nil, err
	}
	if keepLoaded {
		entry.markKeepLoaded()
	}
	debugf(debug, "opened CLAP instance %s (%s)", selected.Name, selected.ID)
	return instance, nil
}

// OpenPlugin is a convenience that opens a plugin without retaining a Module.
func OpenPlugin(path, pluginID string, opts OpenOptions) (*Instance, error) {
	// Module.Open marks the shared entry keep-loaded only after the instance
	// is created successfully, so a failed OpenPlugin does not leave the
	// library initialized.
	module, err := Open(path, Options{Debug: opts.Debug})
	if err != nil {
		return nil, err
	}
	defer module.Close()
	return module.Open(pluginID, opts)
}

func selectPlugin(plugins []Info, pluginID string) (Info, error) {
	if pluginID != "" {
		// Prefer an exact match, then fall back to a case-insensitive one.
		// VST3 accepts class IDs without regard to case (CL-18); CLAP keeps
		// the same rule so -plugin-id behaves the same for both formats.
		for _, plugin := range plugins {
			if plugin.ID == pluginID {
				return copyInfo(plugin), nil
			}
		}
		for _, plugin := range plugins {
			if strings.EqualFold(plugin.ID, pluginID) {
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

// descriptorFields is the Go-side view of one clap_plugin_descriptor_t.
// Keeping the validation in a pure helper lets tests fuzz every descriptor
// field without constructing a C struct.
type descriptorFields struct {
	ID          string
	Name        string
	Vendor      string
	URL         string
	ManualURL   string
	SupportURL  string
	Version     string
	Description string
	CLAPVersion Version
	Features    []string
}

func descriptorInfo(path string, fields descriptorFields) (Info, error) {
	if fields.ID == "" || fields.Name == "" {
		return Info{}, errors.New("descriptor is missing the mandatory id or name")
	}
	features := append([]string(nil), fields.Features...)
	return Info{
		Path:        path,
		FileName:    FileNameOf(path),
		Format:      Format,
		ID:          fields.ID,
		Name:        fields.Name,
		Vendor:      fields.Vendor,
		URL:         fields.URL,
		ManualURL:   fields.ManualURL,
		SupportURL:  fields.SupportURL,
		Version:     fields.Version,
		Description: fields.Description,
		CLAPVersion: fields.CLAPVersion,
		Features:    features,
		Kind:        KindOf(features),
	}, nil
}

func describeDescriptor(path string, d *C.clap_plugin_descriptor_t) (Info, error) {
	return descriptorInfo(path, descriptorFields{
		ID:          C.GoString(d.id),
		Name:        C.GoString(d.name),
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
		Features: descriptorFeatures(d),
	})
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

// OpenIndex creates an instance selected by descriptor index. It indexes the
// usable descriptors returned by Plugins; descriptors rejected during Open do
// not occupy an index. It is the bundled-library counterpart of Open with an
// empty plugin ID.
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
	entry := m.entry
	m.mu.Unlock()

	debug := opts.Debug
	if debug == nil {
		debug = moduleOpts.Debug
	}
	keepLoaded := opts.KeepModuleLoaded || moduleOpts.KeepModuleLoaded
	if !entry.retain() {
		return nil, &Error{Path: m.path, Op: "open instance", Message: "closed", Kind: ErrClosed}
	}
	instance, err := openInstance(path, modulePath, selected, opts, entry, debug)
	if err != nil {
		return nil, err
	}
	if keepLoaded {
		entry.markKeepLoaded()
	}
	return instance, nil
}

// OpenPluginIndex is a convenience that opens a plugin by descriptor index
// without retaining a Module.
func OpenPluginIndex(path string, index int, opts OpenOptions) (*Instance, error) {
	module, err := Open(path, Options{Debug: opts.Debug})
	if err != nil {
		return nil, err
	}
	defer module.Close()
	return module.OpenIndex(index, opts)
}
