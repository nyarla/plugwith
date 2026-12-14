package x11

import (
	"fmt"
	"log"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/nyarla/plugwith/format/vst3"
	"github.com/nyarla/plugwith/host"
)

// VST3Editor displays a VST3 plugin editor in an X11 window.
//
// VST3 wants the editor view and the Linux IRunLoop callbacks on the plugin's
// main thread. Start, Pump and Close therefore do not create a goroutine; the
// JACK client's main loop must call them.
type VST3Editor struct {
	inst   *vst3.Instance
	logger *log.Logger
	debug  bool

	conn *xgb.Conn
	win  *x11Window

	width  int
	height int

	created    bool
	attached   bool
	windowGone bool
	closed     bool

	started         time.Time
	checkedChildren bool
	focusedOnce     bool
	lastEmbedCheck  time.Time
	lastRunLoopErr  string
	announced       map[xproto.Window]bool
	observed        map[xproto.Window]bool

	pump      eventPump
	closeOnce sync.Once
	doneOnce  sync.Once
	done      chan struct{}
}

// NewVST3Editor returns an editor for inst.
func NewVST3Editor(inst *vst3.Instance, logger *log.Logger, debug bool) *VST3Editor {
	return &VST3Editor{
		inst:   inst,
		logger: logger,
		debug:  debug,
		done:   make(chan struct{}),
	}
}

// Start creates the plugin view and the X11 window that hosts it. It must run
// on the plugin's main thread.
func (e *VST3Editor) Start() error {
	if err := e.start(); err != nil {
		e.Close()
		return err
	}
	return nil
}

func (e *VST3Editor) start() error {
	if err := e.inst.CreateView(); err != nil {
		return err
	}
	e.created = true

	width, height, ok := e.inst.ViewSize()
	if !ok {
		width, height = defaultEditorWidth, defaultEditorHeight
	}
	e.width, e.height = normalizeEditorSize(width, height)

	conn, err := xgb.NewConn()
	if err != nil {
		return fmt.Errorf("cannot connect to X11 (is DISPLAY set?): %w", err)
	}
	e.conn = conn

	win, err := e.createWindow(conn, e.width, e.height)
	if err != nil {
		return err
	}
	e.win = win

	if !e.inst.ViewCanResize() {
		if err := e.setSizeHints(e.width, e.height); err != nil && e.debug {
			e.logger.Printf("cannot set X11 size hints: %v", err)
		}
	}
	if err := xproto.MapWindowChecked(conn, win.id).Check(); err != nil {
		return fmt.Errorf("cannot map X11 window: %w", err)
	}
	conn.Sync()
	if !e.waitViewable(200*time.Millisecond) && e.debug {
		e.logger.Printf("VST3 editor host window did not become viewable before embedding")
	}

	if err := e.inst.AttachView(uintptr(win.id)); err != nil {
		return err
	}
	e.attached = true

	// attached() may call IPlugFrame::resizeView before returning.
	e.applyPendingResize()
	e.embedChildren()
	e.started = time.Now()
	if e.debug {
		e.logger.Printf("opened VST3 editor in X11 window 0x%x (%dx%d)",
			uint32(win.id), e.width, e.height)
	}
	return nil
}

// Done is closed when the editor is no longer usable.
func (e *VST3Editor) Done() <-chan struct{} { return e.done }

// Pump processes X11 events, IRunLoop timers and plugin resize requests. It
// returns false when the editor should be closed. It must run on the plugin's
// main thread.
func (e *VST3Editor) Pump() bool {
	if e.closed {
		return false
	}
	if e.conn != nil && e.pumpEvents() {
		e.signalDone()
		return false
	}

	e.dispatchRunLoop()
	e.applyPendingResize()

	if e.attached &&
		time.Since(e.started) < 3*time.Second &&
		time.Since(e.lastEmbedCheck) > 200*time.Millisecond {
		e.lastEmbedCheck = time.Now()
		e.embedChildren()
	}
	if !e.checkedChildren && time.Since(e.started) > 500*time.Millisecond {
		e.checkedChildren = true
		if e.debug {
			e.logWindowTree()
		}
		if !e.hasViewableChild() {
			e.logger.Printf("VST3 editor has no viewable child window")
		}
	}
	return true
}

// Close destroys the editor view and the X11 window. It must run on the
// plugin's main thread.
func (e *VST3Editor) Close() {
	e.closeOnce.Do(func() {
		e.closed = true
		if e.created {
			if e.attached && !e.windowGone {
				e.inst.SetViewFocus(false)
			}
			e.inst.DestroyView()
			e.created = false
			e.attached = false
		}
		if e.conn != nil && e.win != nil && !e.windowGone {
			xproto.DestroyWindow(e.conn, e.win.id)
			e.conn.Sync()
		}
		if e.conn != nil {
			e.conn.Close()
			e.conn = nil
		}
		e.signalDone()
	})
}

// dispatchRunLoop polls the file descriptors registered by the plugin and
// fires its timers. VSTGUI, DPF/DGL and JUCE-based VST3 UIs need this to paint
// and process input.
func (e *VST3Editor) dispatchRunLoop() {
	if e.inst == nil {
		return
	}
	fds := e.inst.RunLoopFDs()
	if len(fds) > 0 {
		var set syscall.FdSet
		bitsPerWord := int(unsafe.Sizeof(set.Bits[0]) * 8)
		maxFD := -1
		unique := make(map[int]bool, len(fds))
		for _, fd := range fds {
			if fd < 0 || fd >= len(set.Bits)*bitsPerWord || unique[fd] {
				continue
			}
			unique[fd] = true
			set.Bits[fd/bitsPerWord] |= 1 << (uint(fd) % uint(bitsPerWord))
			if fd > maxFD {
				maxFD = fd
			}
		}
		if maxFD >= 0 {
			timeout := syscall.Timeval{}
			n, err := syscall.Select(maxFD+1, &set, nil, nil, &timeout)
			if err != nil && err != syscall.EINTR {
				if e.debug && err.Error() != e.lastRunLoopErr {
					e.lastRunLoopErr = err.Error()
					e.logger.Printf("VST3 IRunLoop select failed: %v", err)
				}
			} else if n > 0 {
				e.lastRunLoopErr = ""
				for fd := range unique {
					if set.Bits[fd/bitsPerWord]&(1<<(uint(fd)%uint(bitsPerWord))) != 0 {
						e.inst.DispatchRunLoopFD(fd)
					}
				}
			} else {
				e.lastRunLoopErr = ""
			}
		}
	}
	e.inst.PumpRunLoopTimers()
}

func (e *VST3Editor) applyPendingResize() {
	for attempt := 0; attempt < 8; attempt++ {
		width, height, ok := e.inst.TakeViewResize()
		if !ok {
			return
		}
		width, height = normalizeEditorSize(width, height)
		if width == e.width && height == e.height {
			continue
		}
		e.width, e.height = width, height
		e.configureWindow(width, height)
		if err := e.inst.OnViewSize(width, height); err != nil && e.debug {
			e.logger.Printf("VST3 editor rejected plugin resize: %v", err)
		}
	}
}

func (e *VST3Editor) applyUserResize(width, height int) {
	width, height = normalizeEditorSize(width, height)
	if !e.inst.ViewCanResize() {
		e.configureWindow(e.width, e.height)
		return
	}
	if adjustedWidth, adjustedHeight, ok := e.inst.CheckViewSize(width, height); ok {
		width, height = normalizeEditorSize(adjustedWidth, adjustedHeight)
	}
	if e.debug {
		e.logger.Printf("VST3 editor resize request: %dx%d -> %dx%d", e.width, e.height, width, height)
	}
	e.width, e.height = width, height
	e.configureWindow(width, height)
	if err := e.inst.OnViewSize(width, height); err != nil && e.debug {
		e.logger.Printf("VST3 editor rejected resize: %v", err)
	}
}

func (e *VST3Editor) configureWindow(width, height int) {
	if e.conn == nil || e.win == nil {
		return
	}
	if !e.inst.ViewCanResize() {
		if err := e.setSizeHints(width, height); err != nil && e.debug {
			e.logger.Printf("cannot update X11 size hints: %v", err)
		}
	}
	err := xproto.ConfigureWindowChecked(
		e.conn,
		e.win.id,
		xproto.ConfigWindowWidth|xproto.ConfigWindowHeight,
		[]uint32{uint32(width), uint32(height)},
	).Check()
	if err != nil {
		if e.debug {
			e.logger.Printf("cannot resize X11 window: %v", err)
		}
		return
	}
	e.conn.Sync()
}

func (e *VST3Editor) createWindow(conn *xgb.Conn, width, height int) (*x11Window, error) {
	screen := xproto.Setup(conn).DefaultScreen(conn)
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
		xproto.CwBackPixel|xproto.CwEventMask|xproto.CwColormap,
		[]uint32{
			screen.BlackPixel,
			xproto.EventMaskStructureNotify |
				xproto.EventMaskSubstructureNotify |
				xproto.EventMaskFocusChange |
				xproto.EventMaskButtonPress,
			uint32(screen.DefaultColormap),
		},
	).Check()
	if err != nil {
		return nil, fmt.Errorf("cannot create X11 window: %w", err)
	}

	title := host.DisplayName(e.inst.Info.PluginName, e.inst.Info.FileName)
	if title == "" {
		title = "VST3 plugin"
	}
	if err := changeProperty8(conn, wid, xproto.AtomWmName, xproto.AtomString, []byte(title)); err != nil {
		return nil, fmt.Errorf("cannot set X11 window title: %w", err)
	}

	win := &x11Window{id: wid}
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
	if atom, err := internAtom(conn, "WM_HINTS"); err == nil {
		values := []uint32{
			1<<0 | 1<<1,
			1,
			1,
			0, 0, 0, 0, 0, 0,
		}
		if err := changeProperty32(conn, wid, atom, atom, values); err != nil && e.debug {
			e.logger.Printf("cannot set X11 WM_HINTS: %v", err)
		}
	}
	if atom, err := internAtom(conn, "WM_NORMAL_HINTS"); err == nil {
		win.wmNormal = atom
	}
	if atom, err := internAtom(conn, "WM_SIZE_HINTS"); err == nil {
		win.wmSizeHints = atom
	}
	conn.Sync()
	return win, nil
}

func (e *VST3Editor) setSizeHints(width, height int) error {
	if e.conn == nil || e.win == nil || e.win.wmNormal == 0 || e.win.wmSizeHints == 0 {
		return nil
	}
	return changeProperty32(e.conn, e.win.id, e.win.wmNormal, e.win.wmSizeHints, sizeHintValues(width, height))
}

func (e *VST3Editor) waitViewable(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		attrs, err := xproto.GetWindowAttributes(e.conn, e.win.id).Reply()
		if err == nil && attrs != nil && attrs.MapState == xproto.MapStateViewable {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func (e *VST3Editor) pumpEvents() bool {
	for {
		event, xerr := e.conn.PollForEvent()
		if xerr != nil {
			if e.debug {
				e.logger.Printf("X11 error: %v", xerr)
			}
			if e.pump.failed() {
				e.logger.Printf("X11 event polling failed %d times in a row; closing the VST3 editor: %v", e.pump.errors, xerr)
				e.signalDone()
				return true
			}
			continue
		}
		if event == nil {
			if e.pump.connectionLost(e.conn) {
				e.logger.Printf("X11 connection is no longer usable; closing the VST3 editor")
				e.signalDone()
				return true
			}
			return false
		}
		e.pump.ok()
		switch event := event.(type) {
		case xproto.DestroyNotifyEvent:
			if e.win != nil && event.Window == e.win.id {
				e.windowGone = true
				e.logger.Printf("VST3 editor X11 window was destroyed")
				return true
			}
			delete(e.announced, event.Window)
			delete(e.observed, event.Window)
		case xproto.ClientMessageEvent:
			if e.win != nil &&
				event.Window == e.win.id &&
				event.Type == e.win.wmProtocols &&
				len(event.Data.Data32) > 0 &&
				xproto.Atom(event.Data.Data32[0]) == e.win.wmDelete {
				e.logger.Printf("VST3 editor X11 window close was requested")
				return true
			}
		case xproto.ConfigureNotifyEvent:
			if e.win != nil && event.Window == e.win.id {
				width, height := int(event.Width), int(event.Height)
				if width != e.width || height != e.height {
					e.applyUserResize(width, height)
				}
			}
		case xproto.ReparentNotifyEvent:
			if e.win != nil && event.Parent == e.win.id {
				e.embedChildren()
			}
		case xproto.FocusInEvent:
			if e.containsWindow(event.Event) {
				e.inst.SetViewFocus(true)
				if e.win != nil && event.Event == e.win.id {
					e.focusChild()
				}
			}
		case xproto.FocusOutEvent:
			if !e.hostHasFocus() {
				e.inst.SetViewFocus(false)
				child := event.Event
				if e.win != nil && child == e.win.id {
					child = e.focusChildWindow()
				}
				if child != 0 && e.win != nil && child != e.win.id && e.hasXEmbedInfo(child) {
					if atom, err := internAtom(e.conn, "_XEMBED"); err == nil && atom != 0 {
						e.sendXEmbed(child, atom, 5, 0, 0, 0) // FOCUS_OUT
					}
				}
			}
		case xproto.ButtonPressEvent:
			if e.containsWindow(event.Event) {
				target := event.Event
				if e.win != nil && target == e.win.id {
					target = e.focusChildWindow()
				}
				e.focusWindow(target)
			}
		case xproto.PropertyNotifyEvent:
			if e.containsWindow(event.Window) {
				if atom, err := internAtom(e.conn, "_XEMBED_INFO"); err == nil && event.Atom == atom {
					e.embedChildren()
				}
			}
		}
	}
}

// embedChildren maps the plugin's X11 child window and sends the XEMBED
// EMBEDDED_NOTIFY message. VSTGUI and other toolkits create an _XEMBED_INFO
// property and wait for that message before mapping the editor.
func (e *VST3Editor) embedChildren() {
	if e.conn == nil || e.win == nil {
		return
	}
	xembedAtom, _ := internAtom(e.conn, "_XEMBED")
	infoAtom, _ := internAtom(e.conn, "_XEMBED_INFO")
	if xembedAtom == 0 {
		return
	}
	if e.announced == nil {
		e.announced = make(map[xproto.Window]bool)
	}
	if e.observed == nil {
		e.observed = make(map[xproto.Window]bool)
	}

	var mapped bool
	for _, child := range e.windowChildren(e.win.id, 4) {
		attrs, err := xproto.GetWindowAttributes(e.conn, child).Reply()
		if err != nil || attrs == nil {
			continue
		}
		if !e.observed[child] {
			e.observed[child] = true
			if err := xproto.ChangeWindowAttributesChecked(e.conn, child,
				xproto.CwEventMask,
				[]uint32{uint32(xproto.EventMaskStructureNotify |
					xproto.EventMaskPropertyChange |
					xproto.EventMaskFocusChange |
					xproto.EventMaskButtonPress)},
			).Check(); err != nil && e.debug {
				e.logger.Printf("cannot select events on VST3 editor child 0x%x: %v", uint32(child), err)
			}
		}

		embedded, _ := e.xembedState(child, infoAtom)
		if !e.announced[child] {
			e.announced[child] = true
			if e.debug {
				e.logger.Printf("embedding VST3 editor child 0x%x (xembed=%v)", uint32(child), embedded)
			}
			if embedded {
				e.sendXEmbed(child, xembedAtom, 0, 0, uint32(e.win.id), 0) // EMBEDDED_NOTIFY
			}
		}
		if attrs.MapState != xproto.MapStateViewable {
			if err := xproto.MapWindowChecked(e.conn, child).Check(); err != nil {
				if e.debug {
					e.logger.Printf("cannot map VST3 editor child 0x%x: %v", uint32(child), err)
				}
				continue
			}
			if e.hasXEmbedInfo(child) {
				e.sendXEmbed(child, xembedAtom, 1, 0, 0, 0) // WINDOW_ACTIVATE
			}
			mapped = true
		}
	}
	e.conn.Sync()
	if !e.focusedOnce && (mapped || e.hasViewableChild()) {
		e.focusedOnce = true
		e.focusChild()
	}
}

func (e *VST3Editor) xembedState(window xproto.Window, infoAtom xproto.Atom) (embedded, mapped bool) {
	value := e.xembedProperty(window, infoAtom)
	if value == nil {
		return false, true
	}
	return true, xgb.Get32(value[4:])&1 != 0
}

func (e *VST3Editor) hasViewableChild() bool {
	if e.conn == nil || e.win == nil {
		return false
	}
	for _, child := range e.windowChildren(e.win.id, 4) {
		attrs, err := xproto.GetWindowAttributes(e.conn, child).Reply()
		if err == nil && attrs != nil && attrs.MapState == xproto.MapStateViewable {
			return true
		}
	}
	return false
}

func (e *VST3Editor) hostHasFocus() bool {
	if e.conn == nil || e.win == nil {
		return false
	}
	reply, err := xproto.GetInputFocus(e.conn).Reply()
	if err != nil || reply == nil {
		return false
	}
	return e.containsWindow(reply.Focus)
}

func (e *VST3Editor) containsWindow(window xproto.Window) bool {
	if e.win == nil {
		return false
	}
	if window == e.win.id {
		return true
	}
	for _, child := range e.windowChildren(e.win.id, 4) {
		if child == window {
			return true
		}
	}
	return false
}

func (e *VST3Editor) focusChild() {
	e.focusWindow(e.focusChildWindow())
}

func (e *VST3Editor) focusWindow(window xproto.Window) {
	if e.conn == nil || e.win == nil || window == 0 || window == e.win.id {
		return
	}
	attrs, err := xproto.GetWindowAttributes(e.conn, window).Reply()
	if err != nil || attrs == nil || attrs.MapState != xproto.MapStateViewable {
		return
	}
	xproto.SetInputFocus(e.conn, xproto.InputFocusParent, window, xproto.TimeCurrentTime)
	if e.hasXEmbedInfo(window) {
		if atom, err := internAtom(e.conn, "_XEMBED"); err == nil && atom != 0 {
			e.sendXEmbed(window, atom, 1, 0, 0, 0) // WINDOW_ACTIVATE
			e.sendXEmbed(window, atom, 4, 1, 0, 0) // FOCUS_IN
		}
	}
	e.inst.SetViewFocus(true)
	e.conn.Sync()
}

func (e *VST3Editor) hasXEmbedInfo(window xproto.Window) bool {
	infoAtom, _ := internAtom(e.conn, "_XEMBED_INFO")
	return e.xembedProperty(window, infoAtom) != nil
}

func (e *VST3Editor) xembedProperty(window xproto.Window, infoAtom xproto.Atom) []byte {
	if infoAtom == 0 {
		return nil
	}
	prop, err := xproto.GetProperty(e.conn, false, window, infoAtom,
		xproto.GetPropertyTypeAny, 0, 2).Reply()
	if err != nil || prop == nil || len(prop.Value) < 8 {
		return nil
	}
	return prop.Value
}

func (e *VST3Editor) focusChildWindow() xproto.Window {
	if e.conn == nil || e.win == nil {
		return 0
	}
	children := e.windowChildren(e.win.id, 4)
	infoAtom, _ := internAtom(e.conn, "_XEMBED_INFO")
	var fallback xproto.Window
	for _, child := range children {
		attrs, err := xproto.GetWindowAttributes(e.conn, child).Reply()
		if err != nil || attrs == nil || attrs.MapState != xproto.MapStateViewable {
			continue
		}
		if infoAtom != 0 {
			if prop, perr := xproto.GetProperty(e.conn, false, child, infoAtom,
				xproto.GetPropertyTypeAny, 0, 2).Reply(); perr == nil && prop != nil && len(prop.Value) >= 8 {
				return child
			}
		}
		if fallback == 0 {
			fallback = child
		}
	}
	return fallback
}

func (e *VST3Editor) sendXEmbed(window xproto.Window, atom xproto.Atom, code, detail, data0, data1 uint32) {
	event := xproto.ClientMessageEvent{
		Format: 32,
		Window: window,
		Type:   atom,
		Data: xproto.ClientMessageDataUnionData32New([]uint32{
			0, code, detail, data0, data1,
		}),
	}
	xproto.SendEvent(e.conn, false, window, 0, string(event.Bytes()))
}

func (e *VST3Editor) windowChildren(window xproto.Window, depth int) []xproto.Window {
	if e.conn == nil || depth <= 0 {
		return nil
	}
	reply, err := xproto.QueryTree(e.conn, window).Reply()
	if err != nil || reply == nil {
		return nil
	}
	children := make([]xproto.Window, 0, len(reply.Children))
	for _, child := range reply.Children {
		children = append(children, child)
		children = append(children, e.windowChildren(child, depth-1)...)
	}
	return children
}

func (e *VST3Editor) logWindowTree() {
	if e.conn == nil || e.win == nil {
		return
	}
	children := e.windowChildren(e.win.id, 4)
	if len(children) == 0 {
		e.logger.Printf("VST3 editor host window 0x%x has no child windows", uint32(e.win.id))
		return
	}
	xembedInfo, _ := internAtom(e.conn, "_XEMBED_INFO")
	for _, child := range children {
		attrs, aerr := xproto.GetWindowAttributes(e.conn, child).Reply()
		geometry, gerr := xproto.GetGeometry(e.conn, xproto.Drawable(child)).Reply()
		if aerr != nil || gerr != nil {
			e.logger.Printf("VST3 editor child 0x%x: cannot inspect", uint32(child))
			continue
		}
		embedded := false
		if xembedInfo != 0 {
			if prop, perr := xproto.GetProperty(e.conn, false, child, xembedInfo,
				xproto.GetPropertyTypeAny, 0, 2).Reply(); perr == nil && prop != nil && len(prop.Value) > 0 {
				embedded = true
			}
		}
		e.logger.Printf("VST3 editor child 0x%x: %dx%d at %d,%d depth=%d class=%d map_state=%d override_redirect=%v xembed=%v",
			uint32(child), geometry.Width, geometry.Height, geometry.X, geometry.Y,
			geometry.Depth, attrs.Class, attrs.MapState, attrs.OverrideRedirect, embedded)
	}
}

func (e *VST3Editor) signalDone() {
	e.doneOnce.Do(func() { close(e.done) })
}
