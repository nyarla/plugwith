// Package transport implements the shared WebSocket control-plane transport
// used by the central node, execution nodes, and clients.
package transport

import "errors"

var (
	// ErrDisconnected reports that the WebSocket connection was closed or
	// failed while no protocol response could be delivered.
	ErrDisconnected = errors.New("transport: disconnected")

	// ErrInvalidMessage reports that a received WebSocket frame or control
	// message was not a valid JSON text message.
	ErrInvalidMessage = errors.New("transport: invalid message")

	// ErrTimeout reports that a control request exceeded its deadline.
	ErrTimeout = errors.New("transport: timeout")
)
