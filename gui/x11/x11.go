// Package x11 displays VST2, VST3 and CLAP plugin editors in X11 windows.
package x11

import (
	"fmt"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

const (
	defaultEditorWidth    = 640
	defaultEditorHeight   = 480
	editorMaxDimension    = 32767
	sizeHintPMinSize      = 1 << 4
	sizeHintPMaxSize      = 1 << 5
	wmNormalHintsSizeHint = 18
)

type x11Window struct {
	id          xproto.Window
	wmProtocols xproto.Atom
	wmDelete    xproto.Atom
	wmNormal    xproto.Atom
	wmSizeHints xproto.Atom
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
