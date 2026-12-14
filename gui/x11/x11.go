// Package x11 displays VST2, VST3 and CLAP plugin editors in X11 windows.
package x11

import (
	"fmt"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

const (
	defaultEditorWidth  = 640
	defaultEditorHeight = 480
	editorMaxDimension  = 32767
	// maxConsecutiveEventErrors is the number of PollForEvent failures
	// tolerated before an editor gives up. A lost X11 connection reports an
	// error on every call, so continuing would spin the main thread and keep
	// the GUI from ever closing (X-08).
	maxConsecutiveEventErrors = 8
	// eventPumpCheckInterval is how often a poll that returns no event probes
	// the connection with a round trip. xgb closes its event channel on a
	// read error, after which PollForEvent returns (nil, nil) forever instead
	// of an error; the round trip is the only reliable liveness check.
	eventPumpCheckInterval = time.Second
	// maxConnectionProbeErrors is the number of failed round trips tolerated
	// before the editor is closed.
	maxConnectionProbeErrors = 3
	sizeHintPMinSize         = 1 << 4
	sizeHintPMaxSize         = 1 << 5
	wmNormalHintsSizeHint    = 18
)

type x11Window struct {
	id          xproto.Window
	wmProtocols xproto.Atom
	wmDelete    xproto.Atom
	wmNormal    xproto.Atom
	wmSizeHints xproto.Atom
}

// eventPump tracks consecutive PollForEvent failures and periodically checks
// the X connection itself. A lost X11 connection either reports an error for
// every call or, after xgb closes the event channel, reports (nil, nil)
// forever; both cases must end the editor (X-08).
type eventPump struct {
	errors      int
	probeErrors int
	lastCheck   time.Time
}

// failed records one PollForEvent error and reports whether the editor must
// stop. A single transient protocol error (for example BadWindow for a
// window that was just destroyed) is tolerated; a persistent failure is not.
func (p *eventPump) failed() bool {
	p.errors++
	return p.errors >= maxConsecutiveEventErrors
}

// ok resets the error count after a successful poll.
func (p *eventPump) ok() {
	p.errors = 0
	p.probeErrors = 0
}

// connectionLost probes the connection once per eventPumpCheckInterval and
// reports whether it stopped answering. It is called from the no-event path
// to detect the closed-event-channel state that never produces an error.
func (p *eventPump) connectionLost(conn *xgb.Conn) bool {
	now := time.Now()
	if !p.lastCheck.IsZero() && now.Sub(p.lastCheck) < eventPumpCheckInterval {
		return false
	}
	p.lastCheck = now
	return p.probe(conn)
}

// probe performs one liveness round trip. It is separated from
// connectionLost so tests can drive it without waiting for the interval.
func (p *eventPump) probe(conn *xgb.Conn) bool {
	if conn == nil {
		return true
	}
	if _, err := xproto.GetInputFocus(conn).Reply(); err != nil {
		p.probeErrors++
		return p.probeErrors >= maxConnectionProbeErrors
	}
	p.probeErrors = 0
	return false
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
