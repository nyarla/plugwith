package daemon

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

// Session is a snapshot of a daemon-node session and its instances.
type Session struct {
	ID          string
	OwnerNodeID string
	Name        string
	SampleRate  uint32
	State       proto.SessionState
	Instances   []Instance
	Connections []Connection
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Instance is a snapshot of a plugin instance managed by a session.
type Instance struct {
	ID              string
	SessionID       string
	NodeID          string
	Plugin          proto.PluginSelection
	Environment     *proto.Environment
	UDPEndpoint     *proto.UDPEndpoint
	Ports           proto.AudioPorts
	Format          proto.PluginFormat
	Name            string
	Vendor          string
	PluginID        string
	LatencySamples  *int
	TailSamples     *int
	SampleFormats   []string
	SampleRate      uint32
	FramesPerPacket uint16
	State           proto.InstanceState
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

type sessionState struct {
	id          string
	seq         uint64
	ownerNodeID string
	name        string
	sampleRate  uint32
	state       proto.SessionState
	instances   map[string]*instanceState
	nodes       map[string]struct{}
	createdAt   time.Time
	updatedAt   time.Time
	opMu        sync.Mutex
}

type instanceState struct {
	id              string
	seq             uint64
	nodeInstanceID  string
	sessionID       string
	nodeID          string
	plugin          proto.PluginSelection
	environment     *proto.Environment
	udpEndpoint     *proto.UDPEndpoint
	ports           proto.AudioPorts
	format          proto.PluginFormat
	name            string
	vendor          string
	pluginID        string
	latencySamples  *int
	tailSamples     *int
	sampleFormats   []string
	sampleRate      uint32
	framesPerPacket uint16
	state           proto.InstanceState
	createdAt       time.Time
	updatedAt       time.Time
}

// Sessions returns snapshots of all sessions in creation order.
func (s *Server) Sessions() []Session {
	if s == nil {
		return nil
	}
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	states := make([]*sessionState, 0, len(s.sessions))
	for _, sess := range s.sessions {
		states = append(states, sess)
	}
	sort.Slice(states, func(i, j int) bool { return states[i].seq < states[j].seq })
	out := make([]Session, 0, len(states))
	for _, sess := range states {
		out = append(out, s.sessionSnapshotLocked(sess))
	}
	return out
}

// Session returns a snapshot of the session with id.
func (s *Server) Session(id string) (Session, bool) {
	if s == nil {
		return Session{}, false
	}
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	sess := s.sessions[id]
	if sess == nil {
		return Session{}, false
	}
	return s.sessionSnapshotLocked(sess), true
}

func (s *Server) sessionSnapshotLocked(sess *sessionState) Session {
	instances := make([]*instanceState, 0, len(sess.instances))
	for _, inst := range sess.instances {
		instances = append(instances, inst)
	}
	sort.Slice(instances, func(i, j int) bool { return instances[i].seq < instances[j].seq })
	out := Session{
		ID:          sess.id,
		OwnerNodeID: sess.ownerNodeID,
		Name:        sess.name,
		SampleRate:  sess.sampleRate,
		State:       sess.state,
		CreatedAt:   sess.createdAt,
		UpdatedAt:   sess.updatedAt,
		Instances:   make([]Instance, 0, len(instances)),
		Connections: s.connectionSnapshotsForSessionLocked(sess.id),
	}
	for _, inst := range instances {
		out.Instances = append(out.Instances, Instance{
			ID:              inst.id,
			SessionID:       inst.sessionID,
			NodeID:          inst.nodeID,
			Plugin:          inst.plugin,
			Environment:     cloneEnvironment(inst.environment),
			UDPEndpoint:     cloneEndpoint(inst.udpEndpoint),
			Ports:           inst.ports,
			Format:          inst.format,
			Name:            inst.name,
			Vendor:          inst.vendor,
			PluginID:        inst.pluginID,
			LatencySamples:  cloneInstanceInt(inst.latencySamples),
			TailSamples:     cloneInstanceInt(inst.tailSamples),
			SampleFormats:   append([]string(nil), inst.sampleFormats...),
			SampleRate:      inst.sampleRate,
			FramesPerPacket: inst.framesPerPacket,
			State:           inst.state,
			CreatedAt:       inst.createdAt,
			UpdatedAt:       inst.updatedAt,
		})
	}
	return out
}

func (s *Server) handleSessionCreate(ctx context.Context, node Node, req *proto.Message) (any, *proto.Error) {
	payload, ok := req.Payload.(*proto.SessionCreate)
	if !ok || payload == nil {
		return nil, sessionProtoError(proto.ErrorCodeInvalidMessage, "session.create payload is required")
	}
	if node.Role != proto.RoleCtl {
		return nil, sessionProtoError(proto.ErrorCodePermissionDenied, "only control clients may create sessions")
	}
	if payload.SampleRate != s.opts.Audio.SampleRate {
		return nil, sessionProtoError(proto.ErrorCodeSampleRateMismatch,
			"session sample rate %d does not match configured %d", payload.SampleRate, s.opts.Audio.SampleRate)
	}
	now := time.Now()
	s.sessionMu.Lock()
	s.nextSessionID++
	id := s.opts.SessionIDPrefix + strconv.FormatUint(s.nextSessionID, 10)
	sess := &sessionState{
		id:          id,
		seq:         s.nextSessionID,
		ownerNodeID: node.ID,
		name:        payload.Name,
		sampleRate:  payload.SampleRate,
		state:       proto.SessionConfiguring,
		instances:   make(map[string]*instanceState),
		nodes:       make(map[string]struct{}),
		createdAt:   now,
		updatedAt:   now,
	}
	s.sessions[id] = sess
	s.sessionMu.Unlock()
	s.logInfof("session created: id=%s owner=%s name=%q sample-rate=%d", id, node.ID, payload.Name, payload.SampleRate)
	return &proto.SessionCreated{SessionID: id, State: proto.SessionConfiguring}, nil
}

func (s *Server) handleSessionClose(ctx context.Context, node Node, req *proto.Message) (any, *proto.Error) {
	payload, ok := req.Payload.(*proto.SessionClose)
	if !ok || payload == nil {
		return nil, sessionProtoError(proto.ErrorCodeInvalidMessage, "session.close payload is required")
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
		return nil, sessionProtoError(proto.ErrorCodePermissionDenied, "session %q belongs to another control client", req.SessionID)
	}
	state := sess.state
	s.sessionMu.Unlock()
	if state == proto.SessionStopped {
		s.logDebugf("session %s is already stopped", sess.id)
		return &proto.SessionClosed{SessionID: sess.id, State: proto.SessionStopped}, nil
	}
	if perr := s.closeSessionSerialized(sess, payload.Reason); perr != nil {
		return nil, perr
	}
	s.logInfof("session closed: id=%s reason=%q", sess.id, payload.Reason)
	return &proto.SessionClosed{SessionID: sess.id, State: proto.SessionStopped}, nil
}

func (s *Server) handleInstanceCreate(ctx context.Context, node Node, req *proto.Message) (any, *proto.Error) {
	payload, ok := req.Payload.(*proto.InstanceCreate)
	if !ok || payload == nil {
		return nil, sessionProtoError(proto.ErrorCodeInvalidMessage, "instance.create payload is required")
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
		return nil, sessionProtoError(proto.ErrorCodePermissionDenied, "session %q belongs to another control client", req.SessionID)
	}
	if sess.state == proto.SessionStopped || sess.state == proto.SessionFailed {
		state := sess.state
		s.sessionMu.Unlock()
		return nil, sessionProtoError(proto.ErrorCodeUnknownSession, "session %q is %s", req.SessionID, state)
	}
	sampleRate := sess.sampleRate
	s.sessionMu.Unlock()

	if payload.SampleRate != 0 && payload.SampleRate != sampleRate {
		return nil, sessionProtoError(proto.ErrorCodeSampleRateMismatch,
			"instance sample rate %d does not match session %d", payload.SampleRate, sampleRate)
	}

	target, resolvedPlugin, perr := s.selectAgentNodeForPlugin(payload)
	if perr != nil {
		return nil, perr
	}
	s.logDebugf("instance.create: session=%s plugin=%s path=%q id=%q target=%s",
		sess.id, resolvedPlugin.Format, resolvedPlugin.Path, resolvedPlugin.ID, target.ID)
	forward := *payload
	forward.Plugin = resolvedPlugin
	if forward.SampleRate == 0 {
		forward.SampleRate = sampleRate
	}

	s.sessionMu.Lock()
	if sess.state == proto.SessionStopped || sess.state == proto.SessionFailed {
		state := sess.state
		s.sessionMu.Unlock()
		return nil, sessionProtoError(proto.ErrorCodeUnknownSession, "session %q is %s", req.SessionID, state)
	}
	s.sessionMu.Unlock()

	reqCtx, cancel := s.nodeContext(s.opts.RequestTimeout)
	msg, err := s.Request(reqCtx, target.ID, proto.TypeInstanceCreate, req.SessionID, &forward)
	cancel()
	if err != nil {
		if _, isProto := proto.AsError(err); !isProto {
			s.cleanupAmbiguousInstanceCreate(target.ID, req.SessionID)
		}
		return nil, s.mapNodeError(err, "instance.create")
	}
	info, ok := msg.Result.(*proto.InstanceInfo)
	if !ok || info == nil {
		s.cleanupAmbiguousInstanceCreate(target.ID, req.SessionID)
		return nil, sessionProtoError(proto.ErrorCodeInvalidMessage, "instance.create returned an unexpected result")
	}
	if info.NodeID != "" && info.NodeID != target.ID {
		s.cleanupAmbiguousInstanceCreate(target.ID, req.SessionID)
		return nil, sessionProtoError(proto.ErrorCodeInvalidMessage,
			"instance.create returned nodeId %q for target %q", info.NodeID, target.ID)
	}
	if info.State != "" && info.State != proto.InstanceCreated {
		s.cleanupAmbiguousInstanceCreate(target.ID, req.SessionID)
		return nil, sessionProtoError(proto.ErrorCodeInvalidMessage,
			"instance.create returned state %q, want %q", info.State, proto.InstanceCreated)
	}
	if perr := validateAgentInstanceInfo(info, sampleRate, forward.FramesPerPacket); perr != nil {
		s.cleanupAmbiguousInstanceCreate(target.ID, req.SessionID)
		return nil, perr
	}
	if perr := validateRequestedInstancePorts(forward.Channels, info.Ports); perr != nil {
		s.cleanupAmbiguousInstanceCreate(target.ID, req.SessionID)
		return nil, perr
	}

	now := time.Now()
	s.sessionMu.Lock()
	if sess.state == proto.SessionStopped || sess.state == proto.SessionFailed {
		state := sess.state
		s.sessionMu.Unlock()
		s.cleanupAmbiguousInstanceCreate(target.ID, req.SessionID)
		return nil, sessionProtoError(proto.ErrorCodeUnknownSession, "session %q is %s", req.SessionID, state)
	}
	s.nextInstanceID++
	daemonID := s.opts.InstanceIDPrefix + strconv.FormatUint(s.nextInstanceID, 10)
	inst := &instanceState{
		id:              daemonID,
		seq:             s.nextInstanceID,
		nodeInstanceID:  info.InstanceID,
		sessionID:       sess.id,
		nodeID:          target.ID,
		plugin:          forward.Plugin,
		environment:     cloneEnvironment(info.Environment),
		udpEndpoint:     cloneEndpoint(info.UDPEndpoint),
		ports:           info.Ports,
		format:          info.Format,
		name:            info.Name,
		vendor:          info.Vendor,
		pluginID:        info.PluginID,
		latencySamples:  cloneInstanceInt(info.LatencySamples),
		tailSamples:     cloneInstanceInt(info.TailSamples),
		sampleFormats:   append([]string(nil), info.SampleFormats...),
		sampleRate:      info.SampleRate,
		framesPerPacket: info.FramesPerPacket,
		state:           proto.InstanceCreated,
		createdAt:       now,
		updatedAt:       now,
	}
	sess.instances[daemonID] = inst
	sess.nodes[target.ID] = struct{}{}
	sess.updatedAt = now
	s.sessionMu.Unlock()
	s.logInfof("instance created: id=%s session=%s node=%s node-instance=%s plugin=%s path=%q id=%q channels=%d/%d midi=%d/%d sample-rate=%d frames=%d",
		daemonID, sess.id, target.ID, info.InstanceID, forward.Plugin.Format, forward.Plugin.Path, forward.Plugin.ID,
		info.Ports.AudioIn, info.Ports.AudioOut, info.Ports.MidiIn, info.Ports.MidiOut,
		info.SampleRate, info.FramesPerPacket)

	return &proto.InstanceInfo{
		InstanceID:      daemonID,
		NodeID:          target.ID,
		Environment:     cloneEnvironment(info.Environment),
		UDPEndpoint:     cloneEndpoint(info.UDPEndpoint),
		Ports:           info.Ports,
		Format:          info.Format,
		Name:            info.Name,
		Vendor:          info.Vendor,
		PluginID:        info.PluginID,
		LatencySamples:  cloneInstanceInt(info.LatencySamples),
		TailSamples:     cloneInstanceInt(info.TailSamples),
		SampleFormats:   append([]string(nil), info.SampleFormats...),
		SampleRate:      info.SampleRate,
		FramesPerPacket: info.FramesPerPacket,
		State:           proto.InstanceCreated,
	}, nil
}

func cloneInstanceInt(value *int) *int {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}

func validateAgentInstanceInfo(info *proto.InstanceInfo, expectedRate uint32, expectedFrames uint16) *proto.Error {
	if info == nil {
		return sessionProtoError(proto.ErrorCodeInvalidMessage, "instance.create result is required")
	}
	switch info.Format {
	case proto.FormatVST2, proto.FormatVST3, proto.FormatCLAP:
	default:
		if info.Format == "" {
			return sessionProtoError(proto.ErrorCodeInvalidMessage, "instance.create result is missing format")
		}
		return sessionProtoError(proto.ErrorCodeInvalidMessage, "instance.create result has invalid format %q", info.Format)
	}
	if strings.TrimSpace(info.Name) == "" {
		return sessionProtoError(proto.ErrorCodeInvalidMessage, "instance.create result is missing name")
	}
	if info.Ports.AudioIn < 0 || info.Ports.AudioOut < 0 ||
		info.Ports.MidiIn < 0 || info.Ports.MidiOut < 0 {
		return sessionProtoError(proto.ErrorCodeInvalidMessage, "instance.create result port counts must not be negative")
	}
	if info.Format == proto.FormatVST2 && info.PluginID != "" {
		return sessionProtoError(proto.ErrorCodeInvalidMessage, "instance.create result pluginId must be empty for vst2")
	}
	if info.SampleRate == 0 {
		return sessionProtoError(proto.ErrorCodeInvalidMessage, "instance.create result sampleRate must be positive")
	}
	if expectedRate != 0 && info.SampleRate != expectedRate {
		return sessionProtoError(proto.ErrorCodeInvalidMessage,
			"instance.create result sampleRate %d does not match session %d", info.SampleRate, expectedRate)
	}
	if info.FramesPerPacket == 0 {
		return sessionProtoError(proto.ErrorCodeInvalidMessage, "instance.create result framesPerPacket must be positive")
	}
	if expectedFrames != 0 && info.FramesPerPacket != expectedFrames {
		return sessionProtoError(proto.ErrorCodeInvalidMessage,
			"instance.create result framesPerPacket %d does not match requested %d",
			info.FramesPerPacket, expectedFrames)
	}
	if info.LatencySamples != nil && *info.LatencySamples < 0 {
		return sessionProtoError(proto.ErrorCodeInvalidMessage, "instance.create result latencySamples must not be negative")
	}
	if info.TailSamples != nil && *info.TailSamples < -1 {
		return sessionProtoError(proto.ErrorCodeInvalidMessage, "instance.create result tailSamples must be -1 or greater")
	}
	if len(info.SampleFormats) > 0 {
		seen := make(map[string]struct{}, len(info.SampleFormats))
		hasFloat32 := false
		for _, sampleFormat := range info.SampleFormats {
			switch sampleFormat {
			case "float32":
				hasFloat32 = true
			case "float64":
			default:
				return sessionProtoError(proto.ErrorCodeInvalidMessage,
					"instance.create result has unknown sample format %q", sampleFormat)
			}
			if _, exists := seen[sampleFormat]; exists {
				return sessionProtoError(proto.ErrorCodeInvalidMessage,
					"instance.create result sampleFormats contains duplicate %q", sampleFormat)
			}
			seen[sampleFormat] = struct{}{}
		}
		if !hasFloat32 {
			return sessionProtoError(proto.ErrorCodeInvalidMessage,
				"instance.create result sampleFormats must include float32")
		}
	}
	return nil
}

func validateRequestedInstancePorts(requested, actual proto.AudioPorts) *proto.Error {
	if requested.AudioIn != 0 && requested.AudioIn != actual.AudioIn {
		return sessionProtoError(proto.ErrorCodeInvalidMessage,
			"instance audio input channels %d do not match plugin %d", requested.AudioIn, actual.AudioIn)
	}
	if requested.AudioOut != 0 && requested.AudioOut != actual.AudioOut {
		return sessionProtoError(proto.ErrorCodeInvalidMessage,
			"instance audio output channels %d do not match plugin %d", requested.AudioOut, actual.AudioOut)
	}
	if requested.MidiIn != 0 && requested.MidiIn != actual.MidiIn {
		return sessionProtoError(proto.ErrorCodeInvalidMessage,
			"instance MIDI input ports %d do not match plugin %d", requested.MidiIn, actual.MidiIn)
	}
	if requested.MidiOut != 0 && requested.MidiOut != actual.MidiOut {
		return sessionProtoError(proto.ErrorCodeInvalidMessage,
			"instance MIDI output ports %d do not match plugin %d", requested.MidiOut, actual.MidiOut)
	}
	return nil
}

func (s *Server) handleInstanceDestroy(ctx context.Context, node Node, req *proto.Message) (any, *proto.Error) {
	payload, ok := req.Payload.(*proto.InstanceDestroy)
	if !ok || payload == nil {
		return nil, sessionProtoError(proto.ErrorCodeInvalidMessage, "instance.destroy payload is required")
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
		return nil, sessionProtoError(proto.ErrorCodePermissionDenied, "session %q belongs to another control client", req.SessionID)
	}
	if sess.state == proto.SessionStopped {
		s.sessionMu.Unlock()
		return nil, sessionProtoError(proto.ErrorCodeUnknownSession, "session %q is stopped", req.SessionID)
	}
	inst := sess.instances[payload.InstanceID]
	if inst == nil || inst.state == proto.InstanceStopped {
		s.sessionMu.Unlock()
		return nil, sessionProtoError(proto.ErrorCodeUnknownInstance, "unknown instance %q", payload.InstanceID)
	}
	nodeID := inst.nodeID
	nodeInstanceID := inst.nodeInstanceID
	s.sessionMu.Unlock()

	if perr := s.closeInstanceConnections(sess.id, payload.InstanceID, "instance destroy"); perr != nil {
		return nil, perr
	}

	reqCtx, cancel := s.nodeContext(s.opts.RequestTimeout)
	msg, err := s.Request(reqCtx, nodeID, proto.TypeInstanceDestroy, req.SessionID, &proto.InstanceDestroy{InstanceID: nodeInstanceID})
	cancel()
	if err != nil {
		perr := s.mapNodeError(err, "instance.destroy")
		switch perr.Code {
		case proto.ErrorCodeUnknownInstance:
			s.setInstanceState(sess.id, payload.InstanceID, proto.InstanceStopped)
		case proto.ErrorCodeTimeout, proto.ErrorCodeNodeUnavailable:
			s.setInstanceState(sess.id, payload.InstanceID, proto.InstanceFailed)
		}
		return nil, perr
	}
	destroyed, ok := msg.Result.(*proto.InstanceDestroyed)
	if !ok || destroyed == nil {
		s.setInstanceState(sess.id, payload.InstanceID, proto.InstanceFailed)
		return nil, sessionProtoError(proto.ErrorCodeInvalidMessage, "instance.destroy returned an unexpected result")
	}
	if destroyed.InstanceID != "" && destroyed.InstanceID != nodeInstanceID {
		s.setInstanceState(sess.id, payload.InstanceID, proto.InstanceFailed)
		return nil, sessionProtoError(proto.ErrorCodeInvalidMessage,
			"instance.destroy returned instanceId %q for %q", destroyed.InstanceID, nodeInstanceID)
	}
	if destroyed.State != "" && destroyed.State != proto.InstanceStopped {
		s.setInstanceState(sess.id, payload.InstanceID, proto.InstanceFailed)
		return nil, sessionProtoError(proto.ErrorCodeInvalidMessage,
			"instance.destroy returned state %q, want %q", destroyed.State, proto.InstanceStopped)
	}

	s.setInstanceState(sess.id, payload.InstanceID, proto.InstanceStopped)
	s.logInfof("instance destroyed: id=%s session=%s node=%s", payload.InstanceID, sess.id, nodeID)
	return &proto.InstanceDestroyed{InstanceID: payload.InstanceID, State: proto.InstanceStopped}, nil
}

func (s *Server) paramInstanceTargetLocked(sess *sessionState, node Node, sessionID, instanceID string) (string, string, *proto.Error) {
	if sess.ownerNodeID != node.ID {
		return "", "", sessionProtoError(proto.ErrorCodePermissionDenied,
			"session %q belongs to another control client", sessionID)
	}
	if sess.state == proto.SessionStopped || sess.state == proto.SessionFailed {
		return "", "", sessionProtoError(proto.ErrorCodeUnknownSession,
			"session %q is %s", sessionID, sess.state)
	}
	inst := sess.instances[instanceID]
	if inst == nil || inst.state == proto.InstanceStopped || inst.state == proto.InstanceFailed {
		return "", "", sessionProtoError(proto.ErrorCodeUnknownInstance, "unknown instance %q", instanceID)
	}
	return inst.nodeID, inst.nodeInstanceID, nil
}

func validateParamValueResult(action string, value *proto.ParamValue, nodeInstanceID string, reqIndex *int, reqParameterID string) *proto.Error {
	if value == nil {
		return sessionProtoError(proto.ErrorCodeInvalidMessage, "%s returned an unexpected result", action)
	}
	if value.InstanceID != nodeInstanceID {
		return sessionProtoError(proto.ErrorCodeInvalidMessage,
			"%s returned instanceId %q for %q", action, value.InstanceID, nodeInstanceID)
	}
	if reqIndex != nil && value.Index != *reqIndex {
		return sessionProtoError(proto.ErrorCodeInvalidMessage,
			"%s returned index %d for requested index %d", action, value.Index, *reqIndex)
	}
	if reqParameterID != "" && value.ParameterID != reqParameterID {
		return sessionProtoError(proto.ErrorCodeInvalidMessage,
			"%s returned parameterId %q for requested %q", action, value.ParameterID, reqParameterID)
	}
	return nil
}

func (s *Server) handleParamList(ctx context.Context, node Node, req *proto.Message) (any, *proto.Error) {
	payload, ok := req.Payload.(*proto.ParamList)
	if !ok || payload == nil {
		return nil, sessionProtoError(proto.ErrorCodeInvalidMessage, "param.list payload is required")
	}
	sess, perr := s.lookupOwnedSession(node, req.SessionID)
	if perr != nil {
		return nil, perr
	}
	sess.opMu.Lock()
	defer sess.opMu.Unlock()

	s.sessionMu.Lock()
	nodeID, nodeInstanceID, perr := s.paramInstanceTargetLocked(sess, node, req.SessionID, payload.InstanceID)
	s.sessionMu.Unlock()
	if perr != nil {
		return nil, perr
	}

	reqCtx, cancel := s.nodeContext(s.opts.RequestTimeout)
	msg, err := s.Request(reqCtx, nodeID, proto.TypeParamList, req.SessionID, &proto.ParamList{InstanceID: nodeInstanceID})
	cancel()
	if err != nil {
		return nil, s.mapNodeError(err, "param.list")
	}
	result, ok := msg.Result.(*proto.ParamListResult)
	if !ok || result == nil {
		return nil, sessionProtoError(proto.ErrorCodeInvalidMessage, "param.list returned an unexpected result")
	}
	if result.InstanceID != nodeInstanceID {
		return nil, sessionProtoError(proto.ErrorCodeInvalidMessage,
			"param.list returned instanceId %q for %q", result.InstanceID, nodeInstanceID)
	}
	parameters := make([]proto.ParamInfo, len(result.Parameters))
	copy(parameters, result.Parameters)
	s.logDebugf("parameter list: session=%s instance=%s node=%s count=%d",
		sess.id, payload.InstanceID, nodeID, len(parameters))
	return &proto.ParamListResult{
		InstanceID: payload.InstanceID,
		Parameters: parameters,
	}, nil
}

func (s *Server) handleParamGet(ctx context.Context, node Node, req *proto.Message) (any, *proto.Error) {
	payload, ok := req.Payload.(*proto.ParamGet)
	if !ok || payload == nil {
		return nil, sessionProtoError(proto.ErrorCodeInvalidMessage, "param.get payload is required")
	}
	sess, perr := s.lookupOwnedSession(node, req.SessionID)
	if perr != nil {
		return nil, perr
	}
	sess.opMu.Lock()
	defer sess.opMu.Unlock()

	s.sessionMu.Lock()
	nodeID, nodeInstanceID, perr := s.paramInstanceTargetLocked(sess, node, req.SessionID, payload.InstanceID)
	s.sessionMu.Unlock()
	if perr != nil {
		return nil, perr
	}

	forward := &proto.ParamGet{InstanceID: nodeInstanceID, ParameterID: payload.ParameterID}
	if payload.Index != nil {
		index := *payload.Index
		forward.Index = &index
	}
	reqCtx, cancel := s.nodeContext(s.opts.RequestTimeout)
	msg, err := s.Request(reqCtx, nodeID, proto.TypeParamGet, req.SessionID, forward)
	cancel()
	if err != nil {
		return nil, s.mapNodeError(err, "param.get")
	}
	value, ok := msg.Result.(*proto.ParamValue)
	if !ok {
		return nil, sessionProtoError(proto.ErrorCodeInvalidMessage, "param.get returned an unexpected result")
	}
	if perr := validateParamValueResult("param.get", value, nodeInstanceID, payload.Index, payload.ParameterID); perr != nil {
		return nil, perr
	}
	s.logDebugf("parameter get: session=%s instance=%s node=%s parameter=%s index=%d value=%v",
		sess.id, payload.InstanceID, nodeID, value.ParameterID, value.Index, value.Value)
	return &proto.ParamValue{
		InstanceID:  payload.InstanceID,
		Index:       value.Index,
		ParameterID: value.ParameterID,
		Value:       value.Value,
		Display:     value.Display,
	}, nil
}

func (s *Server) handleParamSet(ctx context.Context, node Node, req *proto.Message) (any, *proto.Error) {
	payload, ok := req.Payload.(*proto.ParamSet)
	if !ok || payload == nil {
		return nil, sessionProtoError(proto.ErrorCodeInvalidMessage, "param.set payload is required")
	}
	sess, perr := s.lookupOwnedSession(node, req.SessionID)
	if perr != nil {
		return nil, perr
	}
	sess.opMu.Lock()
	defer sess.opMu.Unlock()

	s.sessionMu.Lock()
	nodeID, nodeInstanceID, perr := s.paramInstanceTargetLocked(sess, node, req.SessionID, payload.InstanceID)
	s.sessionMu.Unlock()
	if perr != nil {
		return nil, perr
	}

	forward := &proto.ParamSet{
		InstanceID:  nodeInstanceID,
		ParameterID: payload.ParameterID,
		Value:       payload.Value,
	}
	if payload.Index != nil {
		index := *payload.Index
		forward.Index = &index
	}
	reqCtx, cancel := s.nodeContext(s.opts.RequestTimeout)
	msg, err := s.Request(reqCtx, nodeID, proto.TypeParamSet, req.SessionID, forward)
	cancel()
	if err != nil {
		return nil, s.mapNodeError(err, "param.set")
	}
	value, ok := msg.Result.(*proto.ParamValue)
	if !ok {
		return nil, sessionProtoError(proto.ErrorCodeInvalidMessage, "param.set returned an unexpected result")
	}
	if perr := validateParamValueResult("param.set", value, nodeInstanceID, payload.Index, payload.ParameterID); perr != nil {
		return nil, perr
	}
	s.logDebugf("parameter set: session=%s instance=%s node=%s parameter=%s value=%v",
		sess.id, payload.InstanceID, nodeID, value.ParameterID, value.Value)
	return &proto.ParamValue{
		InstanceID:  payload.InstanceID,
		Index:       value.Index,
		ParameterID: value.ParameterID,
		Value:       value.Value,
		Display:     value.Display,
	}, nil
}

func (s *Server) lookupOwnedSession(node Node, sessionID string) (*sessionState, *proto.Error) {
	if node.Role != proto.RoleCtl {
		return nil, sessionProtoError(proto.ErrorCodePermissionDenied, "only control clients may operate sessions")
	}
	if strings.TrimSpace(sessionID) == "" {
		return nil, sessionProtoError(proto.ErrorCodeUnknownSession, "session ID is required")
	}
	s.sessionMu.Lock()
	sess := s.sessions[sessionID]
	if sess == nil {
		s.sessionMu.Unlock()
		return nil, sessionProtoError(proto.ErrorCodeUnknownSession, "unknown session %q", sessionID)
	}
	owner := sess.ownerNodeID
	s.sessionMu.Unlock()
	if owner != node.ID {
		return nil, sessionProtoError(proto.ErrorCodePermissionDenied, "session %q belongs to another control client", sessionID)
	}
	return sess, nil
}

func (s *Server) selectAgentNodeForPlugin(payload *proto.InstanceCreate) (Node, proto.PluginSelection, *proto.Error) {
	if payload.Target != nil && payload.Target.Environment != nil {
		return Node{}, proto.PluginSelection{}, sessionProtoError(proto.ErrorCodeEnvironmentUnavailable, "execution environments are not supported in the PoC")
	}
	nodes := s.liveAgentNodes()
	if payload.Target != nil && strings.TrimSpace(payload.Target.NodeID) != "" {
		want := payload.Target.NodeID
		var target *Node
		for i := range nodes {
			if nodes[i].ID == want {
				target = &nodes[i]
				break
			}
		}
		if target == nil {
			for i := range nodes {
				if nodes[i].Name == want {
					target = &nodes[i]
					break
				}
			}
		}
		if target == nil {
			return Node{}, proto.PluginSelection{}, sessionProtoError(proto.ErrorCodeNodeUnavailable, "agent %q is not available", want)
		}
		resolved, perr := resolveCatalogSelection(target.Catalog, payload.Plugin, target.ID)
		if perr != nil {
			return Node{}, proto.PluginSelection{}, perr
		}
		return *target, resolved, nil
	}
	if len(nodes) == 0 {
		return Node{}, proto.PluginSelection{}, sessionProtoError(proto.ErrorCodeNodeUnavailable, "no agent is available")
	}
	var lastNotFound *proto.Error
	for i := range nodes {
		resolved, perr := resolveCatalogSelection(nodes[i].Catalog, payload.Plugin, nodes[i].ID)
		if perr == nil {
			return nodes[i], resolved, nil
		}
		if perr.Code != proto.ErrorCodePluginNotFound {
			return Node{}, proto.PluginSelection{}, perr
		}
		lastNotFound = perr
	}
	if lastNotFound != nil {
		return Node{}, proto.PluginSelection{}, lastNotFound
	}
	return Node{}, proto.PluginSelection{}, sessionProtoError(proto.ErrorCodePluginNotFound,
		"plugin %s %q is not in any agent catalog", payload.Plugin.Format, firstPluginRef(payload.Plugin))
}

func resolveCatalogSelection(catalog []proto.CatalogEntry, selection proto.PluginSelection, nodeLabel string) (proto.PluginSelection, *proto.Error) {
	if selection.Format == proto.FormatVST2 && selection.ID != "" {
		return proto.PluginSelection{}, sessionProtoError(proto.ErrorCodeInvalidMessage, "plugin.id is not allowed for vst2")
	}
	if selection.Path == "" && selection.ID == "" {
		return proto.PluginSelection{}, sessionProtoError(proto.ErrorCodeInvalidMessage, "plugin requires id or path")
	}
	var matches []proto.CatalogEntry
	for _, entry := range catalog {
		if selection.Format != "" && entry.Format != selection.Format {
			continue
		}
		if selection.Path != "" && entry.Path != selection.Path {
			continue
		}
		if selection.ID != "" {
			if selection.Path == "" {
				if entry.ID == "" || entry.ID != selection.ID {
					continue
				}
			} else if entry.ID != "" && entry.ID != selection.ID {
				continue
			}
		}
		matches = append(matches, entry)
	}
	if len(matches) == 0 {
		if selection.Path == "" && selection.ID != "" {
			return proto.PluginSelection{}, sessionProtoError(proto.ErrorCodePluginNotFound,
				"plugin %s is not in agent %q catalog; specify path together with id",
				catalogSelectionLabel(selection), nodeLabel)
		}
		if nodeLabel != "" {
			return proto.PluginSelection{}, sessionProtoError(proto.ErrorCodePluginNotFound,
				"plugin %s is not in agent %q catalog", catalogSelectionLabel(selection), nodeLabel)
		}
		return proto.PluginSelection{}, sessionProtoError(proto.ErrorCodePluginNotFound,
			"plugin %s is not in any agent catalog", catalogSelectionLabel(selection))
	}
	if len(matches) > 1 {
		return proto.PluginSelection{}, sessionProtoError(proto.ErrorCodeInvalidMessage,
			"plugin selection %s is ambiguous: %d catalog entries match; specify format, path, and id",
			catalogSelectionLabel(selection), len(matches))
	}
	entry := matches[0]
	if entry.Format == proto.FormatVST2 && selection.ID != "" {
		return proto.PluginSelection{}, sessionProtoError(proto.ErrorCodeInvalidMessage, "plugin.id is not allowed for vst2")
	}
	resolved := selection
	resolved.Format = entry.Format
	resolved.Path = entry.Path
	if entry.Format == proto.FormatVST2 {
		resolved.ID = ""
	} else if selection.ID != "" {
		resolved.ID = selection.ID
	} else {
		resolved.ID = entry.ID
	}
	return resolved, nil
}

func catalogSelectionLabel(selection proto.PluginSelection) string {
	ref := firstPluginRef(selection)
	if selection.Format == "" {
		return fmt.Sprintf("%q", ref)
	}
	return fmt.Sprintf("%s %q", selection.Format, ref)
}

func (s *Server) liveAgentNodes() []Node {
	s.mu.Lock()
	defer s.mu.Unlock()
	states := make([]*nodeState, 0, len(s.nodes))
	for _, st := range s.nodes {
		if st.role != proto.RoleAgent {
			continue
		}
		select {
		case <-st.conn.Done():
			continue
		default:
		}
		states = append(states, st)
	}
	sort.Slice(states, func(i, j int) bool { return states[i].seq < states[j].seq })
	out := make([]Node, 0, len(states))
	for _, st := range states {
		out = append(out, st.snapshotLocked())
	}
	return out
}

func firstPluginRef(selection proto.PluginSelection) string {
	if selection.Path != "" {
		return selection.Path
	}
	return selection.ID
}

func (s *Server) markSessionFailed(sess *sessionState) {
	if sess == nil {
		return
	}
	now := time.Now()
	changed := false
	s.sessionMu.Lock()
	if sess.state != proto.SessionStopped {
		sess.state = proto.SessionFailed
		sess.updatedAt = now
		for _, inst := range sess.instances {
			if inst.state != proto.InstanceStopped {
				inst.state = proto.InstanceFailed
				inst.updatedAt = now
			}
		}
		changed = true
	}
	s.sessionMu.Unlock()
	if changed {
		s.logWarnf("session %s marked failed", sess.id)
	}
}

func (s *Server) closeSessionSerialized(sess *sessionState, reason string) *proto.Error {
	s.logDebugf("closing session %s: reason=%q", sess.id, reason)
	s.sessionMu.Lock()
	nodeIDs := make([]string, 0, len(sess.nodes))
	for id := range sess.nodes {
		nodeIDs = append(nodeIDs, id)
	}
	sort.Strings(nodeIDs)
	s.sessionMu.Unlock()

	if perr := s.closeSessionConnections(sess.id, reason); perr != nil {
		s.markSessionFailed(sess)
		return perr
	}
	var firstErr *proto.Error
	for _, nodeID := range nodeIDs {
		reqCtx, cancel := s.nodeContext(s.opts.RequestTimeout)
		msg, err := s.Request(reqCtx, nodeID, proto.TypeSessionClose, sess.id, &proto.SessionClose{Reason: reason})
		cancel()
		if err == nil {
			closed, ok := msg.Result.(*proto.SessionClosed)
			if !ok || closed == nil {
				if firstErr == nil {
					firstErr = sessionProtoError(proto.ErrorCodeInvalidMessage, "session.close returned an unexpected result")
				}
				continue
			}
			if closed.SessionID != "" && closed.SessionID != sess.id {
				if firstErr == nil {
					firstErr = sessionProtoError(proto.ErrorCodeInvalidMessage,
						"session.close returned sessionId %q for %q", closed.SessionID, sess.id)
				}
				continue
			}
			if closed.State != "" && closed.State != proto.SessionStopped {
				if firstErr == nil {
					firstErr = sessionProtoError(proto.ErrorCodeInvalidMessage,
						"session.close returned state %q, want %q", closed.State, proto.SessionStopped)
				}
				continue
			}
			continue
		}
		if isNodeGoneError(err) {
			continue
		}
		if perr := s.mapNodeError(err, "session.close"); firstErr == nil {
			firstErr = perr
		}
	}
	now := time.Now()
	s.sessionMu.Lock()
	if firstErr != nil {
		if sess.state != proto.SessionStopped {
			sess.state = proto.SessionFailed
			sess.updatedAt = now
			for _, inst := range sess.instances {
				if inst.state != proto.InstanceStopped {
					inst.state = proto.InstanceFailed
					inst.updatedAt = now
				}
			}
		}
		s.sessionMu.Unlock()
		return firstErr
	}
	for _, inst := range sess.instances {
		if inst.state != proto.InstanceStopped {
			inst.state = proto.InstanceStopped
			inst.updatedAt = now
		}
	}
	sess.state = proto.SessionStopped
	sess.updatedAt = now
	s.sessionMu.Unlock()
	return nil
}

func (s *Server) cleanupAmbiguousInstanceCreate(nodeID, sessionID string) {
	s.logDebugf("cleaning up ambiguous instance.create: node=%s session=%s", nodeID, sessionID)
	reqCtx, cancel := s.nodeContext(s.opts.CleanupTimeout)
	_, err := s.Request(reqCtx, nodeID, proto.TypeSessionClose, sessionID, &proto.SessionClose{Reason: "instance.create result unknown"})
	cancel()
	if err != nil && !isNodeGoneError(err) {
		s.logWarnf("cleanup after ambiguous instance.create failed: node=%s session=%s: %v", nodeID, sessionID, err)
		s.trackSessionNode(sessionID, nodeID)
	}
}

func (s *Server) trackSessionNode(sessionID, nodeID string) {
	now := time.Now()
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	sess := s.sessions[sessionID]
	if sess == nil || sess.state == proto.SessionStopped {
		return
	}
	sess.nodes[nodeID] = struct{}{}
	sess.updatedAt = now
}

func (s *Server) nodeContext(timeout time.Duration) (context.Context, context.CancelFunc) {
	s.mu.Lock()
	base := s.ctx
	s.mu.Unlock()
	if base == nil {
		base = context.Background()
	}
	if timeout <= 0 {
		timeout = DefaultRequestTimeout
	}
	return context.WithTimeout(base, timeout)
}

func (s *Server) mapNodeError(err error, action string) *proto.Error {
	if err == nil {
		return nil
	}
	if perr, ok := proto.AsError(err); ok && perr != nil {
		return perr
	}
	if errors.Is(err, transport.ErrTimeout) || errors.Is(err, context.DeadlineExceeded) {
		return sessionProtoError(proto.ErrorCodeTimeout, "%s: %v", action, err)
	}
	return sessionProtoError(proto.ErrorCodeNodeUnavailable, "%s: %v", action, err)
}

func isNodeGoneError(err error) bool {
	return errors.Is(err, ErrUnknownNode) ||
		errors.Is(err, ErrNodeDisconnected) ||
		errors.Is(err, transport.ErrDisconnected) ||
		errors.Is(err, context.Canceled)
}

func (s *Server) setInstanceState(sessionID, instanceID string, state proto.InstanceState) {
	now := time.Now()
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	sess := s.sessions[sessionID]
	if sess == nil {
		return
	}
	inst := sess.instances[instanceID]
	if inst == nil {
		return
	}
	inst.state = state
	inst.updatedAt = now
	sess.updatedAt = now
}

func (s *Server) handleNodeRemoved(st *nodeState) {
	if st == nil {
		return
	}
	s.logDebugf("removing node resources: id=%s role=%s", st.id, st.role)
	switch st.role {
	case proto.RoleCtl:
		s.closeSessionsForOwner(st.id, "control client disconnected")
	case proto.RoleAgent:
		s.handleAgentNodeRemoved(st.id)
	}
}

func (s *Server) closeSessionsForOwner(ownerNodeID, reason string) {
	var sessions []*sessionState
	s.sessionMu.Lock()
	for _, sess := range s.sessions {
		if sess.ownerNodeID == ownerNodeID && sess.state != proto.SessionStopped {
			sessions = append(sessions, sess)
		}
	}
	s.sessionMu.Unlock()
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].seq < sessions[j].seq })
	for _, sess := range sessions {
		sess.opMu.Lock()
		s.sessionMu.Lock()
		state := sess.state
		s.sessionMu.Unlock()
		if state != proto.SessionStopped {
			s.logInfof("closing session %s after owner %s disconnected", sess.id, ownerNodeID)
			if err := s.closeSessionSerialized(sess, reason); err != nil {
				s.logWarnf("failed to close session %s after owner %s disconnected: %v", sess.id, ownerNodeID, err)
			}
		}
		sess.opMu.Unlock()
	}
}

type lostEventNotice struct {
	ownerNodeID string
	sessionID   string
	instanceID  string
	message     string
}

type lostStreamNotice struct {
	ownerNodeID       string
	sessionID         string
	streamID          uint64
	sourceNodeID      string
	destinationNodeID string
	message           string
}

func (s *Server) handleAgentNodeRemoved(agentNodeID string) {
	now := time.Now()
	var notices []lostEventNotice
	var streamNotices []lostStreamNotice
	s.sessionMu.Lock()
	for _, sess := range s.sessions {
		delete(sess.nodes, agentNodeID)
		for _, inst := range sess.instances {
			if inst.nodeID != agentNodeID || inst.state == proto.InstanceStopped || inst.state == proto.InstanceFailed {
				continue
			}
			inst.state = proto.InstanceFailed
			inst.updatedAt = now
			sess.updatedAt = now
			if sess.state != proto.SessionStopped && sess.state != proto.SessionFailed {
				sess.state = proto.SessionFailed
				sess.updatedAt = now
			}
			notices = append(notices, lostEventNotice{
				ownerNodeID: sess.ownerNodeID,
				sessionID:   sess.id,
				instanceID:  inst.id,
				message:     fmt.Sprintf("agent %q disconnected", agentNodeID),
			})
		}
	}
	for _, conn := range s.connections {
		if conn.sourceNodeID != agentNodeID && conn.destinationNodeID != agentNodeID {
			continue
		}
		if conn.state == proto.StreamStopped || conn.state == proto.StreamFailed {
			continue
		}
		conn.state = proto.StreamFailed
		conn.lastErr = &proto.Error{
			Code:    proto.ErrorCodeNodeUnavailable,
			Message: fmt.Sprintf("agent %q disconnected", agentNodeID),
		}
		conn.updatedAt = now
		var ownerNodeID string
		if sess := s.sessions[conn.sessionID]; sess != nil {
			ownerNodeID = sess.ownerNodeID
			if sess.state != proto.SessionStopped && sess.state != proto.SessionFailed {
				sess.state = proto.SessionFailed
				sess.updatedAt = now
			}
		}
		streamNotices = append(streamNotices, lostStreamNotice{
			ownerNodeID:       ownerNodeID,
			sessionID:         conn.sessionID,
			streamID:          conn.streamID,
			sourceNodeID:      conn.sourceNodeID,
			destinationNodeID: conn.destinationNodeID,
			message:           fmt.Sprintf("agent %q disconnected", agentNodeID),
		})
	}
	s.sessionMu.Unlock()
	if len(notices) > 0 || len(streamNotices) > 0 {
		s.logWarnf("agent node %s disconnected: %d instances lost, %d streams failed",
			agentNodeID, len(notices), len(streamNotices))
	}
	for _, notice := range notices {
		s.logWarnf("instance lost: session=%s instance=%s node=%s message=%s",
			notice.sessionID, notice.instanceID, agentNodeID, notice.message)
	}
	for _, notice := range streamNotices {
		s.forwardEventToNode(notice.ownerNodeID, proto.TypeEventStreamState, notice.sessionID, &proto.EventStreamState{
			StreamID: notice.streamID,
			State:    proto.StreamFailed,
			Error: &proto.Error{
				Code:    proto.ErrorCodeNodeUnavailable,
				Message: notice.message,
			},
		})
		if notice.sourceNodeID != agentNodeID && notice.sourceNodeID != "" {
			s.bestEffortStreamClose(notice.sourceNodeID, notice.sessionID, notice.streamID, "agent node disconnected")
		}
		if notice.destinationNodeID != agentNodeID && notice.destinationNodeID != notice.sourceNodeID && notice.destinationNodeID != "" {
			s.bestEffortStreamClose(notice.destinationNodeID, notice.sessionID, notice.streamID, "agent node disconnected")
		}
	}
	for _, notice := range notices {
		s.forwardEventToNode(notice.ownerNodeID, proto.TypeEventInstanceLost, notice.sessionID, &proto.EventInstanceLost{
			InstanceID: notice.instanceID,
			Code:       proto.ErrorCodeNodeUnavailable,
			Message:    notice.message,
		})
	}
}

func (s *Server) handleNodeEvent(nodeID string, msg *proto.Message) {
	if msg == nil {
		return
	}
	switch msg.Type {
	case proto.TypeEventInstanceLost:
		payload, ok := msg.Payload.(*proto.EventInstanceLost)
		if !ok || payload == nil {
			return
		}
		forward := *payload
		now := time.Now()
		var ownerNodeID string
		var shouldForward bool
		var lostInstanceID string
		var streamNotices []lostStreamNotice
		s.sessionMu.Lock()
		sess := s.sessions[msg.SessionID]
		if sess != nil {
			ownerNodeID = sess.ownerNodeID
			var matched *instanceState
			for _, inst := range sess.instances {
				if inst.nodeID == nodeID && inst.nodeInstanceID == payload.InstanceID {
					matched = inst
					break
				}
			}
			if matched != nil && matched.state != proto.InstanceStopped {
				forward.InstanceID = matched.id
				matched.state = proto.InstanceFailed
				matched.updatedAt = now
				sess.updatedAt = now
				if sess.state == proto.SessionConfiguring || sess.state == proto.SessionRunning {
					sess.state = proto.SessionFailed
					sess.updatedAt = now
				}
				for _, conn := range s.connections {
					if conn.sessionID != sess.id {
						continue
					}
					if !((conn.sourceNodeID == nodeID && conn.sourceInstanceID == matched.id) ||
						(conn.destinationNodeID == nodeID && conn.destinationInstance == matched.id)) {
						continue
					}
					if conn.state == proto.StreamStopped {
						continue
					}
					conn.state = proto.StreamFailed
					errCode := forward.Code
					if errCode == "" {
						errCode = proto.ErrorCodeNodeUnavailable
					}
					message := forward.Message
					if message == "" {
						message = "instance lost"
					}
					conn.lastErr = &proto.Error{Code: errCode, Message: message}
					conn.updatedAt = now
					streamNotices = append(streamNotices, lostStreamNotice{
						ownerNodeID:       ownerNodeID,
						sessionID:         sess.id,
						streamID:          conn.streamID,
						sourceNodeID:      conn.sourceNodeID,
						destinationNodeID: conn.destinationNodeID,
						message:           message,
					})
				}
				shouldForward = true
				lostInstanceID = matched.id
			}
		}
		s.sessionMu.Unlock()
		if shouldForward {
			s.logWarnf("instance lost event: session=%s instance=%s node=%s code=%s message=%s",
				msg.SessionID, lostInstanceID, nodeID, forward.Code, forward.Message)
			s.forwardEventToNode(ownerNodeID, msg.Type, msg.SessionID, &forward)
		} else {
			s.logDebugf("ignoring instance lost event for unknown instance: session=%s instance=%s node=%s",
				msg.SessionID, payload.InstanceID, nodeID)
		}
		for _, notice := range streamNotices {
			if notice.sourceNodeID != "" {
				s.bestEffortStreamClose(notice.sourceNodeID, notice.sessionID, notice.streamID, "instance lost")
			}
			if notice.destinationNodeID != notice.sourceNodeID && notice.destinationNodeID != "" {
				s.bestEffortStreamClose(notice.destinationNodeID, notice.sessionID, notice.streamID, "instance lost")
			}
		}
	case proto.TypeEventParamChanged:
		payload, ok := msg.Payload.(*proto.EventParamChanged)
		if !ok || payload == nil {
			return
		}
		var ownerNodeID string
		var sessionID string
		var mappedInstanceID string
		s.sessionMu.Lock()
		sess := s.sessions[msg.SessionID]
		if sess != nil {
			ownerNodeID = sess.ownerNodeID
			sessionID = sess.id
			if sess.state != proto.SessionStopped && sess.state != proto.SessionFailed {
				for _, inst := range sess.instances {
					if inst.nodeID != nodeID || inst.nodeInstanceID != payload.InstanceID {
						continue
					}
					if inst.state == proto.InstanceStopped || inst.state == proto.InstanceFailed {
						continue
					}
					mappedInstanceID = inst.id
					break
				}
			}
		}
		s.sessionMu.Unlock()
		if mappedInstanceID == "" || strings.TrimSpace(ownerNodeID) == "" {
			s.logDebugf("ignoring parameter change for unknown instance: session=%s instance=%s node=%s",
				msg.SessionID, payload.InstanceID, nodeID)
			return
		}
		forward := &proto.EventParamChanged{
			InstanceID:  mappedInstanceID,
			ParameterID: payload.ParameterID,
			Value:       payload.Value,
			Display:     payload.Display,
		}
		if payload.Index != nil {
			index := *payload.Index
			forward.Index = &index
		}
		s.logDebugf("parameter changed event: session=%s instance=%s parameter=%s value=%v",
			sessionID, mappedInstanceID, forward.ParameterID, forward.Value)
		s.forwardEventToNode(ownerNodeID, msg.Type, sessionID, forward)
	case proto.TypeEventStreamState:
		payload, ok := msg.Payload.(*proto.EventStreamState)
		if !ok || payload == nil {
			return
		}
		forward := *payload
		if payload.Error != nil {
			errCopy := *payload.Error
			forward.Error = &errCopy
		}
		now := time.Now()
		var ownerNodeID string
		var hasSession bool
		var connectionMatched bool
		s.sessionMu.Lock()
		sess := s.sessions[msg.SessionID]
		if sess != nil {
			hasSession = true
			ownerNodeID = sess.ownerNodeID
			if conn := s.connectionByStreamLocked(msg.SessionID, payload.StreamID); conn != nil {
				if nodeID != "" && (nodeID == conn.sourceNodeID || nodeID == conn.destinationNodeID) {
					s.markConnectionStreamStateLocked(conn, payload.State, payload.Error, now)
					connectionMatched = true
				}
			}
			if payload.State == proto.StreamStarted && (sess.state == proto.SessionConfiguring || sess.state == proto.SessionRunning) {
				if sess.state == proto.SessionConfiguring {
					sess.state = proto.SessionRunning
					sess.updatedAt = now
				}
				for _, inst := range sess.instances {
					if inst.nodeID == nodeID && inst.state == proto.InstanceCreated {
						inst.state = proto.InstanceStarted
						inst.updatedAt = now
						sess.updatedAt = now
					}
				}
			}
			if connectionMatched && payload.State == proto.StreamFailed && (sess.state == proto.SessionConfiguring || sess.state == proto.SessionRunning) {
				sess.state = proto.SessionFailed
				sess.updatedAt = now
			}
		}
		s.sessionMu.Unlock()
		switch {
		case connectionMatched && payload.State == proto.StreamFailed:
			s.logWarnf("stream failed: session=%s stream=%d node=%s error=%v", msg.SessionID, payload.StreamID, nodeID, payload.Error)
		case connectionMatched && payload.State == proto.StreamStarted:
			s.logInfof("stream started: session=%s stream=%d node=%s", msg.SessionID, payload.StreamID, nodeID)
		case connectionMatched:
			s.logDebugf("stream state changed: session=%s stream=%d node=%s state=%s", msg.SessionID, payload.StreamID, nodeID, payload.State)
		default:
			s.logDebugf("stream state event without matching connection: session=%s stream=%d node=%s state=%s",
				msg.SessionID, payload.StreamID, nodeID, payload.State)
		}
		if hasSession {
			s.forwardEventToNode(ownerNodeID, msg.Type, msg.SessionID, &forward)
		}
	default:
		var ownerNodeID string
		var hasSession bool
		s.sessionMu.Lock()
		if sess := s.sessions[msg.SessionID]; sess != nil {
			hasSession = true
			ownerNodeID = sess.ownerNodeID
		}
		s.sessionMu.Unlock()
		if hasSession {
			s.forwardEventToNode(ownerNodeID, msg.Type, msg.SessionID, msg.Payload)
		}
	}
}

func (s *Server) forwardEventToNode(nodeID string, typ proto.MessageType, sessionID string, payload any) {
	if strings.TrimSpace(nodeID) == "" {
		return
	}
	ctx, cancel := s.nodeContext(s.opts.RequestTimeout)
	err := s.SendEvent(ctx, nodeID, typ, sessionID, payload)
	cancel()
	if err != nil {
		s.logWarnf("failed to forward event %s to node %s (session=%s): %v", typ, nodeID, sessionID, err)
	}
}

func cloneEnvironment(env *proto.Environment) *proto.Environment {
	if env == nil {
		return nil
	}
	cloned := *env
	return &cloned
}

func sessionProtoError(code proto.ErrorCode, format string, args ...any) *proto.Error {
	return &proto.Error{Code: code, Message: fmt.Sprintf(format, args...)}
}
