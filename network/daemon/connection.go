package daemon

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/proto"
)

// Connection is a snapshot of a stream connection managed by the daemon
// node. Source is the sending endpoint and Destination is the receiving
// endpoint.
type Connection struct {
	ID                  string
	SessionID           string
	StreamID            uint64
	Source              proto.EndpointRef
	Destination         proto.EndpointRef
	SourceNodeID        string
	DestinationNodeID   string
	SourceInstanceID    string
	DestinationInstance string
	SourceEndpoint      *proto.UDPEndpoint
	DestinationEndpoint *proto.UDPEndpoint
	Media               proto.MediaType
	Channels            uint16
	AudioIn             uint16
	AudioOut            uint16
	SampleRate          uint32
	FramesPerPacket     uint16
	StartSamplePos      uint64
	State               proto.StreamState
	Error               *proto.Error
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

type connectionState struct {
	id                  string
	seq                 uint64
	sessionID           string
	streamID            uint64
	source              proto.EndpointRef
	destination         proto.EndpointRef
	sourceNodeID        string
	destinationNodeID   string
	sourceInstanceID    string
	destinationInstance string
	sourceEndpoint      *proto.UDPEndpoint
	destinationEndpoint *proto.UDPEndpoint
	media               proto.MediaType
	channels            uint16
	audioIn             uint16
	audioOut            uint16
	sampleRate          uint32
	framesPerPacket     uint16
	startSamplePos      uint64
	state               proto.StreamState
	lastErr             *proto.Error
	sourceClosed        bool
	destinationClosed   bool
	createdAt           time.Time
	updatedAt           time.Time
}

type resolvedEndpoint struct {
	nodeID     string
	instanceID string
	endpoint   *proto.UDPEndpoint
}

// Connections returns snapshots of all managed connections in creation order.
func (s *Server) Connections() []Connection {
	if s == nil {
		return nil
	}
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	states := make([]*connectionState, 0, len(s.connections))
	for _, conn := range s.connections {
		states = append(states, conn)
	}
	sort.Slice(states, func(i, j int) bool { return states[i].seq < states[j].seq })
	out := make([]Connection, 0, len(states))
	for _, conn := range states {
		out = append(out, connectionSnapshot(conn))
	}
	return out
}

// Connection returns a snapshot of the connection with id.
func (s *Server) Connection(id string) (Connection, bool) {
	if s == nil {
		return Connection{}, false
	}
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	conn := s.connections[id]
	if conn == nil {
		return Connection{}, false
	}
	return connectionSnapshot(conn), true
}

func connectionSnapshot(conn *connectionState) Connection {
	if conn == nil {
		return Connection{}
	}
	out := Connection{
		ID:                  conn.id,
		SessionID:           conn.sessionID,
		StreamID:            conn.streamID,
		Source:              conn.source,
		Destination:         conn.destination,
		SourceNodeID:        conn.sourceNodeID,
		DestinationNodeID:   conn.destinationNodeID,
		SourceInstanceID:    conn.sourceInstanceID,
		DestinationInstance: conn.destinationInstance,
		SourceEndpoint:      cloneEndpoint(conn.sourceEndpoint),
		DestinationEndpoint: cloneEndpoint(conn.destinationEndpoint),
		Media:               conn.media,
		Channels:            conn.channels,
		AudioIn:             conn.audioIn,
		AudioOut:            conn.audioOut,
		SampleRate:          conn.sampleRate,
		FramesPerPacket:     conn.framesPerPacket,
		StartSamplePos:      conn.startSamplePos,
		State:               conn.state,
		CreatedAt:           conn.createdAt,
		UpdatedAt:           conn.updatedAt,
	}
	if conn.lastErr != nil {
		errCopy := *conn.lastErr
		out.Error = &errCopy
	}
	return out
}

func (s *Server) connectionSnapshotsForSessionLocked(sessionID string) []Connection {
	states := make([]*connectionState, 0)
	for _, conn := range s.connections {
		if conn.sessionID == sessionID {
			states = append(states, conn)
		}
	}
	sort.Slice(states, func(i, j int) bool { return states[i].seq < states[j].seq })
	out := make([]Connection, 0, len(states))
	for _, conn := range states {
		out = append(out, connectionSnapshot(conn))
	}
	return out
}

// activeConnectionConflictLocked returns an active connection in the session
// that conflicts with a new connection of the same media. Audio and MIDI
// streams for one instance may be open simultaneously (PWN-307), while a
// duplicate stream for the same media and instance is a connection_conflict.
func (s *Server) activeConnectionConflictLocked(sessionID string, media proto.MediaType, sourceInstanceID, destinationInstanceID string) *connectionState {
	for _, conn := range s.connections {
		if conn.sessionID != sessionID || conn.media != media {
			continue
		}
		if conn.state != proto.StreamCreated && conn.state != proto.StreamStarted {
			continue
		}
		if connectionSharesInstance(conn, sourceInstanceID, destinationInstanceID) {
			return conn
		}
	}
	return nil
}

func connectionSharesInstance(conn *connectionState, sourceInstanceID, destinationInstanceID string) bool {
	if conn == nil {
		return false
	}
	if sourceInstanceID == "" && destinationInstanceID == "" {
		// Endpoint-ref-only connections have no instance identity; preserve
		// the conservative one-active-stream-per-media-per-session rule.
		return true
	}
	if conn.sourceInstanceID == "" && conn.destinationInstance == "" {
		return true
	}
	for _, current := range []string{conn.sourceInstanceID, conn.destinationInstance} {
		if current == "" {
			continue
		}
		if current == sourceInstanceID || current == destinationInstanceID {
			return true
		}
	}
	return false
}

func (s *Server) reserveStreamIDLocked() uint64 {
	candidate := s.nextStreamID + 1
	for {
		_, reserved := s.streamReservations[candidate]
		_, used := s.streamConnections[candidate]
		if !reserved && !used {
			break
		}
		candidate++
	}
	s.streamReservations[candidate] = struct{}{}
	return candidate
}

func (s *Server) handleConnectionCreate(ctx context.Context, node Node, req *proto.Message) (any, *proto.Error) {
	payload, ok := req.Payload.(*proto.ConnectionCreate)
	if !ok || payload == nil {
		return nil, connectionProtoError(proto.ErrorCodeInvalidMessage, "connection.create payload is required")
	}
	sess, perr := s.lookupOwnedSession(node, req.SessionID)
	if perr != nil {
		return nil, perr
	}
	media := payload.Media
	if media == "" {
		media = proto.MediaAudio
	}
	sess.opMu.Lock()
	defer sess.opMu.Unlock()

	s.sessionMu.Lock()
	if sess.ownerNodeID != node.ID {
		s.sessionMu.Unlock()
		return nil, connectionProtoError(proto.ErrorCodePermissionDenied,
			"session %q belongs to another control client", req.SessionID)
	}
	if sess.state == proto.SessionStopped || sess.state == proto.SessionFailed {
		state := sess.state
		s.sessionMu.Unlock()
		return nil, connectionProtoError(proto.ErrorCodeUnknownSession, "session %q is %s", req.SessionID, state)
	}
	if existing := s.activeConnectionConflictLocked(sess.id, media, payload.Source.InstanceID, payload.Destination.InstanceID); existing != nil {
		id := existing.id
		s.sessionMu.Unlock()
		return nil, connectionProtoError(proto.ErrorCodeConnectionConflict,
			"session %q already has active %s connection %q", req.SessionID, media, id)
	}
	sessionRate := sess.sampleRate
	if sessionRate == 0 {
		sessionRate = s.opts.Audio.SampleRate
	}
	sessionID := sess.id
	s.sessionMu.Unlock()

	sampleRate := payload.SampleRate
	if sampleRate == 0 {
		sampleRate = sessionRate
	}
	if sampleRate != sessionRate {
		return nil, connectionProtoError(proto.ErrorCodeSampleRateMismatch,
			"connection sample rate %d does not match session %d",
			sampleRate, sessionRate)
	}
	source, perr := s.resolveConnectionEndpoint(sess, node, payload.Source, "source")
	if perr != nil {
		return nil, perr
	}
	destination, perr := s.resolveConnectionEndpoint(sess, node, payload.Destination, "destination")
	if perr != nil {
		return nil, perr
	}

	var audioIn, audioOut uint16
	if media == proto.MediaAudio {
		var targetPorts proto.AudioPorts
		hasTargetPorts := false
		if destination.instanceID != "" {
			if ports, _, ok := s.connectionInstancePorts(sess, destination.instanceID); ok {
				targetPorts, hasTargetPorts = ports, true
			}
		}
		if !hasTargetPorts && source.instanceID != "" {
			if ports, _, ok := s.connectionInstancePorts(sess, source.instanceID); ok {
				targetPorts, hasTargetPorts = ports, true
			}
		}
		switch {
		case payload.AudioIn != nil || payload.AudioOut != nil:
			if payload.AudioIn == nil || payload.AudioOut == nil {
				return nil, connectionProtoError(proto.ErrorCodeInvalidMessage,
					"connection audioIn and audioOut must be specified together")
			}
			audioIn, audioOut = *payload.AudioIn, *payload.AudioOut
		case payload.Channels != 0:
			audioIn, audioOut = payload.Channels, payload.Channels
		case hasTargetPorts:
			if targetPorts.AudioIn < 0 || targetPorts.AudioIn > 65535 ||
				targetPorts.AudioOut < 0 || targetPorts.AudioOut > 65535 {
				return nil, connectionProtoError(proto.ErrorCodeInvalidMessage,
					"plugin audio port counts are out of range")
			}
			if targetPorts.AudioIn == 0 && targetPorts.AudioOut == 0 {
				return nil, connectionProtoError(proto.ErrorCodePortNotFound,
					"plugin has no audio ports")
			}
			audioIn, audioOut = uint16(targetPorts.AudioIn), uint16(targetPorts.AudioOut)
		default:
			audioIn, audioOut = s.opts.Audio.Channels, s.opts.Audio.Channels
		}
		if audioIn == 0 && audioOut == 0 {
			return nil, connectionProtoError(proto.ErrorCodeInvalidMessage,
				"connection audio stream requires at least one channel")
		}
	}
	framesPerPacket := payload.FramesPerPacket
	if framesPerPacket == 0 {
		framesPerPacket = s.opts.Audio.FramesPerPacket
	}
	if perr := s.validateConnectionInstance(sess, destination, payload.Destination, media, audioIn, audioOut, sampleRate); perr != nil {
		return nil, perr
	}
	if source.instanceID != "" && source.instanceID != destination.instanceID {
		if perr := s.validateConnectionInstance(sess, source, payload.Source, media, audioIn, audioOut, sampleRate); perr != nil {
			return nil, perr
		}
	}
	if media == proto.MediaAudio {
		if perr := validateConnectionAudioConfig(s.opts.Audio, sampleRate, framesPerPacket, audioIn, audioOut); perr != nil {
			return nil, perr
		}
	}
	if source.nodeID == destination.nodeID &&
		sameOptionalString(source.instanceID, destination.instanceID) &&
		*source.endpoint == *destination.endpoint {
		return nil, connectionProtoError(proto.ErrorCodeInvalidMessage,
			"connection source and destination must be different endpoints")
	}

	s.sessionMu.Lock()
	streamID := s.reserveStreamIDLocked()
	s.sessionMu.Unlock()
	releaseStream := true
	defer func() {
		if releaseStream {
			s.releaseStreamReservation(streamID)
		}
	}()

	resolvedChannels := uint16(0)
	openPayload := &proto.StreamOpen{
		StreamID:        streamID,
		Media:           media,
		Channels:        resolvedChannels,
		SampleRate:      sampleRate,
		FramesPerPacket: framesPerPacket,
		SendEndpoint:    cloneEndpoint(source.endpoint),
		ReceiveEndpoint: cloneEndpoint(destination.endpoint),
	}
	if media == proto.MediaAudio {
		inCopy, outCopy := audioIn, audioOut
		openPayload.AudioIn = &inCopy
		openPayload.AudioOut = &outCopy
		if audioIn == audioOut {
			resolvedChannels = audioIn
			openPayload.Channels = resolvedChannels
		}
	}
	openCtx, openCancel := s.nodeContext(s.opts.RequestTimeout)
	msg, err := s.Request(openCtx, destination.nodeID, proto.TypeStreamOpen, sessionID, openPayload)
	openCancel()
	if err != nil {
		if _, structured := proto.AsError(err); !structured {
			s.bestEffortStreamClose(destination.nodeID, sessionID, streamID, "connection.create rollback")
		}
		return nil, s.mapNodeError(err, "stream.open")
	}
	opened, ok := msg.Result.(*proto.StreamOpenResult)
	if !ok || opened == nil {
		s.bestEffortStreamClose(destination.nodeID, sessionID, streamID, "connection.create rollback")
		return nil, connectionProtoError(proto.ErrorCodeInvalidMessage, "stream.open returned an unexpected result")
	}
	if opened.StreamID != streamID {
		s.bestEffortStreamClose(destination.nodeID, sessionID, streamID, "connection.create rollback")
		return nil, connectionProtoError(proto.ErrorCodeInvalidMessage,
			"stream.open returned streamId %d for %d", opened.StreamID, streamID)
	}
	if opened.State != "" && opened.State != proto.StreamCreated {
		s.bestEffortStreamClose(destination.nodeID, sessionID, streamID, "connection.create rollback")
		return nil, connectionProtoError(proto.ErrorCodeInvalidMessage,
			"stream.open returned state %q, want %q", opened.State, proto.StreamCreated)
	}

	now := time.Now()
	s.sessionMu.Lock()
	if sess.state == proto.SessionStopped || sess.state == proto.SessionFailed {
		state := sess.state
		s.sessionMu.Unlock()
		releaseStream = false
		s.releaseStreamReservation(streamID)
		s.bestEffortStreamClose(destination.nodeID, sessionID, streamID, "connection.create rollback")
		return nil, connectionProtoError(proto.ErrorCodeUnknownSession, "session %q is %s", req.SessionID, state)
	}
	if existing := s.activeConnectionConflictLocked(sess.id, media, source.instanceID, destination.instanceID); existing != nil {
		id := existing.id
		s.sessionMu.Unlock()
		releaseStream = false
		s.releaseStreamReservation(streamID)
		s.bestEffortStreamClose(destination.nodeID, sessionID, streamID, "connection.create rollback")
		return nil, connectionProtoError(proto.ErrorCodeConnectionConflict,
			"session %q already has active %s connection %q", req.SessionID, media, id)
	}
	delete(s.streamReservations, streamID)
	releaseStream = false
	s.nextConnectionID++
	connID := s.opts.ConnectionIDPrefix + strconv.FormatUint(s.nextConnectionID, 10)
	conn := &connectionState{
		id:                  connID,
		seq:                 s.nextConnectionID,
		sessionID:           sessionID,
		streamID:            streamID,
		source:              payload.Source,
		destination:         payload.Destination,
		sourceNodeID:        source.nodeID,
		destinationNodeID:   destination.nodeID,
		sourceInstanceID:    source.instanceID,
		destinationInstance: destination.instanceID,
		sourceEndpoint:      cloneEndpoint(source.endpoint),
		destinationEndpoint: cloneEndpoint(destination.endpoint),
		media:               media,
		channels:            resolvedChannels,
		audioIn:             audioIn,
		audioOut:            audioOut,
		sampleRate:          sampleRate,
		framesPerPacket:     framesPerPacket,
		state:               proto.StreamCreated,
		createdAt:           now,
		updatedAt:           now,
	}
	s.connections[connID] = conn
	s.streamConnections[streamID] = connID
	if streamID > s.nextStreamID {
		s.nextStreamID = streamID
	}
	s.sessionMu.Unlock()

	// Prepare the receiving endpoint before the sending endpoint starts
	// producing audio. The receiver is opened in the created state above and
	// must be started before the source can send its first UDP packet. The
	// destination's startSamplePos anchors both streams on the instance's
	// shared sample timeline.
	var startSamplePos uint64
	destinationStarted := false
	if destination.nodeID != source.nodeID {
		destStartCtx, destStartCancel := s.nodeContext(s.opts.RequestTimeout)
		msg, err = s.Request(destStartCtx, destination.nodeID, proto.TypeStreamStart, sessionID, &proto.StreamStart{StreamID: streamID})
		destStartCancel()
		if err != nil {
			s.rollbackStartedConnection(connID, false)
			return nil, s.mapNodeError(err, "stream.start")
		}
		destStarted, ok := msg.Result.(*proto.StreamStartResult)
		if !ok || destStarted == nil {
			s.rollbackStartedConnection(connID, false)
			return nil, connectionProtoError(proto.ErrorCodeInvalidMessage,
				"stream.start returned an unexpected result")
		}
		if destStarted.StreamID != streamID {
			s.rollbackStartedConnection(connID, false)
			return nil, connectionProtoError(proto.ErrorCodeInvalidMessage,
				"stream.start returned streamId %d for %d", destStarted.StreamID, streamID)
		}
		if destStarted.State != "" && destStarted.State != proto.StreamStarted {
			s.rollbackStartedConnection(connID, false)
			return nil, connectionProtoError(proto.ErrorCodeInvalidMessage,
				"stream.start returned state %q, want %q", destStarted.State, proto.StreamStarted)
		}
		startSamplePos = destStarted.StartSamplePos
		destinationStarted = true
	}

	sourceStart := &proto.StreamStart{StreamID: streamID}
	if destinationStarted {
		startPos := startSamplePos
		sourceStart.StartSamplePos = &startPos
	}
	startCtx, startCancel := s.nodeContext(s.opts.RequestTimeout)
	msg, err = s.Request(startCtx, source.nodeID, proto.TypeStreamStart, sessionID, sourceStart)
	startCancel()
	if err != nil {
		_, structured := proto.AsError(err)
		s.rollbackStartedConnection(connID, !structured)
		return nil, s.mapNodeError(err, "stream.start")
	}
	started, ok := msg.Result.(*proto.StreamStartResult)
	if !ok || started == nil {
		s.rollbackStartedConnection(connID, true)
		return nil, connectionProtoError(proto.ErrorCodeInvalidMessage, "stream.start returned an unexpected result")
	}
	if started.StreamID != streamID {
		s.rollbackStartedConnection(connID, true)
		return nil, connectionProtoError(proto.ErrorCodeInvalidMessage,
			"stream.start returned streamId %d for %d", started.StreamID, streamID)
	}
	if started.State != "" && started.State != proto.StreamStarted {
		s.rollbackStartedConnection(connID, true)
		return nil, connectionProtoError(proto.ErrorCodeInvalidMessage,
			"stream.start returned state %q, want %q", started.State, proto.StreamStarted)
	}
	if !destinationStarted {
		startSamplePos = started.StartSamplePos
	}

	now = time.Now()
	s.sessionMu.Lock()
	current := s.connections[connID]
	if current == nil || current.state == proto.StreamFailed || current.state == proto.StreamStopped {
		s.sessionMu.Unlock()
		s.rollbackStartedConnection(connID, true)
		return nil, connectionProtoError(proto.ErrorCodeNodeUnavailable,
			"connection %q became unavailable during stream.start", connID)
	}
	if sess.state == proto.SessionStopped || sess.state == proto.SessionFailed {
		state := sess.state
		s.sessionMu.Unlock()
		s.rollbackStartedConnection(connID, true)
		return nil, connectionProtoError(proto.ErrorCodeUnknownSession, "session %q is %s", req.SessionID, state)
	}
	current.state = proto.StreamStarted
	current.startSamplePos = startSamplePos
	current.updatedAt = now
	if sess.state == proto.SessionConfiguring {
		sess.state = proto.SessionRunning
		sess.updatedAt = now
	}
	for _, instanceID := range []string{source.instanceID, destination.instanceID} {
		if instanceID == "" {
			continue
		}
		if inst := sess.instances[instanceID]; inst != nil && inst.state == proto.InstanceCreated {
			inst.state = proto.InstanceStarted
			inst.updatedAt = now
			sess.updatedAt = now
		}
	}
	sess.updatedAt = now
	s.sessionMu.Unlock()
	s.logInfof("connection created: id=%s session=%s stream=%d source=%s/%s destination=%s/%s media=%s channels=%d/%d sample-rate=%d frames=%d start-sample-pos=%d",
		connID, sessionID, streamID, source.nodeID, source.instanceID, destination.nodeID, destination.instanceID,
		media, audioIn, audioOut, sampleRate, framesPerPacket, startSamplePos)

	return &proto.ConnectionInfo{
		ConnectionID:   connID,
		StreamID:       streamID,
		State:          proto.StreamStarted,
		StartSamplePos: startSamplePos,
	}, nil
}

func (s *Server) connectionInstancePorts(sess *sessionState, instanceID string) (proto.AudioPorts, uint32, bool) {
	if strings.TrimSpace(instanceID) == "" {
		return proto.AudioPorts{}, 0, false
	}
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	inst := sess.instances[instanceID]
	if inst == nil {
		return proto.AudioPorts{}, 0, false
	}
	return inst.ports, inst.sampleRate, true
}

func (s *Server) validateConnectionInstance(sess *sessionState, endpoint resolvedEndpoint, ref proto.EndpointRef, media proto.MediaType, audioIn, audioOut uint16, sampleRate uint32) *proto.Error {
	if endpoint.instanceID == "" {
		return nil
	}
	ports, instanceRate, ok := s.connectionInstancePorts(sess, endpoint.instanceID)
	if !ok {
		return nil
	}
	if instanceRate != 0 && sampleRate != instanceRate {
		return connectionProtoError(proto.ErrorCodeSampleRateMismatch,
			"connection sample rate %d does not match instance %d", sampleRate, instanceRate)
	}
	if media == proto.MediaMIDI {
		if ports.MidiIn == 0 && ports.MidiOut == 0 {
			return connectionProtoError(proto.ErrorCodePortNotFound, "plugin has no MIDI ports")
		}
		switch ref.Port {
		case "midi_in":
			if ports.MidiIn == 0 {
				return connectionProtoError(proto.ErrorCodePortNotFound, "plugin has no MIDI input port")
			}
		case "midi_out":
			if ports.MidiOut == 0 {
				return connectionProtoError(proto.ErrorCodePortNotFound, "plugin has no MIDI output port")
			}
		}
		return nil
	}
	if ports.AudioIn == 0 && ports.AudioOut == 0 {
		return connectionProtoError(proto.ErrorCodePortNotFound, "plugin has no audio ports")
	}
	if int(audioIn) != ports.AudioIn || int(audioOut) != ports.AudioOut {
		return connectionProtoError(proto.ErrorCodeInvalidMessage,
			"connection audio channels %d/%d do not match plugin %d/%d",
			audioIn, audioOut, ports.AudioIn, ports.AudioOut)
	}
	return nil
}

func validateConnectionAudioConfig(base config.AudioConfig, sampleRate uint32, frames, audioIn, audioOut uint16) *proto.Error {
	cfg := audio.DefaultConfig()
	cfg.SampleRate = sampleRate
	cfg.FramesPerPacket = frames
	if audioIn == audioOut {
		cfg.Channels = audioIn
	} else {
		cfg.Channels = 0
		// From the plugin's perspective audioOut is sent to the source and
		// audioIn is received from it.
		cfg.SendChannels = audioOut
		cfg.ReceiveChannels = audioIn
	}
	if base.MaxPacketSize > 0 {
		cfg.MaxPacketSize = base.MaxPacketSize
	}
	if base.Version != 0 {
		cfg.Version = base.Version
	}
	if base.Magic != "" {
		cfg.Magic = base.Magic
	}
	if err := cfg.Validate(); err != nil {
		return connectionProtoError(proto.ErrorCodeInvalidMessage, "connection audio configuration: %v", err)
	}
	return nil
}

func (s *Server) handleConnectionRemove(ctx context.Context, node Node, req *proto.Message) (any, *proto.Error) {
	payload, ok := req.Payload.(*proto.ConnectionRemove)
	if !ok || payload == nil {
		return nil, connectionProtoError(proto.ErrorCodeInvalidMessage, "connection.remove payload is required")
	}
	sess, perr := s.lookupOwnedSession(node, req.SessionID)
	if perr != nil {
		return nil, perr
	}
	sess.opMu.Lock()
	defer sess.opMu.Unlock()

	s.sessionMu.Lock()
	if sess.ownerNodeID != node.ID {
		s.sessionMu.Unlock()
		return nil, connectionProtoError(proto.ErrorCodePermissionDenied,
			"session %q belongs to another control client", req.SessionID)
	}
	if sess.state == proto.SessionStopped {
		s.sessionMu.Unlock()
		return nil, connectionProtoError(proto.ErrorCodeUnknownSession, "session %q is stopped", req.SessionID)
	}
	conn := s.connections[payload.ConnectionID]
	if conn == nil || conn.sessionID != sess.id {
		s.sessionMu.Unlock()
		return nil, connectionProtoError(proto.ErrorCodeUnknownInstance,
			"unknown connection %q", payload.ConnectionID)
	}
	connID := conn.id
	s.sessionMu.Unlock()

	if perr := s.closeConnectionRecord(connID, "connection.remove", s.opts.RequestTimeout); perr != nil {
		return nil, perr
	}
	return &proto.ConnectionRemoved{ConnectionID: connID}, nil
}

func (s *Server) resolveConnectionEndpoint(sess *sessionState, node Node, ref proto.EndpointRef, field string) (resolvedEndpoint, *proto.Error) {
	if strings.TrimSpace(ref.InstanceID) != "" {
		s.sessionMu.Lock()
		inst := sess.instances[ref.InstanceID]
		if inst == nil || inst.state == proto.InstanceStopped || inst.state == proto.InstanceFailed {
			s.sessionMu.Unlock()
			return resolvedEndpoint{}, connectionProtoError(proto.ErrorCodeUnknownInstance,
				"%s instance %q is not available", field, ref.InstanceID)
		}
		nodeID := inst.nodeID
		instanceID := inst.id
		endpoint := cloneEndpoint(inst.udpEndpoint)
		s.sessionMu.Unlock()
		if strings.TrimSpace(ref.NodeID) != "" && ref.NodeID != nodeID {
			nodeSnapshot, ok := s.liveNodeByRef(ref.NodeID)
			if !ok || nodeSnapshot.ID != nodeID {
				return resolvedEndpoint{}, connectionProtoError(proto.ErrorCodeInvalidMessage,
					"%s nodeId %q does not match instance node %q", field, ref.NodeID, nodeID)
			}
		}
		if _, ok := s.liveNodeByID(nodeID); !ok {
			return resolvedEndpoint{}, connectionProtoError(proto.ErrorCodeNodeUnavailable,
				"%s node %q is not available", field, nodeID)
		}
		if endpoint == nil {
			return resolvedEndpoint{}, connectionProtoError(proto.ErrorCodeUDPUnreachable,
				"%s instance %q has no UDP endpoint", field, instanceID)
		}
		return resolvedEndpoint{nodeID: nodeID, instanceID: instanceID, endpoint: endpoint}, nil
	}

	nodeSnapshot, ok := s.liveNodeByRef(ref.NodeID)
	if !ok {
		return resolvedEndpoint{}, connectionProtoError(proto.ErrorCodeNodeUnavailable,
			"%s node %q is not available", field, ref.NodeID)
	}
	if nodeSnapshot.Role == proto.RoleCtl && nodeSnapshot.ID != node.ID {
		return resolvedEndpoint{}, connectionProtoError(proto.ErrorCodePermissionDenied,
			"%s control client node %q is not the session owner", field, nodeSnapshot.ID)
	}
	if nodeSnapshot.Role == proto.RoleAgent {
		s.sessionMu.Lock()
		var matched *instanceState
		for _, inst := range sess.instances {
			if inst.nodeID != nodeSnapshot.ID {
				continue
			}
			if inst.state == proto.InstanceStopped || inst.state == proto.InstanceFailed {
				continue
			}
			if matched == nil || inst.seq < matched.seq {
				matched = inst
			}
		}
		var instanceID string
		var endpoint *proto.UDPEndpoint
		if matched != nil {
			instanceID = matched.id
			endpoint = cloneEndpoint(matched.udpEndpoint)
		}
		s.sessionMu.Unlock()
		if endpoint == nil {
			endpoint = cloneEndpoint(nodeSnapshot.UDPEndpoint)
		}
		if endpoint == nil {
			return resolvedEndpoint{}, connectionProtoError(proto.ErrorCodeUDPUnreachable,
				"%s node %q has no UDP endpoint", field, nodeSnapshot.ID)
		}
		return resolvedEndpoint{nodeID: nodeSnapshot.ID, instanceID: instanceID, endpoint: endpoint}, nil
	}
	endpoint := cloneEndpoint(nodeSnapshot.UDPEndpoint)
	if endpoint == nil {
		return resolvedEndpoint{}, connectionProtoError(proto.ErrorCodeUDPUnreachable,
			"%s control client node %q has no UDP endpoint", field, nodeSnapshot.ID)
	}
	return resolvedEndpoint{nodeID: nodeSnapshot.ID, endpoint: endpoint}, nil
}

func (s *Server) liveNodeByID(id string) (Node, bool) {
	if s == nil || strings.TrimSpace(id) == "" {
		return Node{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.nodes[id]
	if st == nil || st.expiring {
		return Node{}, false
	}
	select {
	case <-st.conn.Done():
		return Node{}, false
	default:
		return st.snapshotLocked(), true
	}
}

func (s *Server) liveNodeByRef(ref string) (Node, bool) {
	if strings.TrimSpace(ref) == "" {
		return Node{}, false
	}
	if node, ok := s.liveNodeByID(ref); ok {
		return node, true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var matched *nodeState
	for _, st := range s.nodes {
		if st.expiring || st.name != ref {
			continue
		}
		select {
		case <-st.conn.Done():
			continue
		default:
		}
		if matched == nil || st.seq < matched.seq {
			matched = st
		}
	}
	if matched == nil {
		return Node{}, false
	}
	return matched.snapshotLocked(), true
}

func sameOptionalString(a, b string) bool {
	if a == "" || b == "" {
		return true
	}
	return a == b
}

func (s *Server) releaseStreamReservation(streamID uint64) {
	s.sessionMu.Lock()
	delete(s.streamReservations, streamID)
	s.sessionMu.Unlock()
}

func (s *Server) rollbackStartedConnection(connID string, closeSource bool) {
	s.sessionMu.Lock()
	conn := s.connections[connID]
	if conn == nil {
		s.sessionMu.Unlock()
		return
	}
	sourceNodeID := conn.sourceNodeID
	destinationNodeID := conn.destinationNodeID
	sessionID := conn.sessionID
	streamID := conn.streamID
	delete(s.connections, connID)
	delete(s.streamConnections, streamID)
	s.sessionMu.Unlock()
	s.logWarnf("rolling back connection %s (session=%s stream=%d)", connID, sessionID, streamID)

	s.bestEffortStreamClose(destinationNodeID, sessionID, streamID, "connection.create rollback")
	if closeSource && sourceNodeID != destinationNodeID {
		s.bestEffortStreamClose(sourceNodeID, sessionID, streamID, "connection.create rollback")
	}
}

func (s *Server) bestEffortStreamClose(nodeID, sessionID string, streamID uint64, reason string) {
	if strings.TrimSpace(nodeID) == "" {
		return
	}
	timeout := s.opts.CleanupTimeout
	if timeout <= 0 {
		timeout = DefaultCleanupTimeout
	}
	ctx, cancel := s.nodeContext(timeout)
	msg, err := s.Request(ctx, nodeID, proto.TypeStreamClose, sessionID, &proto.StreamClose{
		StreamID: streamID,
		Reason:   reason,
	})
	cancel()
	if err != nil {
		if isNodeGoneError(err) {
			s.logDebugf("best-effort stream.close skipped: node=%s session=%s stream=%d: %v", nodeID, sessionID, streamID, err)
		} else {
			s.logWarnf("best-effort stream.close failed: node=%s session=%s stream=%d reason=%q: %v",
				nodeID, sessionID, streamID, reason, err)
		}
		return
	}
	if perr, ok := validateStreamCloseResult(msg, streamID); !ok {
		s.logWarnf("best-effort stream.close failed: node=%s session=%s stream=%d reason=%q: code=%s message=%s",
			nodeID, sessionID, streamID, reason, perr.Code, perr.Message)
	}
}

func (s *Server) sendStreamClose(nodeID, sessionID string, streamID uint64, reason string, timeout time.Duration) *proto.Error {
	if strings.TrimSpace(nodeID) == "" {
		return nil
	}
	ctx, cancel := s.nodeContext(timeout)
	msg, err := s.Request(ctx, nodeID, proto.TypeStreamClose, sessionID, &proto.StreamClose{
		StreamID: streamID,
		Reason:   reason,
	})
	cancel()
	if err != nil {
		if isNodeGoneError(err) {
			return nil
		}
		if perr, ok := proto.AsError(err); ok && perr != nil {
			if perr.Code == proto.ErrorCodeUnknownInstance || perr.Code == proto.ErrorCodeUnknownSession {
				return nil
			}
		}
		return s.mapNodeError(err, "stream.close")
	}
	perr, ok := validateStreamCloseResult(msg, streamID)
	if !ok {
		return perr
	}
	return nil
}

func validateStreamCloseResult(msg *proto.Message, streamID uint64) (*proto.Error, bool) {
	if msg == nil {
		return connectionProtoError(proto.ErrorCodeInvalidMessage, "stream.close returned no response"), false
	}
	result, ok := msg.Result.(*proto.StreamCloseResult)
	if !ok || result == nil {
		return connectionProtoError(proto.ErrorCodeInvalidMessage, "stream.close returned an unexpected result"), false
	}
	if result.StreamID != streamID {
		return connectionProtoError(proto.ErrorCodeInvalidMessage,
			"stream.close returned streamId %d for %d", result.StreamID, streamID), false
	}
	if result.State != "" && result.State != proto.StreamStopped {
		return connectionProtoError(proto.ErrorCodeInvalidMessage,
			"stream.close returned state %q, want %q", result.State, proto.StreamStopped), false
	}
	return nil, true
}

func (s *Server) closeConnectionRecord(connID, reason string, timeout time.Duration) *proto.Error {
	s.sessionMu.Lock()
	conn := s.connections[connID]
	if conn == nil {
		s.sessionMu.Unlock()
		return nil
	}
	if conn.state == proto.StreamStopped {
		delete(s.connections, connID)
		delete(s.streamConnections, conn.streamID)
		sessionID := conn.sessionID
		streamID := conn.streamID
		s.sessionMu.Unlock()
		s.logDebugf("connection %s already stopped: session=%s stream=%d", connID, sessionID, streamID)
		return nil
	}
	sourceNodeID := conn.sourceNodeID
	destinationNodeID := conn.destinationNodeID
	sourceClosed := conn.sourceClosed
	destinationClosed := conn.destinationClosed
	sessionID := conn.sessionID
	streamID := conn.streamID
	s.sessionMu.Unlock()

	var firstErr *proto.Error
	if timeout <= 0 {
		timeout = s.opts.RequestTimeout
	}
	if sourceNodeID == destinationNodeID {
		if !sourceClosed || !destinationClosed {
			perr := s.sendStreamClose(sourceNodeID, sessionID, streamID, reason, timeout)
			if perr != nil {
				firstErr = perr
			} else {
				sourceClosed = true
				destinationClosed = true
			}
		}
	} else {
		if !sourceClosed {
			if perr := s.sendStreamClose(sourceNodeID, sessionID, streamID, reason, timeout); perr != nil {
				firstErr = perr
			} else {
				sourceClosed = true
			}
		}
		if !destinationClosed {
			if perr := s.sendStreamClose(destinationNodeID, sessionID, streamID, reason, timeout); perr != nil {
				if firstErr == nil {
					firstErr = perr
				}
			} else {
				destinationClosed = true
			}
		}
	}

	now := time.Now()
	s.sessionMu.Lock()
	current := s.connections[connID]
	if current != nil {
		current.sourceClosed = sourceClosed
		current.destinationClosed = destinationClosed
		if firstErr == nil {
			current.state = proto.StreamStopped
			current.updatedAt = now
			delete(s.connections, connID)
			delete(s.streamConnections, current.streamID)
		} else {
			current.state = proto.StreamFailed
			current.lastErr = firstErr
			current.updatedAt = now
		}
	}
	s.sessionMu.Unlock()
	if firstErr != nil {
		s.logWarnf("failed to close connection %s: session=%s stream=%d reason=%q: code=%s message=%s",
			connID, sessionID, streamID, reason, firstErr.Code, firstErr.Message)
	} else {
		s.logInfof("connection closed: id=%s session=%s stream=%d reason=%q", connID, sessionID, streamID, reason)
	}
	return firstErr
}

func (s *Server) connectionIDsForSession(sessionID string) []string {
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	states := make([]*connectionState, 0)
	for _, conn := range s.connections {
		if conn.sessionID == sessionID {
			states = append(states, conn)
		}
	}
	sort.Slice(states, func(i, j int) bool { return states[i].seq < states[j].seq })
	ids := make([]string, 0, len(states))
	for _, conn := range states {
		ids = append(ids, conn.id)
	}
	return ids
}

func (s *Server) connectionIDsForInstance(sessionID, instanceID string) []string {
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	states := make([]*connectionState, 0)
	for _, conn := range s.connections {
		if conn.sessionID != sessionID {
			continue
		}
		if conn.sourceInstanceID == instanceID || conn.destinationInstance == instanceID {
			states = append(states, conn)
		}
	}
	sort.Slice(states, func(i, j int) bool { return states[i].seq < states[j].seq })
	ids := make([]string, 0, len(states))
	for _, conn := range states {
		ids = append(ids, conn.id)
	}
	return ids
}

func (s *Server) closeSessionConnections(sessionID, reason string) *proto.Error {
	var firstErr *proto.Error
	for _, connID := range s.connectionIDsForSession(sessionID) {
		if perr := s.closeConnectionRecord(connID, reason, s.opts.RequestTimeout); perr != nil && firstErr == nil {
			firstErr = perr
		}
	}
	return firstErr
}

func (s *Server) closeInstanceConnections(sessionID, instanceID, reason string) *proto.Error {
	var firstErr *proto.Error
	for _, connID := range s.connectionIDsForInstance(sessionID, instanceID) {
		if perr := s.closeConnectionRecord(connID, reason, s.opts.RequestTimeout); perr != nil && firstErr == nil {
			firstErr = perr
		}
	}
	return firstErr
}

func (s *Server) markConnectionStreamStateLocked(conn *connectionState, state proto.StreamState, streamErr *proto.Error, now time.Time) {
	if conn == nil {
		return
	}
	switch state {
	case proto.StreamCreated:
		if conn.state == proto.StreamCreated {
			conn.updatedAt = now
		}
	case proto.StreamStarted:
		if conn.state == proto.StreamCreated || conn.state == proto.StreamStarted {
			conn.state = proto.StreamStarted
			conn.updatedAt = now
		}
	case proto.StreamStopped:
		conn.state = proto.StreamStopped
		conn.updatedAt = now
	case proto.StreamFailed:
		conn.state = proto.StreamFailed
		if streamErr != nil {
			errCopy := *streamErr
			conn.lastErr = &errCopy
		}
		conn.updatedAt = now
	}
}

func (s *Server) connectionByStreamLocked(sessionID string, streamID uint64) *connectionState {
	connID := s.streamConnections[streamID]
	if connID == "" {
		return nil
	}
	conn := s.connections[connID]
	if conn == nil || conn.sessionID != sessionID {
		return nil
	}
	return conn
}

func connectionProtoError(code proto.ErrorCode, format string, args ...any) *proto.Error {
	return &proto.Error{Code: code, Message: fmt.Sprintf(format, args...)}
}
