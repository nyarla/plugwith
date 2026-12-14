package x11

import (
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

const (
	// embedChildDepth is how many levels below the host parent the embedder
	// looks for plugin windows. Toolkits nest a helper window or two below
	// the window they are given.
	embedChildDepth = 4
	// embedScanInterval is the child-window scan period while the embedder is
	// waiting for the plugin to create and map its window.
	embedScanInterval = 100 * time.Millisecond
	// embedIdleScanInterval is the period after the first window was mapped
	// and focused. A slower scan still finds popups and late windows without
	// querying the X server on every main-thread tick.
	embedIdleScanInterval = time.Second
	// embedWarmup is how long the faster scan period is kept after the
	// embedder was created.
	embedWarmup = 3 * time.Second
)

// Embedder performs the XEmbed handshake for a plugin window that is already
// a child of a host-owned X11 window. The JACK editors own their X11 parent
// window and have their own event loop; wrappers receive a parent window from
// the outer VST2 / VST3 host and cannot run that loop, so they use this type
// from the plugin main-thread service instead (X-19).
//
// Embed does three things that toolkits commonly require:
//
//   - sends XEMBED_EMBEDDED_NOTIFY to clients that publish _XEMBED_INFO,
//   - maps the plugin child windows (some toolkits leave the map to the
//     embedder even when they create the window),
//   - gives the plugin window the X input focus and sends XEMBED focus
//     messages once, so keyboard input and popups work.
//
// The embedder must never paint or clear the plugin window: toolkits that
// repaint on their own idle timer turn into a black rectangle otherwise.
//
// An Embedder is not safe for concurrent use. The wrappers call it from the
// plugin main thread only.
type Embedder struct {
	conn     *xgb.Conn
	ownsConn bool
	parent   xproto.Window
	label    string
	logger   *log.Logger
	debug    bool

	xembedAtom xproto.Atom
	infoAtom   xproto.Atom
	announced  map[xproto.Window]bool
	observed   map[xproto.Window]bool
	focused    bool
	lastScan   time.Time
	started    time.Time
}

// OpenEmbedder connects to the X display and prepares an embedder for parent.
// The caller must call Close to release the connection. A missing DISPLAY or
// an empty parent is reported as an error; embedding is best-effort and must
// not fail the editor open.
func OpenEmbedder(parent uintptr, label string, logger *log.Logger, debug bool) (*Embedder, error) {
	if parent == 0 {
		return nil, errors.New("no X11 parent window")
	}
	conn, err := xgb.NewConn()
	if err != nil {
		return nil, fmt.Errorf("cannot connect to X11 (is DISPLAY set?): %w", err)
	}
	embedder := NewEmbedder(conn, xproto.Window(parent), label, logger, debug)
	embedder.ownsConn = true
	return embedder, nil
}

// NewEmbedder prepares an embedder that uses conn and parent. The caller
// keeps ownership of conn and must close it after the embedder is done.
func NewEmbedder(conn *xgb.Conn, parent xproto.Window, label string, logger *log.Logger, debug bool) *Embedder {
	if logger == nil {
		logger = log.Default()
	}
	return &Embedder{
		conn:      conn,
		parent:    parent,
		label:     label,
		logger:    logger,
		debug:     debug,
		started:   time.Now(),
		announced: make(map[xproto.Window]bool),
		observed:  make(map[xproto.Window]bool),
	}
}

// Parent returns the host window the embedder works on.
func (e *Embedder) Parent() xproto.Window { return e.parent }

// Close releases the connection opened by OpenEmbedder. It does not close a
// connection passed to NewEmbedder.
func (e *Embedder) Close() error {
	if e == nil || e.conn == nil || !e.ownsConn {
		return nil
	}
	conn := e.conn
	e.conn = nil
	conn.Close()
	return nil
}

// Pump drains the embedder's own X events and runs Embed when it is time for
// another scan. It is deliberately throttled: the wrapper service ticks every
// 16 ms, but scanning the child tree that often would cost several X round
// trips per plugin.
func (e *Embedder) Pump() {
	if e == nil || e.conn == nil || e.parent == 0 {
		return
	}
	e.pumpEvents()
	interval := embedScanInterval
	if time.Since(e.started) > embedWarmup {
		interval = embedIdleScanInterval
	}
	if time.Since(e.lastScan) < interval {
		return
	}
	e.Embed()
}

// pumpEvents handles the events this connection selected on the plugin child
// windows. Event masks are per client, so this does not steal the plugin's
// own events.
func (e *Embedder) pumpEvents() {
	rescan := false
	for {
		event, xerr := e.conn.PollForEvent()
		if xerr != nil {
			if e.debug {
				e.logger.Printf("%s X11 embed error: %v", e.label, xerr)
			}
			break
		}
		if event == nil {
			break
		}
		switch event := event.(type) {
		case xproto.DestroyNotifyEvent:
			delete(e.announced, event.Window)
			delete(e.observed, event.Window)
			rescan = true
		case xproto.ReparentNotifyEvent:
			rescan = true
		case xproto.ConfigureNotifyEvent:
			rescan = true
		case xproto.MapNotifyEvent:
			rescan = true
		case xproto.PropertyNotifyEvent:
			if atom, err := internAtom(e.conn, "_XEMBED_INFO"); err == nil && event.Atom == atom {
				rescan = true
			}
		case xproto.ButtonPressEvent:
			// A click may land on a popup or sub-window. Follow it so the
			// plugin keeps keyboard focus after closing the popup.
			if e.contains(event.Event) {
				target := event.Event
				if target == e.parent {
					target = e.focusChildWindow()
				}
				e.focusWindow(target)
			}
		}
	}
	if rescan {
		e.lastScan = time.Time{}
	}
}

// Embed performs one XEmbed pass over the plugin windows below the host
// parent. It is safe to call repeatedly.
func (e *Embedder) Embed() {
	if e == nil || e.conn == nil || e.parent == 0 {
		return
	}
	e.lastScan = time.Now()
	if e.xembedAtom == 0 {
		e.xembedAtom, _ = internAtom(e.conn, "_XEMBED")
	}
	if e.infoAtom == 0 {
		e.infoAtom, _ = internAtom(e.conn, "_XEMBED_INFO")
	}
	if e.xembedAtom == 0 {
		return
	}
	mapped := false
	for _, child := range e.windowChildren(e.parent, embedChildDepth) {
		if child == e.parent {
			continue
		}
		attrs, err := xproto.GetWindowAttributes(e.conn, child).Reply()
		if err != nil || attrs == nil {
			continue
		}
		if !e.observed[child] {
			e.observed[child] = true
			// Select the events we need on the child only. This does not
			// touch the event mask the plugin selects for itself.
			if err := xproto.ChangeWindowAttributesChecked(e.conn, child,
				xproto.CwEventMask,
				[]uint32{uint32(xproto.EventMaskStructureNotify |
					xproto.EventMaskPropertyChange |
					xproto.EventMaskButtonPress)},
			).Check(); err != nil && e.debug {
				e.logger.Printf("cannot select events on %s child 0x%x: %v", e.label, uint32(child), err)
			}
		}
		embedded, _ := e.xembedState(child)
		if !e.announced[child] && embedded {
			// Mark the child only after the notification was sent. A toolkit
			// may publish _XEMBED_INFO after the first scan; the next PropertyNotify
			// (or periodic scan) must still perform the handshake.
			e.announced[child] = true
			if e.debug {
				e.logger.Printf("embedding %s child 0x%x", e.label, uint32(child))
			}
			e.sendXEmbed(child, e.xembedAtom, 0, 0, uint32(e.parent), 0) // EMBEDDED_NOTIFY
		}
		// The _XEMBED_INFO mapped flag is advisory: several toolkits leave
		// it at zero and still expect the embedder to map their window.
		if attrs.MapState != xproto.MapStateViewable {
			if err := xproto.MapWindowChecked(e.conn, child).Check(); err != nil {
				if e.debug {
					e.logger.Printf("cannot map %s child 0x%x: %v", e.label, uint32(child), err)
				}
				continue
			}
			if e.hasXEmbedInfo(child) {
				e.sendXEmbed(child, e.xembedAtom, 1, 0, 0, 0) // WINDOW_ACTIVATE
			}
			mapped = true
		}
	}
	e.conn.Sync()
	// Focus the plugin once its window first becomes viewable. Waiting for a
	// click is too late for toolkits that ignore the first click while their
	// window is unfocused.
	if !e.focused && (mapped || e.hasViewableChild()) {
		e.focused = true
		e.focusChild()
	}
}

// FocusChild gives keyboard focus to the plugin window.
func (e *Embedder) FocusChild() {
	if e == nil {
		return
	}
	e.focusChild()
}

// HasViewableChild reports whether the plugin mapped a window below the host
// parent. A false result after the editor has had time to map its window is
// the usual sign of a black host window under Xwayland.
func (e *Embedder) HasViewableChild() bool {
	if e == nil || e.conn == nil || e.parent == 0 {
		return false
	}
	return e.hasViewableChild()
}

func (e *Embedder) hasViewableChild() bool {
	for _, child := range e.windowChildren(e.parent, embedChildDepth) {
		if child == e.parent {
			continue
		}
		attrs, err := xproto.GetWindowAttributes(e.conn, child).Reply()
		if err == nil && attrs != nil && attrs.MapState == xproto.MapStateViewable {
			return true
		}
	}
	return false
}

func (e *Embedder) contains(window xproto.Window) bool {
	if e == nil || window == 0 {
		return false
	}
	if window == e.parent {
		return true
	}
	for _, child := range e.windowChildren(e.parent, embedChildDepth) {
		if child == window {
			return true
		}
	}
	return false
}

func (e *Embedder) focusChild() {
	e.focusWindow(e.focusChildWindow())
}

// focusWindow gives the X input focus to one plugin window. XEmbed clients
// expect XEMBED_WINDOW_ACTIVATE / XEMBED_FOCUS_IN in addition to
// XSetInputFocus. A clicked popup keeps its own focus instead of being
// redirected to the main editor window.
func (e *Embedder) focusWindow(window xproto.Window) {
	if e == nil || e.conn == nil || window == 0 || window == e.parent {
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

// focusChildWindow returns the viewable window that should receive focus. An
// XEmbed client is preferred over nested helper windows.
func (e *Embedder) focusChildWindow() xproto.Window {
	if e == nil || e.conn == nil || e.parent == 0 {
		return 0
	}
	infoAtom, _ := internAtom(e.conn, "_XEMBED_INFO")
	var fallback xproto.Window
	for _, child := range e.windowChildren(e.parent, embedChildDepth) {
		if child == e.parent {
			continue
		}
		attrs, err := xproto.GetWindowAttributes(e.conn, child).Reply()
		if err != nil || attrs == nil || attrs.MapState != xproto.MapStateViewable {
			continue
		}
		if infoAtom != 0 && e.xembedProperty(child, infoAtom) != nil {
			return child
		}
		if fallback == 0 {
			fallback = child
		}
	}
	return fallback
}

func (e *Embedder) xembedState(window xproto.Window) (embedded, mapped bool) {
	value := e.xembedProperty(window, e.infoAtom)
	if value == nil {
		return false, true
	}
	return true, xgb.Get32(value[4:])&1 != 0
}

func (e *Embedder) hasXEmbedInfo(window xproto.Window) bool {
	if e.infoAtom == 0 {
		e.infoAtom, _ = internAtom(e.conn, "_XEMBED_INFO")
	}
	return e.xembedProperty(window, e.infoAtom) != nil
}

func (e *Embedder) xembedProperty(window xproto.Window, infoAtom xproto.Atom) []byte {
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

func (e *Embedder) sendXEmbed(window xproto.Window, atom xproto.Atom, code, detail, data0, data1 uint32) {
	if e.conn == nil || window == 0 || atom == 0 {
		return
	}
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
func (e *Embedder) windowChildren(window xproto.Window, depth int) []xproto.Window {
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
