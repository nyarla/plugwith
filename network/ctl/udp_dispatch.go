package ctl

import (
	"encoding/binary"
	"net"

	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/proto"
)

type udpStreamHandler struct {
	media     proto.MediaType
	handle    func([]byte, *net.UDPAddr)
	onReadErr func()
}

type udpHandlerEntry struct {
	streamID uint64
	handler  udpStreamHandler
}

// registerUDPHandler adds a stream handler for the client's shared UDP
// receiver and starts the receiver if no stream is currently registered. The
// stream lifecycle owns handler registration and the client closes the socket
// after its last stream is removed.
func (c *Client) registerUDPHandler(streamID uint64, media proto.MediaType, handle func([]byte, *net.UDPAddr), onReadErr func()) *proto.Error {
	if c == nil || streamID == 0 || handle == nil {
		return protoError(proto.ErrorCodeInvalidMessage, "invalid UDP stream handler")
	}
	if media == "" {
		media = proto.MediaAudio
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.udpConn == nil || c.udpClosed {
		return protoError(proto.ErrorCodeUDPUnreachable, "control client UDP socket is not available")
	}
	if c.udpHandlers == nil {
		c.udpHandlers = make(map[uint64]udpStreamHandler)
	}
	if _, exists := c.udpHandlers[streamID]; exists {
		return protoError(proto.ErrorCodeConnectionConflict, "stream %d already has a UDP handler", streamID)
	}
	c.udpHandlers[streamID] = udpStreamHandler{media: media, handle: handle, onReadErr: onReadErr}
	if !c.rxStarted {
		c.rxStarted = true
		done := make(chan struct{})
		c.rxDone = done
		conn := c.udpConn
		go c.runUDPReceiver(conn, done)
	}
	return nil
}

func (c *Client) snapshotUDPHandlers() []udpHandlerEntry {
	var stack [4]udpHandlerEntry
	entries := stack[:0]
	c.mu.Lock()
	for id, h := range c.udpHandlers {
		entries = append(entries, udpHandlerEntry{streamID: id, handler: h})
	}
	c.mu.Unlock()
	if len(entries) > len(stack) {
		return entries
	}
	out := make([]udpHandlerEntry, len(entries))
	copy(out, entries)
	return out
}

func (c *Client) runUDPReceiver(conn *net.UDPConn, done chan struct{}) {
	defer close(done)
	maxRead := c.audioConfig.MaxPacketSize
	if maxRead < audio.MaxPacketSize {
		maxRead = audio.MaxPacketSize
	}
	buf := make([]byte, maxRead+1)
	for {
		n, from, err := conn.ReadFromUDP(buf)
		if err != nil {
			c.mu.Lock()
			closed := c.udpClosed
			c.mu.Unlock()
			if closed {
				return
			}
			entries := c.snapshotUDPHandlers()
			if len(entries) == 0 {
				return
			}
			c.closeUDP()
			for _, entry := range entries {
				if entry.handler.onReadErr != nil {
					entry.handler.onReadErr()
				}
			}
			return
		}
		c.dispatchUDPPacket(buf[:n], from)
	}
}

func (c *Client) dispatchUDPPacket(data []byte, from *net.UDPAddr) {
	entries := c.snapshotUDPHandlers()
	if len(entries) == 0 {
		return
	}
	var media proto.MediaType
	if len(data) >= audio.HeaderSize {
		streamID := binary.LittleEndian.Uint64(data[8:16])
		if streamID != 0 {
			for _, entry := range entries {
				if entry.streamID == streamID && entry.handler.handle != nil {
					entry.handler.handle(data, from)
					return
				}
			}
		}
		switch audio.Media(data[5]) {
		case audio.MediaAudio:
			media = proto.MediaAudio
		case audio.MediaMIDI:
			media = proto.MediaMIDI
		}
	}
	if media != "" {
		matched := false
		for _, entry := range entries {
			if entry.handler.media == media && entry.handler.handle != nil {
				entry.handler.handle(data, from)
				matched = true
			}
		}
		if matched {
			return
		}
	}
	// Short, malformed, or unknown-media packets are offered to every active
	// stream so each stream's existing validation statistics stay accurate.
	for _, entry := range entries {
		if entry.handler.handle != nil {
			entry.handler.handle(data, from)
		}
	}
}
