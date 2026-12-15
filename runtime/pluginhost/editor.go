package pluginhost

import (
	"log"

	"github.com/nyarla/plugwith/gui/x11"
)

// editorEmbedder wraps the best-effort XEmbed handshake used by inner CLAP and
// VST3 editors. The wrapper has no X11 event loop of its own, so EditorIdle
// pumps this embedder from the shared main-thread service.
type editorEmbedder struct {
	label  string
	logger *log.Logger
	debug  bool
	embed  *x11.Embedder
}

func newEditorEmbedder(label string, logger *log.Logger, debug bool) editorEmbedder {
	return editorEmbedder{label: label, logger: logger, debug: debug}
}

// Open connects to the outer host's parent window and starts the XEmbed
// handshake. Embedding is best-effort: an unavailable DISPLAY must not fail
// the editor open.
func (e *editorEmbedder) Open(parent uintptr) {
	e.Close()
	if parent == 0 {
		return
	}
	embedder, err := x11.OpenEmbedder(parent, e.label, e.logger, e.debug)
	if err != nil {
		if e.debug && e.logger != nil {
			e.logger.Printf("cannot start XEmbed for the %s: %v", e.label, err)
		}
		return
	}
	embedder.Embed()
	e.embed = embedder
}

// Close releases the X11 connection, if one was opened.
func (e *editorEmbedder) Close() {
	if e.embed == nil {
		return
	}
	if err := e.embed.Close(); err != nil && e.debug && e.logger != nil {
		e.logger.Printf("cannot close the %s X11 connection: %v", e.label, err)
	}
	e.embed = nil
}

// Pump processes pending X11 events and refreshes embed focus.
func (e *editorEmbedder) Pump() {
	if e.embed != nil {
		e.embed.Pump()
	}
}
