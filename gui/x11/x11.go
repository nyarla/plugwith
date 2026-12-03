// Package x11 displays VST2 and CLAP plugin editors in X11 windows.
package x11

import (
	"context"
	"fmt"
	"log"
	goruntime "runtime"
	"sync"
	"time"
	"unsafe"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	vst2host "github.com/nyarla/plugwith/format/vst2"
	"pipelined.dev/audio/vst2"
)

const (
	defaultEditorWidth    = 640
	defaultEditorHeight   = 480
	editorIdleInterval    = time.Second / 60
	editorMaxDimension    = 32767
	sizeHintPMinSize      = 1 << 4
	sizeHintPMaxSize      = 1 << 5
	wmNormalHintsSizeHint = 18

	// effEditTop is not exported by pipelined.dev/audio/vst2.
	plugEditTop = vst2.PlugEditIdle + 1
)

// VST2Editor displays a VST2 plugin editor in an X11 window.
type VST2Editor struct {
	inst   *vst2host.Instance
	plugin *vst2.Plugin
	logger *log.Logger
	debug  bool

	ready    chan error
	stop     chan struct{}
	finished chan struct{}
	done     chan struct{}

	closeOnce sync.Once
	doneOnce  sync.Once

	sizeRequests chan [2]int
}

type x11Window struct {
	id          xproto.Window
	wmProtocols xproto.Atom
	wmDelete    xproto.Atom
	wmNormal    xproto.Atom
	wmSizeHints xproto.Atom
}

// NewVST2Editor returns an editor for inst. Start actually opens the X11
// window and the plugin editor.
func NewVST2Editor(inst *vst2host.Instance, logger *log.Logger, debug bool) *VST2Editor {
	return &VST2Editor{
		inst:         inst,
		plugin:       inst.Plugin(),
		logger:       logger,
		debug:        debug,
		ready:        make(chan error, 1),
		stop:         make(chan struct{}),
		finished:     make(chan struct{}),
		done:         make(chan struct{}),
		sizeRequests: make(chan [2]int, 1),
	}
}

// Start opens the X11 window and the plugin editor. It returns after the
// editor is visible.
func (e *VST2Editor) Start(ctx context.Context) error {
	go e.run(ctx)
	if err := <-e.ready; err != nil {
		<-e.finished
		return err
	}
	return nil
}

// Close closes the editor and waits for the X11 event loop to finish. It is
// safe to call more than once.
func (e *VST2Editor) Close() {
	e.closeOnce.Do(func() { close(e.stop) })
	<-e.finished
}

// Done is closed when the user closes the editor window.
func (e *VST2Editor) Done() <-chan struct{} { return e.done }

// RequestSize implements vst2host.Host.SizeWindow. The plugin may call it
// from the GUI thread while the X11 event loop is inside a dispatch, so the
// value is handed over through a small non-blocking queue.
func (e *VST2Editor) RequestSize(width, height int) {
	if width <= 0 || height <= 0 {
		return
	}
	select {
	case e.sizeRequests <- [2]int{width, height}:
	default:
	}
}

func (e *VST2Editor) run(ctx context.Context) {
	// GUI toolkits used by plugins commonly expect all X11 calls to happen
	// on the same thread.
	goruntime.LockOSThread()
	defer goruntime.UnlockOSThread()
	defer close(e.finished)

	conn, err := xgb.NewConn()
	if err != nil {
		e.ready <- fmt.Errorf("cannot connect to X11 (is DISPLAY set?): %w", err)
		return
	}
	defer conn.Close()

	win, err := e.createWindow(conn)
	if err != nil {
		e.ready <- err
		return
	}

	e.ready <- nil
	e.loop(ctx, conn, win)

	if e.debug {
		e.logger.Printf("closing plugin editor")
	}
	e.dispatch(vst2.PlugEditClose, 0, 0, nil, 0)
	xproto.DestroyWindow(conn, win.id)
	conn.Sync()
}

func (e *VST2Editor) createWindow(conn *xgb.Conn) (*x11Window, error) {
	screen := xproto.Setup(conn).DefaultScreen(conn)
	width, height := e.editorSize()

	wid, err := xproto.NewWindowId(conn)
	if err != nil {
		return nil, fmt.Errorf("cannot allocate X11 window id: %w", err)
	}
	err = xproto.CreateWindowChecked(
		conn,
		screen.RootDepth,
		wid,
		screen.Root,
		0, 0,
		uint16(width), uint16(height),
		0,
		xproto.WindowClassInputOutput,
		screen.RootVisual,
		xproto.CwBackPixel|xproto.CwEventMask,
		[]uint32{screen.BlackPixel, xproto.EventMaskStructureNotify},
	).Check()
	if err != nil {
		return nil, fmt.Errorf("cannot create X11 window: %w", err)
	}

	title := vst2PluginName(e.inst.Info)
	if title == "" {
		title = "VST2 plugin"
	}
	if err := changeProperty8(conn, wid, xproto.AtomWmName, xproto.AtomString, []byte(title)); err != nil {
		return nil, fmt.Errorf("cannot set X11 window title: %w", err)
	}

	win := &x11Window{id: wid}

	// WM_CLASS, WM_PROTOCOLS and WM_NORMAL_HINTS are optional for displaying
	// the editor, but setting them gives the window normal desktop behavior.
	if atom, err := internAtom(conn, "WM_CLASS"); err == nil {
		class := append(append([]byte(title), 0), []byte("plugwith")...)
		class = append(class, 0)
		if err := changeProperty8(conn, wid, atom, xproto.AtomString, class); err != nil && e.debug {
			e.logger.Printf("cannot set X11 WM_CLASS: %v", err)
		}
	}

	if atom, err := internAtom(conn, "WM_PROTOCOLS"); err == nil {
		win.wmProtocols = atom
	}
	if atom, err := internAtom(conn, "WM_DELETE_WINDOW"); err == nil {
		win.wmDelete = atom
	}
	if win.wmProtocols != 0 && win.wmDelete != 0 {
		if err := changeProperty32(conn, wid, win.wmProtocols, xproto.AtomAtom, []uint32{uint32(win.wmDelete)}); err != nil && e.debug {
			e.logger.Printf("cannot set X11 WM_PROTOCOLS: %v", err)
		}
	}

	if atom, err := internAtom(conn, "WM_NORMAL_HINTS"); err == nil {
		win.wmNormal = atom
	}
	if atom, err := internAtom(conn, "WM_SIZE_HINTS"); err == nil {
		win.wmSizeHints = atom
	}
	if win.wmNormal != 0 && win.wmSizeHints != 0 {
		if err := e.setSizeHints(conn, win, width, height); err != nil && e.debug {
			e.logger.Printf("cannot set X11 size hints: %v", err)
		}
	}

	if err := xproto.MapWindowChecked(conn, wid).Check(); err != nil {
		return nil, fmt.Errorf("cannot map X11 window: %w", err)
	}
	conn.Sync()

	if e.debug {
		e.logger.Printf("opening plugin editor in X11 window 0x%x (%dx%d)", uint32(wid), width, height)
	}
	e.dispatch(vst2.PlugEditOpen, 0, 0, x11WindowHandle(wid), 0)
	e.dispatch(plugEditTop, 0, 0, nil, 0)
	return win, nil
}

func (e *VST2Editor) loop(ctx context.Context, conn *xgb.Conn, win *x11Window) {
	ticker := time.NewTicker(editorIdleInterval)
	defer ticker.Stop()

	for {
		select {
		case <-e.stop:
			return
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		if e.pumpEvents(conn, win) {
			return
		}
		e.pumpSizes(conn, win)
		e.dispatch(vst2.PlugEditIdle, 0, 0, nil, 0)
	}
}

func (e *VST2Editor) pumpEvents(conn *xgb.Conn, win *x11Window) bool {
	for {
		event, xerr := conn.PollForEvent()
		if xerr != nil {
			if e.debug {
				e.logger.Printf("X11 error: %v", xerr)
			}
			continue
		}
		if event == nil {
			return false
		}
		switch event := event.(type) {
		case xproto.DestroyNotifyEvent:
			if event.Window == win.id {
				e.signalDone()
				return true
			}
		case xproto.ClientMessageEvent:
			if event.Window == win.id &&
				event.Type == win.wmProtocols &&
				len(event.Data.Data32) > 0 &&
				xproto.Atom(event.Data.Data32[0]) == win.wmDelete {
				e.signalDone()
				return true
			}
		}
	}
}

func (e *VST2Editor) pumpSizes(conn *xgb.Conn, win *x11Window) {
	for {
		select {
		case size := <-e.sizeRequests:
			e.resize(conn, win, size[0], size[1])
		default:
			return
		}
	}
}

func (e *VST2Editor) resize(conn *xgb.Conn, win *x11Window, width, height int) {
	width, height = normalizeEditorSize(width, height)
	if win.wmNormal != 0 && win.wmSizeHints != 0 {
		if err := e.setSizeHints(conn, win, width, height); err != nil && e.debug {
			e.logger.Printf("cannot update X11 size hints: %v", err)
		}
	}
	err := xproto.ConfigureWindowChecked(
		conn,
		win.id,
		xproto.ConfigWindowWidth|xproto.ConfigWindowHeight,
		[]uint32{uint32(width), uint32(height)},
	).Check()
	if err != nil {
		if e.debug {
			e.logger.Printf("cannot resize X11 window: %v", err)
		}
		return
	}
	conn.Sync()
}

func (e *VST2Editor) setSizeHints(conn *xgb.Conn, win *x11Window, width, height int) error {
	return changeProperty32(conn, win.id, win.wmNormal, win.wmSizeHints, sizeHintValues(width, height))
}

func (e *VST2Editor) editorSize() (int, int) {
	var rect *vst2.EditorRectangle
	e.dispatch(vst2.PlugEditGetRect, 0, 0, unsafe.Pointer(&rect), 0)
	if rect == nil {
		return defaultEditorWidth, defaultEditorHeight
	}
	return normalizeEditorSize(int(rect.Right)-int(rect.Left), int(rect.Bottom)-int(rect.Top))
}

func (e *VST2Editor) dispatch(op vst2.PluginOpcode, index int32, value int64, ptr unsafe.Pointer, opt float32) uintptr {
	if e.debug {
		e.logger.Printf("editor dispatch: %s (index=%d value=%d)", op, index, value)
	}
	return e.plugin.Dispatch(op, index, value, ptr, opt)
}

func (e *VST2Editor) signalDone() {
	e.doneOnce.Do(func() { close(e.done) })
}

// x11WindowHandle converts an X11 window ID to the void* that effEditOpen
// expects. The value is an XID, not a Go pointer, so it is copied into a
// pointer instead of using a uintptr conversion that go vet rejects.
func x11WindowHandle(id xproto.Window) unsafe.Pointer {
	var ptr unsafe.Pointer
	*(*uintptr)(unsafe.Pointer(&ptr)) = uintptr(id)
	return ptr
}

func normalizeEditorSize(width, height int) (int, int) {
	if width <= 0 {
		width = defaultEditorWidth
	}
	if height <= 0 {
		height = defaultEditorHeight
	}
	if width > editorMaxDimension {
		width = editorMaxDimension
	}
	if height > editorMaxDimension {
		height = editorMaxDimension
	}
	return width, height
}

func internAtom(conn *xgb.Conn, name string) (xproto.Atom, error) {
	reply, err := xproto.InternAtom(conn, false, uint16(len(name)), name).Reply()
	if err != nil {
		return 0, err
	}
	if reply == nil {
		return 0, fmt.Errorf("empty reply for atom %q", name)
	}
	return reply.Atom, nil
}

func changeProperty8(conn *xgb.Conn, window xproto.Window, property, typ xproto.Atom, data []byte) error {
	return xproto.ChangePropertyChecked(
		conn,
		xproto.PropModeReplace,
		window,
		property,
		typ,
		8,
		uint32(len(data)),
		data,
	).Check()
}

func changeProperty32(conn *xgb.Conn, window xproto.Window, property, typ xproto.Atom, values []uint32) error {
	data := make([]byte, len(values)*4)
	for i, value := range values {
		xgb.Put32(data[i*4:], value)
	}
	return xproto.ChangePropertyChecked(
		conn,
		xproto.PropModeReplace,
		window,
		property,
		typ,
		32,
		uint32(len(values)),
		data,
	).Check()
}

// sizeHintValues builds the 18 32-bit words of an XSizeHints structure with
// fixed minimum and maximum sizes.
func sizeHintValues(width, height int) []uint32 {
	values := make([]uint32, wmNormalHintsSizeHint)
	values[0] = sizeHintPMinSize | sizeHintPMaxSize
	values[3] = uint32(width)
	values[4] = uint32(height)
	values[5] = uint32(width)
	values[6] = uint32(height)
	values[7] = uint32(width)
	values[8] = uint32(height)
	return values
}

func vst2PluginName(info *vst2host.Info) string {
	if info.PluginName != "" {
		return info.PluginName
	}
	return info.FileName
}
