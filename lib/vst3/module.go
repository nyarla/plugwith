package vst3

/*
#cgo CXXFLAGS: -std=c++17 -I${SRCDIR}/include
#cgo LDFLAGS: -lstdc++ -ldl

#include <stdlib.h>

#include "shim.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"
)

// Options controls how a module is loaded.
type Options struct {
	// Debug enables progress logging. The C++ shim writes its lines to
	// stderr; the callback is also invoked for the high-level operations
	// performed by this package.
	Debug func(string)
	// KeepModuleLoaded leaves the shared module mapped after Close. This is
	// intended for hosts that run until the process exits and for plugins
	// that crash while their module is being unloaded. It implies that the
	// module is never unloaded again in this process.
	KeepModuleLoaded bool
}

// OpenOptions controls how an instance is opened.
type OpenOptions struct {
	// ClassID selects one audio module class. It is the 32 hexadecimal
	// digit UniqueID reported by Module.Classes. When empty, the module
	// must expose exactly one audio module class.
	ClassID string
	// Debug enables progress logging for this instance.
	Debug func(string)
	// KeepModuleLoaded keeps the module mapped after the instance closes.
	KeepModuleLoaded bool
}

// Module is a loaded VST3 module. It owns one reference to the shared
// library and a snapshot of its factory and class list.
//
// Close is idempotent. Instances created by the module continue to work
// after Close: the C++ module cache keeps the library mapped until the last
// instance is closed (or forever when KeepModuleLoaded was requested).
type Module struct {
	mu sync.Mutex

	ptr        *C.pwvst3_module
	path       string
	modulePath string
	opts       Options
	factory    FactoryInfo
	classes    []ClassInfo
	closed     bool
}

// Open loads the VST3 bundle or module at path. Preflight runs before the
// dynamic loader so that a wrong file is reported as a VST3 error rather than
// as a dlopen failure.
//
// The path is made absolute and cleaned before it is stored. Module.Path,
// Instance.Path and Info.Path therefore do not depend on how the caller
// spelled the path or on the process working directory (X-12).
func Open(path string, opts Options) (*Module, error) {
	if runtimeUnsupported() {
		return nil, &Error{Path: path, Op: "open", Message: "unsupported platform", Kind: ErrUnsupported}
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, &Error{Path: path, Op: "abs", Message: err.Error()}
	}
	if err := Preflight(abs); err != nil {
		return nil, err
	}
	modulePath, err := ModulePath(abs)
	if err != nil {
		return nil, err
	}

	debug := 0
	if opts.Debug != nil {
		debug = 1
	}
	keepLoaded := 0
	if opts.KeepModuleLoaded {
		keepLoaded = 1
	}
	cpath := cString(modulePath)
	defer freeC(unsafe.Pointer(cpath))
	var outErr *C.char
	ptr := C.pwvst3_module_open(cpath, C.int(debug), C.int(keepLoaded), &outErr)
	if ptr == nil {
		return nil, withPath(takeCStringError(outErr, "failed to load VST3 module"), modulePath, "open")
	}

	module := &Module{
		ptr:        ptr,
		path:       abs,
		modulePath: modulePath,
		opts:       opts,
	}
	if !module.loadFactoryInfo() || !module.loadClasses() {
		C.pwvst3_module_close(ptr)
		return nil, &Error{
			Path:    modulePath,
			Op:      "open",
			Message: "module returned incomplete factory information",
			Kind:    ErrNotVST3,
		}
	}
	debugf(opts.Debug, "loaded module %s (%d classes)", modulePath, len(module.classes))
	return module, nil
}

// Probe loads path, describes every audio module class with a temporary
// instance and closes the module. Classes that cannot be instantiated are
// skipped; when none can be described the first error is returned.
func Probe(path string, opts Options) ([]Info, error) {
	module, err := Open(path, opts)
	if err != nil {
		return nil, err
	}
	defer module.Close()
	return module.Probe()
}

// Probe describes every audio module class of an already loaded module.
func (m *Module) Probe() ([]Info, error) {
	if m == nil {
		return nil, &Error{Op: "probe", Message: "nil module", Kind: ErrClosed}
	}
	m.mu.Lock()
	if m.closed || m.ptr == nil {
		m.mu.Unlock()
		return nil, &Error{Path: m.path, Op: "probe", Message: "closed", Kind: ErrClosed}
	}
	path, modulePath := m.path, m.modulePath
	opts := m.opts
	var audio []ClassInfo
	for _, class := range m.classes {
		if class.IsAudioModule() {
			audio = append(audio, class)
		}
	}
	m.mu.Unlock()

	if len(audio) == 0 {
		return nil, &Error{
			Path:    path,
			Op:      "probe",
			Message: "module exposes no audio module classes",
			Kind:    ErrNotVST3,
		}
	}

	infos := make([]Info, 0, len(audio))
	var failures []error
	for _, class := range audio {
		inst, err := m.Open(class.UniqueID, OpenOptions{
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
		if len(failures) == 0 {
			return nil, &Error{Path: path, Op: "probe", Message: "no audio module class could be opened"}
		}
		return nil, fmt.Errorf("%s: %w", modulePath, errors.Join(failures...))
	}
	return infos, nil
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

// ModulePath returns the absolute shared library path inside the bundle.
func (m *Module) ModulePath() string {
	if m == nil {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.modulePath
}

// FactoryInfo returns the factory metadata reported by the module.
func (m *Module) FactoryInfo() FactoryInfo {
	if m == nil {
		return FactoryInfo{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.factory
}

// Classes returns a copy of the classes exported by the module. It includes
// the edit controller class and any other non-audio classes.
func (m *Module) Classes() []ClassInfo {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ClassInfo, len(m.classes))
	copy(out, m.classes)
	return out
}

// AudioClasses returns the audio module classes exported by the module.
func (m *Module) AudioClasses() []ClassInfo {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ClassInfo, 0, len(m.classes))
	for _, class := range m.classes {
		if class.IsAudioModule() {
			out = append(out, class)
		}
	}
	return out
}

// Close releases the module reference. It is safe to call more than once.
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
	if m.ptr != nil {
		C.pwvst3_module_close(m.ptr)
		m.ptr = nil
	}
	debugf(m.opts.Debug, "closed module %s", m.modulePath)
	return nil
}

// Open creates an instance of one audio module class.
func (m *Module) Open(classID string, opts OpenOptions) (*Instance, error) {
	if m == nil {
		return nil, &Error{Op: "open instance", Message: "nil module", Kind: ErrClosed}
	}
	m.mu.Lock()
	if m.closed || m.ptr == nil {
		m.mu.Unlock()
		return nil, &Error{Path: m.path, Op: "open instance", Message: "closed", Kind: ErrClosed}
	}
	selected, err := selectAudioClass(m.classes, classID)
	if err != nil {
		m.mu.Unlock()
		return nil, withPath(err, m.path, "select class")
	}
	path, modulePath := m.path, m.modulePath
	moduleOpts := m.opts
	m.mu.Unlock()

	debug := opts.Debug
	if debug == nil {
		debug = moduleOpts.Debug
	}
	keepLoaded := opts.KeepModuleLoaded || moduleOpts.KeepModuleLoaded
	debugFlag := 0
	if debug != nil {
		debugFlag = 1
	}
	keepFlag := 0
	if keepLoaded {
		keepFlag = 1
	}
	cpath := cString(modulePath)
	defer freeC(unsafe.Pointer(cpath))
	cclass := cString(selected.UniqueID)
	defer freeC(unsafe.Pointer(cclass))
	var outErr *C.char
	ptr := C.pwvst3_instance_open(cpath, cclass, C.int(debugFlag), C.int(keepFlag), &outErr)
	if ptr == nil {
		return nil, withPath(takeCStringError(outErr, "failed to open VST3 instance"), modulePath, "open instance")
	}

	instance := &Instance{
		ptr:        ptr,
		path:       path,
		modulePath: modulePath,
		class:      selected,
		debug:      debug,
	}
	instance.info = instance.readInfo()
	// A concurrent Close can win between the closed check above and the C
	// call. The C++ instance owns its own module reference, so it is safe to
	// create and then discard it here.
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	if closed {
		_ = instance.Close()
		return nil, &Error{Path: path, Op: "open instance", Message: "closed", Kind: ErrClosed}
	}
	debugf(debug, "opened instance %s (%s)", selected.Name, selected.UniqueID)
	return instance, nil
}

func (m *Module) loadFactoryInfo() bool {
	if m.ptr == nil {
		return false
	}
	var info C.pwvst3_factory_info
	if C.pwvst3_module_factory_info(m.ptr, &info) == 0 {
		return false
	}
	m.factory = FactoryInfo{
		Vendor: C.GoString(&info.vendor[0]),
		URL:    C.GoString(&info.url[0]),
		Email:  C.GoString(&info.email[0]),
		Flags:  uint32(info.flags),
	}
	return true
}

func (m *Module) loadClasses() bool {
	if m.ptr == nil {
		return false
	}
	count := int(C.pwvst3_module_class_count(m.ptr))
	if count < 0 {
		return false
	}
	m.classes = make([]ClassInfo, 0, count)
	for index := 0; index < count; index++ {
		var info C.pwvst3_class_info
		if C.pwvst3_module_class_info(m.ptr, C.int32_t(index), &info) == 0 {
			continue
		}
		class := ClassInfo{
			UniqueID:    C.GoString(&info.unique_id[0]),
			Name:        C.GoString(&info.name[0]),
			Vendor:      C.GoString(&info.vendor[0]),
			Version:     C.GoString(&info.version[0]),
			SDKVersion:  C.GoString(&info.sdk_version[0]),
			Category:    C.GoString(&info.category[0]),
			SubCategory: C.GoString(&info.sub_categories[0]),
			ClassFlags:  uint32(info.class_flags),
			Cardinality: int32(info.cardinality),
		}
		if class.UniqueID == "" {
			continue
		}
		m.classes = append(m.classes, class)
	}
	return len(m.classes) > 0
}

func selectAudioClass(classes []ClassInfo, classID string) (ClassInfo, error) {
	var audio []ClassInfo
	for _, class := range classes {
		if class.IsAudioModule() {
			audio = append(audio, class)
		}
	}
	if classID == "" {
		switch len(audio) {
		case 0:
			return ClassInfo{}, &Error{
				Op:      "select class",
				Message: "module exposes no audio module classes",
				Kind:    ErrNotVST3,
			}
		case 1:
			return audio[0], nil
		default:
			ids := make([]string, 0, len(audio))
			for _, class := range audio {
				ids = append(ids, class.UniqueID)
			}
			return ClassInfo{}, &Error{
				Op:      "select class",
				Message: "module exposes multiple audio module classes; use one of " + strings.Join(ids, ", "),
				Kind:    ErrMultipleClasses,
			}
		}
	}
	for _, class := range audio {
		if strings.EqualFold(class.UniqueID, classID) {
			return class, nil
		}
	}
	return ClassInfo{}, &Error{
		Op:      "select class",
		Message: "VST3 class " + classID + " not found",
		Kind:    ErrClassNotFound,
	}
}

func debugf(debug func(string), format string, args ...any) {
	if debug != nil {
		debug(fmt.Sprintf(format, args...))
	}
}

func runtimeUnsupported() bool {
	return !linuxRuntime()
}
