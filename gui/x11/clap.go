package x11

import (
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/nyarla/plugwith/format/clap"
	"github.com/nyarla/plugwith/host"
)

// CLAPEditor displays a CLAP plugin GUI in an X11 window.
//
// Unlike VST2Editor, CLAPEditor does not create its own goroutine. The
// CLAP specification wants GUI calls on the thread that created the plugin,
// so Start and Pump must be called from the main thread of the JACK client.
type CLAPEditor struct {
	inst   *clap.Instance
	logger *log.Logger
	debug  bool

	conn     *xgb.Conn
	win      *x11Window
	floating bool
	// forceFloating and forceEmbedded override the plugin preference. They
	// are used by the CLI flags and by the embedded/floating fallback.
	forceFloating bool
	forceEmbedded bool
	created       bool
	shown         bool
	// pluginDestroyed records a host_gui.closed(was_destroyed=true)
	// notification; the GUI must then only be destroyed, not hidden.
	pluginDestroyed bool
	width           int
	height          int

	started         time.Time
	checkedChildren bool
	focusedOnce     bool
	lastEmbedCheck  time.Time
	announced       map[xproto.Window]bool
	observed        map[xproto.Window]bool

	pump      eventPump
	closeOnce sync.Once
	doneOnce  sync.Once
	done      chan struct{}
	closed    bool
}

// NewCLAPEditor returns an editor for inst.
func NewCLAPEditor(inst *clap.Instance, logger *log.Logger, debug bool) *CLAPEditor {
	return &CLAPEditor{
		inst:   inst,
		logger: logger,
		debug:  debug,
		done:   make(chan struct{}),
	}
}

// SetFloating forces Start to use a floating window. It is used as a retry
// when embedding closes immediately under Xwayland. It must be called before
// Start.
func (e *CLAPEditor) SetFloating(floating bool) {
	e.forceFloating = floating
}

// SetEmbedded forces Start to use an embedded window. It must be called
// before Start.
func (e *CLAPEditor) SetEmbedded(embedded bool) {
	e.forceEmbedded = embedded
}

// Floating reports whether the editor uses a floating plugin window.
func (e *CLAPEditor) Floating() bool { return e.floating }

// Start creates the plugin GUI and the X11 window that hosts it. It must run
// on the plugin's main thread.
func (e *CLAPEditor) Start() error {
	if err := e.start(); err != nil {
		e.Close()
		return err
	}
	return nil
}

func (e *CLAPEditor) start() error {
	if !e.inst.HasGUI() {
		return errors.New("plugin does not provide a CLAP GUI")
	}
	api := clap.GUIApiX11
	if e.forceFloating && e.forceEmbedded {
		return errors.New("cannot force both a floating and an embedded CLAP GUI")
	}
	preferredAPI, preferredFloating, hasPreference := e.inst.GUIPreferredAPI()
	if hasPreference && e.debug {
		e.logger.Printf("CLAP GUI preference: api=%s floating=%v", preferredAPI, preferredFloating)
	}

	switch {
	case e.forceFloating:
		if !e.inst.GUISupported(api, true) {
			return fmt.Errorf("plugin does not support a floating %s GUI", api)
		}
		e.floating = true
	case e.forceEmbedded:
		if !e.inst.GUISupported(api, false) {
			return fmt.Errorf("plugin does not support an embedded %s GUI", api)
		}
		e.floating = false
	case hasPreference && preferredAPI == api && e.inst.GUISupported(api, preferredFloating):
		// Follow the plugin hint when it is available. Some toolkits only
		// paint correctly in the mode they advertise.
		e.floating = preferredFloating
	default:
		switch {
		case e.inst.GUISupported(api, false):
			e.floating = false
		case e.inst.GUISupported(api, true):
			e.floating = true
		default:
			return fmt.Errorf("plugin does not support the %s GUI API", api)
		}
	}

	if err := e.inst.CreateGUI(api, e.floating); err != nil {
		return err
	}
	e.created = true
	if !e.floating {
		// X11 uses physical pixels, but plugins with their own scaling
		// logic expect the host to state the scale explicitly.
		if !e.inst.SetGUIScale(1) && e.debug {
			e.logger.Printf("plugin ignored the CLAP GUI scale")
		}
	}

	width, height, ok := e.inst.GUISize()
	if !ok {
		width, height = defaultEditorWidth, defaultEditorHeight
	}
	e.width, e.height = normalizeEditorSize(width, height)

	if e.floating {
		// A floating GUI owns its window. Creating an unmapped transient
		// parent can make some window managers keep the plugin window
		// hidden, so leave the window to the plugin.
		if title := host.DisplayName(e.inst.Info.PluginName, e.inst.Info.FileName); title != "" {
			e.inst.SuggestGUITitle(title)
		}
		if err := e.inst.ShowGUI(); err != nil && e.debug {
			// Some older wrappers create and map the window in create()
			// and leave show() at the always-false default.
			e.logger.Printf("floating CLAP GUI show failed: %v (continuing)", err)
		}
		e.shown = true
		e.started = time.Now()
		if e.debug {
			e.logger.Printf("opened floating CLAP GUI (%dx%d)", e.width, e.height)
		}
		return nil
	}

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

	if !e.inst.CanResizeGUI() {
		if err := e.setSizeHints(e.width, e.height); err != nil && e.debug {
			e.logger.Printf("cannot set X11 size hints: %v", err)
		}
	}
	// Map the parent before embedding. Some X11 toolkits query the parent
	// geometry while attaching and behave differently if it is still
	// unmapped. Xwayland is one of them.
	if err := xproto.MapWindowChecked(conn, win.id).Check(); err != nil {
		return fmt.Errorf("cannot map X11 window: %w", err)
	}
	conn.Sync()
	if !e.waitViewable(200*time.Millisecond) && e.debug {
		e.logger.Printf("CLAP GUI host window did not become viewable before embedding")
	}
	if err := e.inst.SetGUIParent(api, uintptr(win.id)); err != nil {
		return err
	}

	if err := e.inst.ShowGUI(); err != nil {
		// Some toolkits finish their peer setup lazily. Give the X server
		// and the WM a moment, then try once more.
		time.Sleep(50 * time.Millisecond)
		if e.debug {
			e.logger.Printf("CLAP GUI show failed, retrying: %v", err)
		}
		if retryErr := e.inst.ShowGUI(); retryErr != nil {
			// Older clap-juce-extensions builds (used by Odin2, for
			// example) attach and map the editor in set_parent but leave
			// show() at the clap-helpers default, which returns false.
			// The GUI is already visible in that case, so only fail when
			// the plugin did not create its window either.
			if !e.floating {
				e.embedChildren()
			}
			if !e.floating && (e.hasChild() || e.waitChild(500*time.Millisecond)) {
				if e.debug {
					e.logger.Printf("CLAP GUI reported show failure after embedding; continuing because the plugin created an X11 child window")
				}
			} else {
				return retryErr
			}
		}
	}
	e.shown = true
	e.started = time.Now()
	if e.debug {
		e.logger.Printf("opened embedded CLAP GUI in X11 window 0x%x (%dx%d)",
			uint32(win.id), e.width, e.height)
	}
	return nil
}

// waitViewable waits until the top-level window has been mapped by the
// window manager. Xwayland maps windows asynchronously, and toolkits that
// check the parent state during set_parent/show fail when it is still
// unviewable.
func (e *CLAPEditor) waitViewable(timeout time.Duration) bool {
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

// waitChild waits until the plugin has created a child window below the host
// window. It is used to decide whether a false return from
// clap_plugin_gui.show() can be ignored. The child does not have to be mapped
// yet: embedChildren maps it on the next Pump.
func (e *CLAPEditor) waitChild(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if e.hasChild() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// hasChild reports whether the plugin created a window below the host window.
func (e *CLAPEditor) hasChild() bool {
	if e.conn == nil || e.win == nil {
		return false
	}
	for _, child := range e.windowChildren(e.win.id, 4) {
		if child != e.win.id {
			return true
		}
	}
	return false
}

// hasViewableChild reports whether the plugin mapped a window below the host
// window. A mapped child is the strongest signal that an embedded GUI is
// actually visible, regardless of what show() returned.
func (e *CLAPEditor) hasViewableChild() bool {
	if e.conn == nil || e.win == nil {
		return false
	}
	for _, child := range e.windowChildren(e.win.id, 4) {
		if child == e.win.id {
			continue
		}
		attrs, err := xproto.GetWindowAttributes(e.conn, child).Reply()
		if err == nil && attrs != nil && attrs.MapState == xproto.MapStateViewable {
			return true
		}
	}
	return false
}

// Pump processes X11 events and plugin GUI requests. It returns false when
// the editor should be closed. It must run on the plugin's main thread.
func (e *CLAPEditor) Pump() bool {
	if e.closed {
		return false
	}
	if e.conn != nil && e.pumpEvents() {
		e.signalDone()
		return false
	}

	requests := e.inst.TakeGUIRequests()
	if requests.Closed {
		e.logger.Printf("CLAP GUI closed by the plugin (destroyed=%v)", requests.WasDestroyed)
		e.pluginDestroyed = requests.WasDestroyed
		e.signalDone()
		return false
	}
	if requests.Hide {
		if err := e.inst.HideGUI(); err != nil && e.debug {
			e.logger.Printf("cannot hide CLAP GUI: %v", err)
		}
		e.shown = false
		if !e.floating && e.conn != nil && e.win != nil {
			xproto.UnmapWindow(e.conn, e.win.id)
			e.conn.Sync()
		}
	}
	if requests.Show {
		if err := e.inst.ShowGUI(); err != nil && e.debug {
			e.logger.Printf("cannot show CLAP GUI: %v", err)
		} else {
			e.shown = true
		}
		if !e.floating && e.conn != nil && e.win != nil {
			if err := xproto.MapWindowChecked(e.conn, e.win.id).Check(); err == nil {
				e.conn.Sync()
			}
		}
	}
	if requests.Resize {
		e.applyResize(int(requests.Width), int(requests.Height))
	}
	if !e.floating && e.conn != nil && e.win != nil &&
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
		if e.EmbeddingFailed() {
			e.logger.Printf("embedded CLAP GUI has no viewable child window")
		}
	}
	return true
}

// Done is closed when the editor is no longer usable.
func (e *CLAPEditor) Done() <-chan struct{} { return e.done }

// Close destroys the plugin GUI and the X11 window. It is safe to call more
// than once and must run on the plugin's main thread.
func (e *CLAPEditor) Close() {
	e.closeOnce.Do(func() {
		e.closed = true
		if e.created && e.shown && !e.pluginDestroyed {
			if err := e.inst.HideGUI(); err != nil && e.debug {
				e.logger.Printf("cannot hide CLAP GUI: %v", err)
			}
			e.shown = false
		}
		if e.created {
			e.inst.DestroyGUI()
			e.created = false
		}
		if e.conn != nil && e.win != nil {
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

// embedChildren performs the XEmbed handshake for plugin windows that are
// already children of the host window. CLAP's set_parent gives the plugin the
// parent window, but some toolkits still wait for XEMBED_EMBEDDED_NOTIFY
// before mapping their window.
//
// The host must not paint or clear the client window: doing so repeatedly
// turns every plugin that only repaints on its own idle timer into a black
// rectangle.
func (e *CLAPEditor) embedChildren() {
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
		if child == e.win.id {
			continue
		}
		attrs, err := xproto.GetWindowAttributes(e.conn, child).Reply()
		if err != nil || attrs == nil {
			continue
		}
		if !e.observed[child] {
			e.observed[child] = true
			// Event masks are per client, so selecting these from the
			// host connection does not affect the plugin's own mask. This
			// lets the host notice _XEMBED_INFO changes and clicks without
			// touching the plugin's event handling.
			if err := xproto.ChangeWindowAttributesChecked(e.conn, child,
				xproto.CwEventMask,
				[]uint32{uint32(xproto.EventMaskStructureNotify |
					xproto.EventMaskPropertyChange |
					xproto.EventMaskButtonPress)},
			).Check(); err != nil && e.debug {
				e.logger.Printf("cannot select events on CLAP GUI child 0x%x: %v", uint32(child), err)
			}
		}

		embedded, wantMapped := e.xembedState(child, infoAtom)
		if !embedded {
			// A client without _XEMBED_INFO is still a valid embedded
			// window (DPF/pugl does not publish it) and must be mapped.
			wantMapped = true
		}
		// Ignore the XEMBED mapped flag when deciding whether to show the
		// client. Several toolkits leave it at zero while still expecting
		// the embedder to map their window; honoring it turns them into a
		// black host window. The host hides the whole window on gui.hide().
		shouldMap := true
		if e.debug && embedded && !wantMapped {
			e.logger.Printf("CLAP GUI child 0x%x has the XEMBED mapped flag cleared; mapping anyway", uint32(child))
		}
		if !e.announced[child] {
			e.announced[child] = true
			if e.debug {
				e.logger.Printf("embedding CLAP GUI child 0x%x (xembed=%v, mapped=%v)",
					uint32(child), embedded, shouldMap)
			}
			if embedded {
				e.sendXEmbed(child, xembedAtom, 0, 0, uint32(e.win.id), 0) // EMBEDDED_NOTIFY
			}
		}
		if shouldMap && attrs.MapState != xproto.MapStateViewable {
			if err := xproto.MapWindowChecked(e.conn, child).Check(); err != nil {
				if e.debug {
					e.logger.Printf("cannot map CLAP GUI child 0x%x: %v", uint32(child), err)
				}
				continue
			}
			mapped = true
		}
	}
	e.conn.Sync()
	// Focus the plugin once when its window first appears. Waiting for a
	// click is too late for toolkits that ignore the first click while
	// their window is unfocused.
	if !e.focusedOnce && (mapped || e.hasViewableChild()) {
		e.focusedOnce = true
		e.focusChild()
	}
}

// xembedState reads the client's _XEMBED_INFO property. The second result is
// the client's requested mapped state; clients without the property are
// treated as wanting to be mapped.
func (e *CLAPEditor) xembedState(window xproto.Window, infoAtom xproto.Atom) (embedded, mapped bool) {
	value := e.xembedProperty(window, infoAtom)
	if value == nil {
		return false, true
	}
	return true, xgb.Get32(value[4:])&1 != 0
}

// hostHasFocus reports whether the X input focus is on the host window or one
// of the plugin windows below it.
func (e *CLAPEditor) hostHasFocus() bool {
	if e.conn == nil || e.win == nil {
		return false
	}
	reply, err := xproto.GetInputFocus(e.conn).Reply()
	if err != nil || reply == nil {
		return false
	}
	return e.containsWindow(reply.Focus)
}

// containsWindow reports whether window is the host window or a descendant.
func (e *CLAPEditor) containsWindow(window xproto.Window) bool {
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

// focusChild gives keyboard focus to the plugin window. XEmbed clients expect
// the embedder to send XEMBED_FOCUS_IN, and non-XEmbed toolkits (DPF, JUCE)
// only treat themselves as focused when XSetInputFocus points at their
// window. Without this, clicks work at first but keyboard input, popups and
// some controls never respond.
func (e *CLAPEditor) focusChild() {
	e.focusWindow(e.focusChildWindow())
}

// focusWindow gives X input focus to one plugin window. A clicked popup or
// sub-window keeps its own focus instead of being redirected to the main
// editor window.
func (e *CLAPEditor) focusWindow(window xproto.Window) {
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
	e.conn.Sync()
}

// hasXEmbedInfo reports whether window publishes the XEmbed client property.
func (e *CLAPEditor) hasXEmbedInfo(window xproto.Window) bool {
	infoAtom, _ := internAtom(e.conn, "_XEMBED_INFO")
	return e.xembedProperty(window, infoAtom) != nil
}

// xembedProperty returns the raw _XEMBED_INFO value, or nil when absent.
func (e *CLAPEditor) xembedProperty(window xproto.Window, infoAtom xproto.Atom) []byte {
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

// focusChildWindow returns the viewable window that should receive focus.
// The XEmbed client is preferred over nested helper windows.
func (e *CLAPEditor) focusChildWindow() xproto.Window {
	children := e.windowChildren(e.win.id, 4)
	infoAtom, _ := internAtom(e.conn, "_XEMBED_INFO")
	var fallback xproto.Window
	for _, child := range children {
		if child == e.win.id {
			continue
		}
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

func (e *CLAPEditor) sendXEmbed(window xproto.Window, atom xproto.Atom, code, detail, data0, data1 uint32) {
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

// windowChildren returns the descendants of window up to depth levels.
func (e *CLAPEditor) windowChildren(window xproto.Window, depth int) []xproto.Window {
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

// EmbeddingFailed reports whether an embedded GUI has no viewable child
// window. That is the usual sign of a black host window under Xwayland.
func (e *CLAPEditor) EmbeddingFailed() bool {
	if e.floating || e.conn == nil || e.win == nil {
		return false
	}
	return !e.hasViewableChild()
}

// logWindowTree logs the plugin child windows of the host window. A black
// host window usually means the plugin never mapped a child, so this makes
// embedding problems visible with -debug.
func (e *CLAPEditor) logWindowTree() {
	if e.conn == nil || e.win == nil {
		return
	}
	children := e.windowChildren(e.win.id, 4)
	if len(children) == 0 {
		e.logger.Printf("CLAP GUI host window 0x%x has no child windows", uint32(e.win.id))
		return
	}
	xembedInfo, _ := internAtom(e.conn, "_XEMBED_INFO")
	for _, child := range children {
		attrs, aerr := xproto.GetWindowAttributes(e.conn, child).Reply()
		geometry, gerr := xproto.GetGeometry(e.conn, xproto.Drawable(child)).Reply()
		if aerr != nil || gerr != nil {
			e.logger.Printf("CLAP GUI child 0x%x: cannot inspect", uint32(child))
			continue
		}
		embedded := false
		if xembedInfo != 0 {
			if prop, perr := xproto.GetProperty(e.conn, false, child, xembedInfo,
				xproto.GetPropertyTypeAny, 0, 2).Reply(); perr == nil && prop != nil && len(prop.Value) > 0 {
				embedded = true
			}
		}
		e.logger.Printf("CLAP GUI child 0x%x: %dx%d at %d,%d depth=%d class=%d map_state=%d override_redirect=%v xembed=%v",
			uint32(child), geometry.Width, geometry.Height, geometry.X, geometry.Y,
			geometry.Depth, attrs.Class, attrs.MapState, attrs.OverrideRedirect, embedded)
	}
}

func (e *CLAPEditor) signalDone() {
	e.doneOnce.Do(func() { close(e.done) })
}

func (e *CLAPEditor) createWindow(conn *xgb.Conn, width, height int) (*x11Window, error) {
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
		title = "CLAP plugin"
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
	// Tell the window manager that this window wants the input focus. Without
	// InputHint some WMs leave the host unfocused and the plugin never
	// receives FocusIn/XEMBED_FOCUS_IN.
	if atom, err := internAtom(conn, "WM_HINTS"); err == nil {
		values := []uint32{
			1<<0 | 1<<1, // InputHint | StateHint
			1,           // input = True
			1,           // initial_state = NormalState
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

func (e *CLAPEditor) setSizeHints(width, height int) error {
	if e.conn == nil || e.win == nil || e.win.wmNormal == 0 || e.win.wmSizeHints == 0 {
		return nil
	}
	return changeProperty32(e.conn, e.win.id, e.win.wmNormal, e.win.wmSizeHints, sizeHintValues(width, height))
}

func (e *CLAPEditor) pumpEvents() bool {
	for {
		event, xerr := e.conn.PollForEvent()
		if xerr != nil {
			if e.debug {
				e.logger.Printf("X11 error: %v", xerr)
			}
			if e.pump.failed() {
				e.logger.Printf("X11 event polling failed %d times in a row; closing the CLAP GUI: %v", e.pump.errors, xerr)
				e.signalDone()
				return true
			}
			continue
		}
		if event == nil {
			if e.pump.connectionLost(e.conn) {
				e.logger.Printf("X11 connection is no longer usable; closing the CLAP GUI")
				e.signalDone()
				return true
			}
			return false
		}
		e.pump.ok()
		switch event := event.(type) {
		case xproto.DestroyNotifyEvent:
			if e.win != nil && event.Window == e.win.id {
				e.logger.Printf("CLAP GUI X11 window was destroyed")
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
				e.logger.Printf("CLAP GUI X11 window close was requested")
				return true
			}
		case xproto.ConfigureNotifyEvent:
			if e.win != nil && event.Window == e.win.id {
				width, height := int(event.Width), int(event.Height)
				if width != e.width || height != e.height {
					e.applyResize(width, height)
				}
			}
		case xproto.ReparentNotifyEvent:
			if e.win != nil && event.Parent == e.win.id {
				e.embedChildren()
			}
		case xproto.FocusInEvent:
			if e.win != nil && event.Event == e.win.id {
				e.focusChild()
			}
		case xproto.FocusOutEvent:
			// Do not send FOCUS_OUT when focus moved into the plugin
			// window itself.
			if e.win != nil && event.Event == e.win.id && !e.hostHasFocus() {
				child := e.focusChildWindow()
				if child != 0 && e.hasXEmbedInfo(child) {
					if atom, err := internAtom(e.conn, "_XEMBED"); err == nil && atom != 0 {
						e.sendXEmbed(child, atom, 5, 0, 0, 0) // FOCUS_OUT
					}
				}
			}
		case xproto.ButtonPressEvent:
			if e.containsWindow(event.Event) {
				target := event.Event
				if target == e.win.id {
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

func (e *CLAPEditor) applyResize(width, height int) {
	if e.floating {
		return
	}
	width, height = normalizeEditorSize(width, height)
	if e.inst.CanResizeGUI() {
		if adjustedWidth, adjustedHeight, ok := e.inst.AdjustGUISize(width, height); ok {
			width, height = normalizeEditorSize(adjustedWidth, adjustedHeight)
		}
	} else {
		width, height = e.width, e.height
	}
	if e.debug {
		e.logger.Printf("CLAP GUI resize request: %dx%d -> %dx%d", e.width, e.height, width, height)
	}
	if width == e.width && height == e.height {
		// A rejected drag may still need the window put back.
		e.configureWindow(width, height)
		return
	}
	e.width, e.height = width, height
	if err := e.inst.SetGUISize(width, height); err != nil && e.debug {
		e.logger.Printf("cannot resize CLAP GUI: %v", err)
	}
	e.configureWindow(width, height)
	if !e.inst.CanResizeGUI() {
		if err := e.setSizeHints(width, height); err != nil && e.debug {
			e.logger.Printf("cannot update X11 size hints: %v", err)
		}
	}
}

func (e *CLAPEditor) configureWindow(width, height int) {
	if e.conn == nil || e.win == nil {
		return
	}
	if !e.inst.CanResizeGUI() {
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
