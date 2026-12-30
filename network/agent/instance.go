package agent

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/pluginhost"
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

// managedStream is one active local stream tracked by the agent. Each instance
// may have at most one audio and one MIDI stream open at the same time.
type managedStream struct {
	media proto.MediaType
	state proto.StreamState
}

// managedInstance is one pluginHost process and its single plugin instance. All
// fields except proc are protected by Supervisor.stateMu.
type managedInstance struct {
	id              string
	sessionID       string
	proc            *pluginhost.Process
	endpoint        *proto.UDPEndpoint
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
	streams         map[uint64]managedStream
	stopping        bool
}

type lostNotice struct {
	conn       *transport.Conn
	sessionID  string
	instanceID string
	streams    []uint64
	code       proto.ErrorCode
	message    string
}

func (s *Supervisor) handleRequest(ctx context.Context, req *proto.Message) (any, *proto.Error) {
	s.logDebugf("request received: type=%s session=%q", req.Type, req.SessionID)
	var result any
	var perr *proto.Error
	switch req.Type {
	case proto.TypeInstanceCreate:
		result, perr = s.handleInstanceCreate(ctx, req)
	case proto.TypeInstanceDestroy:
		result, perr = s.handleInstanceDestroy(req)
	case proto.TypeStreamOpen:
		result, perr = s.handleStreamOpen(ctx, req)
	case proto.TypeStreamStart:
		result, perr = s.handleStreamStart(ctx, req)
	case proto.TypeStreamClose:
		result, perr = s.handleStreamClose(ctx, req)
	case proto.TypeParamList:
		result, perr = s.handleParamList(ctx, req)
	case proto.TypeParamGet:
		result, perr = s.handleParamGet(ctx, req)
	case proto.TypeParamSet:
		result, perr = s.handleParamSet(ctx, req)
	case proto.TypeSessionClose:
		result, perr = s.handleSessionClose(req)
	default:
		if s.opts.Handler != nil {
			result, perr = s.opts.Handler(ctx, req)
		} else {
			perr = &proto.Error{
				Code:    proto.ErrorCodeUnsupportedMessage,
				Message: fmt.Sprintf("unsupported message type %q", req.Type),
			}
		}
	}
	if perr != nil {
		s.logWarnf("request %s failed: session=%q code=%s message=%s",
			req.Type, req.SessionID, perr.Code, perr.Message)
	} else {
		s.logDebugf("request %s completed: session=%q", req.Type, req.SessionID)
	}
	return result, perr
}

func (s *Supervisor) handleInstanceCreate(ctx context.Context, req *proto.Message) (any, *proto.Error) {
	payload, ok := req.Payload.(*proto.InstanceCreate)
	if !ok || payload == nil {
		return nil, invalidError("instance.create payload is required")
	}
	entry, perr := s.selectAllowedPlugin(payload)
	if perr != nil {
		return nil, perr
	}
	s.logDebugf("instance.create: session=%s plugin=%s name=%q path=%q id=%q",
		req.SessionID, entry.Format, entry.Name, entry.Path, entry.ID)

	s.stateMu.Lock()
	if s.closing || !s.registered || s.ctx.Err() != nil {
		s.stateMu.Unlock()
		return nil, &proto.Error{Code: proto.ErrorCodeNodeUnavailable, Message: "agent supervisor is not available"}
	}
	if s.instance != nil {
		s.stateMu.Unlock()
		return nil, &proto.Error{
			Code:    proto.ErrorCodeConnectionConflict,
			Message: "agent supervisor already has an active instance",
		}
	}
	if perr := s.validateInstanceRequest(payload); perr != nil {
		s.stateMu.Unlock()
		return nil, perr
	}

	proc, err := s.startPluginHostLocked(ctx, entry, payload)
	if err != nil {
		s.stateMu.Unlock()
		if isTimeoutError(err) {
			return nil, &proto.Error{Code: proto.ErrorCodeTimeout, Message: fmt.Sprintf("start pluginHost: %v", err)}
		}
		return nil, &proto.Error{Code: proto.ErrorCodePluginLoadFailed, Message: fmt.Sprintf("start pluginHost: %v", err)}
	}

	expectedRate := payload.SampleRate
	if expectedRate == 0 {
		expectedRate = s.cfg.Audio.SampleRate
	}
	expectedFrames := payload.FramesPerPacket
	if expectedFrames == 0 {
		expectedFrames = s.cfg.Audio.FramesPerPacket
	}
	createCtx, createCancel := context.WithTimeout(ctx, s.opts.InstanceCreateTimeout)
	localCreate := localInstanceCreate(payload, entry, expectedRate, expectedFrames)
	info, err := proc.CreateInstance(createCtx, localCreate)
	createCancel()
	if err != nil {
		fatal := isTimeoutError(err) || errors.Is(err, context.Canceled) || !isStructuredError(err)
		s.terminatePluginHostLocked(proc, !fatal)
		s.stateMu.Unlock()
		return nil, mapPluginHostError(err, "create instance", proto.ErrorCodePluginLoadFailed)
	}
	reportedFormat, perr := validatePluginHostInstanceInfo(info, entry.Format, expectedRate, expectedFrames)
	if perr != nil {
		s.logWarnf("instance.create rejected: session=%s plugin=%s path=%q: %s",
			req.SessionID, entry.Format, entry.Path, perr.Message)
		s.terminatePluginHostLocked(proc, true)
		s.stateMu.Unlock()
		return nil, perr
	}
	endpoint := protoEndpointFromPluginHost(info.UDPEndpoint)
	if endpoint == nil {
		endpoint = protoEndpointFromPluginHost(proc.UDPEndpoint())
	}
	if endpoint == nil {
		s.terminatePluginHostLocked(proc, true)
		s.stateMu.Unlock()
		return nil, &proto.Error{Code: proto.ErrorCodePluginLoadFailed, Message: "pluginHost did not report a UDP endpoint"}
	}

	ports := proto.AudioPorts{
		AudioIn:  info.Inputs,
		AudioOut: info.Outputs,
		MidiIn:   info.MidiIn,
		MidiOut:  info.MidiOut,
	}
	if perr := validateRequestedPorts(payload.Channels, ports); perr != nil {
		s.logWarnf("instance.create rejected: session=%s plugin=%s path=%q: %s",
			req.SessionID, entry.Format, entry.Path, perr.Message)
		s.terminatePluginHostLocked(proc, true)
		s.stateMu.Unlock()
		return nil, perr
	}

	s.nextInstanceID++
	instanceID := s.opts.InstanceIDPrefix + strconv.FormatUint(s.nextInstanceID, 10)
	nodeID := s.nodeID
	if nodeID == "" {
		nodeID = s.cfg.NodeID
	}
	instanceInfo := buildProtoInstanceInfo(instanceID, nodeID, reportedFormat, entry.ID, info, endpoint, ports)
	inst := &managedInstance{
		id:              instanceID,
		sessionID:       req.SessionID,
		proc:            proc,
		endpoint:        endpoint,
		ports:           ports,
		format:          instanceInfo.Format,
		name:            instanceInfo.Name,
		vendor:          instanceInfo.Vendor,
		pluginID:        instanceInfo.PluginID,
		latencySamples:  cloneIntPointer(instanceInfo.LatencySamples),
		tailSamples:     cloneIntPointer(instanceInfo.TailSamples),
		sampleFormats:   append([]string(nil), instanceInfo.SampleFormats...),
		sampleRate:      instanceInfo.SampleRate,
		framesPerPacket: instanceInfo.FramesPerPacket,
		streams:         make(map[uint64]managedStream),
	}
	s.instance = inst
	s.pluginHostWG.Add(1)
	go func() {
		defer s.pluginHostWG.Done()
		s.watchInstance(inst)
	}()
	s.stateMu.Unlock()
	s.logInfof("instance created: id=%s session=%s plugin=%s path=%q id=%q endpoint=%s:%d channels=%d/%d midi=%d/%d",
		inst.id, inst.sessionID, entry.Format, entry.Path, instanceInfo.PluginID, endpoint.Host, endpoint.Port,
		ports.AudioIn, ports.AudioOut, ports.MidiIn, ports.MidiOut)
	s.logDebugf("instance details: id=%s node=%s format=%s plugin-id=%q ports=%d/%d midi=%d/%d",
		inst.id, nodeID, reportedFormat, instanceInfo.PluginID, ports.AudioIn, ports.AudioOut, ports.MidiIn, ports.MidiOut)

	return instanceInfo, nil
}

func (s *Supervisor) handleInstanceDestroy(req *proto.Message) (any, *proto.Error) {
	payload, ok := req.Payload.(*proto.InstanceDestroy)
	if !ok || payload == nil {
		return nil, invalidError("instance.destroy payload is required")
	}
	s.stateMu.Lock()
	inst := s.instance
	if inst == nil || inst.id != payload.InstanceID {
		s.stateMu.Unlock()
		return nil, &proto.Error{
			Code:    proto.ErrorCodeUnknownInstance,
			Message: fmt.Sprintf("unknown instance %q", payload.InstanceID),
		}
	}
	if inst.sessionID != req.SessionID {
		s.stateMu.Unlock()
		return nil, &proto.Error{
			Code:    proto.ErrorCodeUnknownSession,
			Message: fmt.Sprintf("instance %q does not belong to session %q", payload.InstanceID, req.SessionID),
		}
	}
	perr := s.destroyInstanceLocked(inst)
	s.stateMu.Unlock()
	if perr != nil {
		return nil, perr
	}
	s.logInfof("instance destroyed: id=%s session=%s", payload.InstanceID, req.SessionID)
	return &proto.InstanceDestroyed{
		InstanceID: payload.InstanceID,
		State:      proto.InstanceStopped,
	}, nil
}

func (s *Supervisor) activeInstanceForParamLocked(sessionID, instanceID string) (*managedInstance, *proto.Error) {
	inst, perr := s.activeInstanceForSessionLocked(sessionID)
	if perr != nil {
		return nil, perr
	}
	if inst.id != instanceID {
		return nil, &proto.Error{
			Code:    proto.ErrorCodeUnknownInstance,
			Message: fmt.Sprintf("unknown instance %q", instanceID),
		}
	}
	return inst, nil
}

func (s *Supervisor) handleParamList(ctx context.Context, req *proto.Message) (any, *proto.Error) {
	payload, ok := req.Payload.(*proto.ParamList)
	if !ok || payload == nil {
		return nil, invalidError("param.list payload is required")
	}
	s.stateMu.Lock()
	inst, perr := s.activeInstanceForParamLocked(req.SessionID, payload.InstanceID)
	if perr != nil {
		s.stateMu.Unlock()
		return nil, perr
	}
	reqCtx, cancel := context.WithTimeout(ctx, s.opts.PluginHostRequestTimeout)
	result, err := inst.proc.ListParams(reqCtx)
	cancel()
	if err != nil {
		perr, notice := s.handlePluginHostFailureLocked(inst, "param.list", err)
		s.stateMu.Unlock()
		s.sendLostNotice(notice)
		return nil, perr
	}
	s.stateMu.Unlock()
	parameters := make([]proto.ParamInfo, 0, len(result.Parameters))
	for _, param := range result.Parameters {
		parameters = append(parameters, proto.ParamInfo{
			Index:        param.Index,
			ParameterID:  param.ParameterID,
			Name:         param.Name,
			ShortName:    param.ShortName,
			Module:       param.Module,
			Unit:         param.Unit,
			Value:        param.Value,
			Display:      param.Display,
			DefaultValue: param.DefaultValue,
			StepCount:    param.StepCount,
			Automatable:  param.Automatable,
			ReadOnly:     param.ReadOnly,
		})
	}
	s.logDebugf("parameter list: session=%s instance=%s count=%d",
		req.SessionID, payload.InstanceID, len(parameters))
	return &proto.ParamListResult{
		InstanceID: payload.InstanceID,
		Parameters: parameters,
	}, nil
}

func (s *Supervisor) handleParamGet(ctx context.Context, req *proto.Message) (any, *proto.Error) {
	payload, ok := req.Payload.(*proto.ParamGet)
	if !ok || payload == nil {
		return nil, invalidError("param.get payload is required")
	}
	s.stateMu.Lock()
	inst, perr := s.activeInstanceForParamLocked(req.SessionID, payload.InstanceID)
	if perr != nil {
		s.stateMu.Unlock()
		return nil, perr
	}
	reqCtx, cancel := context.WithTimeout(ctx, s.opts.PluginHostRequestTimeout)
	result, err := inst.proc.GetParam(reqCtx, &pluginhost.ParamGet{
		Index:       payload.Index,
		ParameterID: payload.ParameterID,
	})
	cancel()
	if err != nil {
		perr, notice := s.handlePluginHostFailureLocked(inst, "param.get", err)
		s.stateMu.Unlock()
		s.sendLostNotice(notice)
		return nil, perr
	}
	s.stateMu.Unlock()
	s.logDebugf("parameter get: session=%s instance=%s parameter=%s index=%d value=%v",
		req.SessionID, payload.InstanceID, result.ParameterID, result.Index, result.Value)
	return &proto.ParamValue{
		InstanceID:  payload.InstanceID,
		Index:       result.Index,
		ParameterID: result.ParameterID,
		Value:       result.Value,
		Display:     result.Display,
	}, nil
}

func (s *Supervisor) handleParamSet(ctx context.Context, req *proto.Message) (any, *proto.Error) {
	payload, ok := req.Payload.(*proto.ParamSet)
	if !ok || payload == nil {
		return nil, invalidError("param.set payload is required")
	}
	s.stateMu.Lock()
	inst, perr := s.activeInstanceForParamLocked(req.SessionID, payload.InstanceID)
	if perr != nil {
		s.stateMu.Unlock()
		return nil, perr
	}
	reqCtx, cancel := context.WithTimeout(ctx, s.opts.PluginHostRequestTimeout)
	result, err := inst.proc.SetParam(reqCtx, &pluginhost.ParamSet{
		Index:       payload.Index,
		ParameterID: payload.ParameterID,
		Value:       payload.Value,
	})
	cancel()
	if err != nil {
		perr, notice := s.handlePluginHostFailureLocked(inst, "param.set", err)
		s.stateMu.Unlock()
		s.sendLostNotice(notice)
		return nil, perr
	}
	s.stateMu.Unlock()
	s.logDebugf("parameter set: session=%s instance=%s parameter=%s index=%d value=%v",
		req.SessionID, payload.InstanceID, result.ParameterID, result.Index, result.Value)
	return &proto.ParamValue{
		InstanceID:  payload.InstanceID,
		Index:       result.Index,
		ParameterID: result.ParameterID,
		Value:       result.Value,
		Display:     result.Display,
	}, nil
}

func (s *Supervisor) handleSessionClose(req *proto.Message) (any, *proto.Error) {
	payload, ok := req.Payload.(*proto.SessionClose)
	if !ok || payload == nil {
		return nil, invalidError("session.close payload is required")
	}
	s.stateMu.Lock()
	inst := s.instance
	var perr *proto.Error
	var destroyedID string
	if inst != nil && inst.sessionID == req.SessionID {
		destroyedID = inst.id
		perr = s.destroyInstanceLocked(inst)
	}
	s.stateMu.Unlock()
	if perr != nil {
		return nil, perr
	}
	if destroyedID != "" {
		s.logInfof("session closed: session=%s instance=%s reason=%q", req.SessionID, destroyedID, payload.Reason)
	} else {
		s.logDebugf("session.close without active instance: session=%s reason=%q", req.SessionID, payload.Reason)
	}
	return &proto.SessionClosed{
		SessionID: req.SessionID,
		State:     proto.SessionStopped,
	}, nil
}

func (s *Supervisor) handleStreamOpen(ctx context.Context, req *proto.Message) (any, *proto.Error) {
	payload, ok := req.Payload.(*proto.StreamOpen)
	if !ok || payload == nil {
		return nil, invalidError("stream.open payload is required")
	}
	media := payload.Media
	if media == "" {
		media = proto.MediaAudio
	}
	s.stateMu.Lock()
	inst, perr := s.activeInstanceForSessionLocked(req.SessionID)
	if perr != nil {
		s.stateMu.Unlock()
		return nil, perr
	}
	if existing, exists := inst.streams[payload.StreamID]; exists {
		s.stateMu.Unlock()
		return nil, &proto.Error{
			Code:    proto.ErrorCodeConnectionConflict,
			Message: fmt.Sprintf("stream %d is already open (%s)", payload.StreamID, existing.state),
		}
	}
	for streamID, existing := range inst.streams {
		if existing.media == media {
			s.stateMu.Unlock()
			return nil, &proto.Error{
				Code:    proto.ErrorCodeConnectionConflict,
				Message: fmt.Sprintf("pluginHost already has an open %s stream %d", media, streamID),
			}
		}
	}
	if media == proto.MediaMIDI && inst.ports.MidiIn == 0 && inst.ports.MidiOut == 0 {
		s.stateMu.Unlock()
		return nil, &proto.Error{
			Code:    proto.ErrorCodePortNotFound,
			Message: "plugin has no MIDI ports",
		}
	}
	if payload.SampleRate != inst.sampleRate {
		s.stateMu.Unlock()
		return nil, &proto.Error{
			Code: proto.ErrorCodeSampleRateMismatch,
			Message: fmt.Sprintf("stream.open sample rate %d does not match instance %d",
				payload.SampleRate, inst.sampleRate),
		}
	}
	openPayload := &pluginhost.StreamOpen{
		StreamID:        payload.StreamID,
		Media:           string(media),
		Channels:        payload.Channels,
		SampleRate:      payload.SampleRate,
		FramesPerPacket: payload.FramesPerPacket,
		SendEndpoint:    pluginHostEndpoint(payload.SendEndpoint),
		ReceiveEndpoint: pluginHostEndpoint(payload.ReceiveEndpoint),
	}
	openedIn, openedOut := 0, 0
	if media == proto.MediaAudio {
		audioIn, audioOut, perr := validateStreamOpenChannels(payload, inst.ports)
		if perr != nil {
			s.stateMu.Unlock()
			return nil, perr
		}
		openPayload.AudioIn = &audioIn
		openPayload.AudioOut = &audioOut
		openedIn, openedOut = int(audioIn), int(audioOut)
		if audioIn == audioOut {
			openPayload.Channels = audioIn
		} else {
			openPayload.Channels = 0
		}
	} else {
		openPayload.Channels = 0
	}
	s.logDebugf("opening stream: session=%s stream=%d media=%s channels=%d/%d sample-rate=%d frames=%d",
		req.SessionID, payload.StreamID, media, openedIn, openedOut, payload.SampleRate, payload.FramesPerPacket)
	reqCtx, cancel := context.WithTimeout(ctx, s.opts.PluginHostRequestTimeout)
	result, err := inst.proc.StreamOpen(reqCtx, openPayload)
	cancel()
	if err != nil {
		perr, notice := s.handlePluginHostFailureLocked(inst, "stream.open", err)
		s.stateMu.Unlock()
		s.sendLostNotice(notice)
		return nil, perr
	}
	if result.StreamID != payload.StreamID {
		perr, notice := s.handlePluginHostFailureLocked(inst, "stream.open",
			fmt.Errorf("%w: stream.open returned streamId %d for request %d", pluginhost.ErrProtocol, result.StreamID, payload.StreamID))
		s.stateMu.Unlock()
		s.sendLostNotice(notice)
		return nil, perr
	}
	inst.streams[result.StreamID] = managedStream{media: media, state: proto.StreamCreated}
	s.stateMu.Unlock()
	s.logInfof("stream opened: session=%s stream=%d media=%s sample-rate=%d frames=%d",
		req.SessionID, result.StreamID, media, payload.SampleRate, payload.FramesPerPacket)
	return &proto.StreamOpenResult{
		StreamID: result.StreamID,
		State:    proto.StreamCreated,
	}, nil
}

func (s *Supervisor) handleStreamStart(ctx context.Context, req *proto.Message) (any, *proto.Error) {
	payload, ok := req.Payload.(*proto.StreamStart)
	if !ok || payload == nil {
		return nil, invalidError("stream.start payload is required")
	}
	s.stateMu.Lock()
	inst, perr := s.activeInstanceForSessionLocked(req.SessionID)
	if perr != nil {
		s.stateMu.Unlock()
		return nil, perr
	}
	stream, exists := inst.streams[payload.StreamID]
	if !exists {
		s.stateMu.Unlock()
		return nil, invalidError("stream %d is not open", payload.StreamID)
	}
	if stream.state != proto.StreamCreated {
		s.stateMu.Unlock()
		return nil, invalidError("stream %d is already started", payload.StreamID)
	}
	s.logDebugf("starting stream: session=%s stream=%d", req.SessionID, payload.StreamID)
	reqCtx, cancel := context.WithTimeout(ctx, s.opts.PluginHostRequestTimeout)
	result, err := inst.proc.StreamStart(reqCtx, payload.StreamID)
	cancel()
	if err != nil {
		perr, notice := s.handlePluginHostFailureLocked(inst, "stream.start", err)
		s.stateMu.Unlock()
		s.sendLostNotice(notice)
		return nil, perr
	}
	if result.StreamID != payload.StreamID {
		perr, notice := s.handlePluginHostFailureLocked(inst, "stream.start",
			fmt.Errorf("%w: stream.start returned streamId %d for request %d", pluginhost.ErrProtocol, result.StreamID, payload.StreamID))
		s.stateMu.Unlock()
		s.sendLostNotice(notice)
		return nil, perr
	}
	inst.streams[result.StreamID] = managedStream{media: stream.media, state: proto.StreamStarted}
	s.stateMu.Unlock()
	s.logInfof("stream started: session=%s stream=%d", req.SessionID, result.StreamID)
	return &proto.StreamStartResult{
		StreamID:       result.StreamID,
		State:          proto.StreamStarted,
		StartSamplePos: result.StartSamplePos,
	}, nil
}

func (s *Supervisor) handleStreamClose(ctx context.Context, req *proto.Message) (any, *proto.Error) {
	payload, ok := req.Payload.(*proto.StreamClose)
	if !ok || payload == nil {
		return nil, invalidError("stream.close payload is required")
	}
	s.stateMu.Lock()
	inst, perr := s.activeInstanceForSessionLocked(req.SessionID)
	if perr != nil {
		s.stateMu.Unlock()
		return nil, perr
	}
	if _, exists := inst.streams[payload.StreamID]; !exists {
		s.stateMu.Unlock()
		return nil, invalidError("stream %d is not open", payload.StreamID)
	}
	s.logDebugf("closing stream: session=%s stream=%d reason=%q", req.SessionID, payload.StreamID, payload.Reason)
	reqCtx, cancel := context.WithTimeout(ctx, s.opts.PluginHostRequestTimeout)
	result, err := inst.proc.StreamClose(reqCtx, payload.StreamID)
	cancel()
	if err != nil {
		if perr, ok := proto.AsError(err); ok && perr != nil {
			if perr.Code == proto.ErrorCodeUDPUnreachable {
				delete(inst.streams, payload.StreamID)
			}
			s.stateMu.Unlock()
			s.logDebugf("stream.close returned error: session=%s stream=%d code=%s",
				req.SessionID, payload.StreamID, perr.Code)
			return nil, perr
		}
		perr, notice := s.handlePluginHostFailureLocked(inst, "stream.close", err)
		s.stateMu.Unlock()
		s.sendLostNotice(notice)
		return nil, perr
	}
	if result.StreamID != payload.StreamID {
		perr, notice := s.handlePluginHostFailureLocked(inst, "stream.close",
			fmt.Errorf("%w: stream.close returned streamId %d for request %d", pluginhost.ErrProtocol, result.StreamID, payload.StreamID))
		s.stateMu.Unlock()
		s.sendLostNotice(notice)
		return nil, perr
	}
	delete(inst.streams, result.StreamID)
	s.stateMu.Unlock()
	s.logInfof("stream closed: session=%s stream=%d reason=%q", req.SessionID, result.StreamID, payload.Reason)
	return &proto.StreamCloseResult{
		StreamID: result.StreamID,
		State:    proto.StreamStopped,
	}, nil
}

func (s *Supervisor) activeInstanceForSessionLocked(sessionID string) (*managedInstance, *proto.Error) {
	inst := s.instance
	if inst == nil {
		return nil, &proto.Error{Code: proto.ErrorCodeUnknownInstance, Message: "agent supervisor has no active instance"}
	}
	if inst.sessionID != sessionID {
		return nil, &proto.Error{
			Code:    proto.ErrorCodeUnknownSession,
			Message: fmt.Sprintf("active instance does not belong to session %q", sessionID),
		}
	}
	return inst, nil
}

func (s *Supervisor) selectAllowedPlugin(payload *proto.InstanceCreate) (proto.CatalogEntry, *proto.Error) {
	selection := payload.Plugin
	if selection.Format == proto.FormatVST2 && selection.ID != "" {
		return proto.CatalogEntry{}, invalidError("plugin.id is not allowed for vst2")
	}
	if selection.Path == "" && selection.ID == "" {
		return proto.CatalogEntry{}, invalidError("plugin requires path or id")
	}
	var matches []proto.CatalogEntry
	for _, entry := range s.catalog {
		if selection.Format != "" && entry.Format != selection.Format {
			continue
		}
		if selection.Path != "" && entry.Path != selection.Path {
			continue
		}
		if selection.ID != "" {
			if selection.Path == "" {
				// ID-only selection requires a catalog entry with that ID.
				if entry.ID == "" || entry.ID != selection.ID {
					continue
				}
			} else if entry.ID != "" && entry.ID != selection.ID {
				// The catalog may not know the ID of a VST3/CLAP file; in
				// that case the requested ID is forwarded to the plugin host.
				continue
			}
		}
		matches = append(matches, entry)
	}
	if len(matches) == 0 {
		return proto.CatalogEntry{}, pluginSelectionNotFoundError(selection)
	}
	if len(matches) > 1 {
		return proto.CatalogEntry{}, invalidError(
			"plugin selection %s is ambiguous: %d catalog entries match; specify format, path, and id",
			catalogSelectionLabel(selection), len(matches))
	}
	entry := matches[0]
	if entry.Format == proto.FormatVST2 && selection.ID != "" {
		return proto.CatalogEntry{}, invalidError("plugin.id is not allowed for vst2")
	}
	if selection.ID != "" {
		entry.ID = selection.ID
	}
	return entry, nil
}

func pluginSelectionNotFoundError(selection proto.PluginSelection) *proto.Error {
	label := catalogSelectionLabel(selection)
	if selection.Path == "" && selection.ID != "" {
		return &proto.Error{
			Code: proto.ErrorCodePluginNotFound,
			Message: fmt.Sprintf(
				"plugin %s is not in the agent catalog; specify path together with id",
				label),
		}
	}
	return &proto.Error{
		Code:    proto.ErrorCodePluginNotFound,
		Message: fmt.Sprintf("plugin %s is not in the agent catalog", label),
	}
}

func catalogSelectionLabel(selection proto.PluginSelection) string {
	ref := firstNonEmpty(selection.Path, selection.ID)
	if selection.Format == "" {
		return fmt.Sprintf("%q", ref)
	}
	return fmt.Sprintf("%s %q", selection.Format, ref)
}

func localInstanceCreate(payload *proto.InstanceCreate, entry proto.CatalogEntry, sampleRate uint32, framesPerPacket uint16) *pluginhost.InstanceCreate {
	selection := &pluginhost.PluginSelection{
		Format: string(entry.Format),
		Path:   entry.Path,
	}
	if entry.Format != proto.FormatVST2 && entry.ID != "" {
		selection.ID = entry.ID
	}
	return &pluginhost.InstanceCreate{
		Plugin:          selection,
		SampleRate:      sampleRate,
		FramesPerPacket: framesPerPacket,
	}
}

func pluginHostEndpoint(endpoint *proto.UDPEndpoint) *pluginhost.UDPEndpoint {
	if endpoint == nil {
		return nil
	}
	return &pluginhost.UDPEndpoint{Host: endpoint.Host, Port: endpoint.Port}
}

func validateRequestedPorts(requested, actual proto.AudioPorts) *proto.Error {
	if requested.AudioIn != 0 && requested.AudioIn != actual.AudioIn {
		return invalidError("instance audio input channels %d do not match plugin %d",
			requested.AudioIn, actual.AudioIn)
	}
	if requested.AudioOut != 0 && requested.AudioOut != actual.AudioOut {
		return invalidError("instance audio output channels %d do not match plugin %d",
			requested.AudioOut, actual.AudioOut)
	}
	if requested.MidiIn != 0 && requested.MidiIn != actual.MidiIn {
		return invalidError("instance MIDI input ports %d do not match plugin %d",
			requested.MidiIn, actual.MidiIn)
	}
	if requested.MidiOut != 0 && requested.MidiOut != actual.MidiOut {
		return invalidError("instance MIDI output ports %d do not match plugin %d",
			requested.MidiOut, actual.MidiOut)
	}
	return nil
}

func buildProtoInstanceInfo(instanceID, nodeID string, format proto.PluginFormat, fallbackPluginID string, info *pluginhost.InstanceInfo, endpoint *proto.UDPEndpoint, ports proto.AudioPorts) *proto.InstanceInfo {
	pluginID := fallbackPluginID
	if format == proto.FormatVST2 {
		pluginID = ""
	} else if info.PluginID != "" {
		pluginID = info.PluginID
	}
	return &proto.InstanceInfo{
		InstanceID:      instanceID,
		NodeID:          nodeID,
		UDPEndpoint:     cloneProtoEndpoint(endpoint),
		Ports:           ports,
		Format:          format,
		Name:            info.Name,
		Vendor:          info.Vendor,
		PluginID:        pluginID,
		LatencySamples:  cloneIntPointer(info.LatencySamples),
		TailSamples:     cloneIntPointer(info.TailSamples),
		SampleFormats:   append([]string(nil), info.SampleFormats...),
		SampleRate:      info.SampleRate,
		FramesPerPacket: info.FramesPerPacket,
		State:           proto.InstanceCreated,
	}
}

func cloneIntPointer(value *int) *int {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}

func validatePluginHostInstanceInfo(info *pluginhost.InstanceInfo, expectedFormat proto.PluginFormat, expectedRate uint32, expectedFrames uint16) (proto.PluginFormat, *proto.Error) {
	if info == nil {
		return "", invalidError("plugin host returned no instance info")
	}
	if info.Format == "" {
		return "", invalidError("plugin host instance is missing format")
	}
	format := proto.PluginFormat(info.Format)
	switch format {
	case proto.FormatVST2, proto.FormatVST3, proto.FormatCLAP:
	default:
		return "", invalidError("plugin host instance has invalid format %q", info.Format)
	}
	if expectedFormat != "" && format != expectedFormat {
		return "", invalidError("plugin instance reported format %q, want %q", format, expectedFormat)
	}
	if strings.TrimSpace(info.Name) == "" {
		return "", invalidError("plugin host instance is missing name")
	}
	if info.Inputs < 0 || info.Outputs < 0 {
		return "", invalidError("plugin host instance channel counts must not be negative")
	}
	if info.MidiIn < 0 || info.MidiOut < 0 {
		return "", invalidError("plugin host instance MIDI port counts must not be negative")
	}
	if info.SampleRate == 0 {
		return "", invalidError("plugin host instance sample rate must be positive")
	}
	if expectedRate != 0 && info.SampleRate != expectedRate {
		return "", invalidError("plugin host instance sample rate %d does not match %d", info.SampleRate, expectedRate)
	}
	if info.FramesPerPacket == 0 {
		return "", invalidError("plugin host instance framesPerPacket must be positive")
	}
	if expectedFrames != 0 && info.FramesPerPacket != expectedFrames {
		return "", invalidError("plugin host instance framesPerPacket %d does not match %d", info.FramesPerPacket, expectedFrames)
	}
	if format == proto.FormatVST2 && info.PluginID != "" {
		return "", invalidError("plugin host instance pluginId must be empty for vst2")
	}
	if info.LatencySamples != nil && *info.LatencySamples < 0 {
		return "", invalidError("plugin host instance latencySamples must not be negative")
	}
	if info.TailSamples != nil && *info.TailSamples < -1 {
		return "", invalidError("plugin host instance tailSamples must be -1 or greater")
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
				return "", invalidError("plugin host instance has unknown sample format %q", sampleFormat)
			}
			if _, exists := seen[sampleFormat]; exists {
				return "", invalidError("plugin host instance sampleFormats contains duplicate %q", sampleFormat)
			}
			seen[sampleFormat] = struct{}{}
		}
		if !hasFloat32 {
			return "", invalidError("plugin host instance sampleFormats must include float32")
		}
	}
	return format, nil
}

func validateStreamOpenChannels(payload *proto.StreamOpen, ports proto.AudioPorts) (uint16, uint16, *proto.Error) {
	if ports.AudioIn < 0 || ports.AudioIn > 65535 || ports.AudioOut < 0 || ports.AudioOut > 65535 {
		return 0, 0, invalidError("plugin audio port counts are out of range")
	}
	if ports.AudioIn == 0 && ports.AudioOut == 0 {
		return 0, 0, &proto.Error{
			Code:    proto.ErrorCodePortNotFound,
			Message: "plugin has no audio ports",
		}
	}
	var audioIn, audioOut uint16
	if payload.AudioIn != nil || payload.AudioOut != nil {
		if payload.AudioIn == nil || payload.AudioOut == nil {
			return 0, 0, invalidError("stream.open.audioIn and audioOut must be specified together")
		}
		audioIn, audioOut = *payload.AudioIn, *payload.AudioOut
		if audioIn == 0 && audioOut == 0 {
			return 0, 0, invalidError("stream.open audio stream requires at least one channel")
		}
	} else if payload.Channels != 0 {
		audioIn, audioOut = payload.Channels, payload.Channels
	} else {
		audioIn, audioOut = uint16(ports.AudioIn), uint16(ports.AudioOut)
	}
	if int(audioIn) != ports.AudioIn || int(audioOut) != ports.AudioOut {
		return 0, 0, invalidError("stream.open audio channels %d/%d do not match plugin %d/%d",
			audioIn, audioOut, ports.AudioIn, ports.AudioOut)
	}
	return audioIn, audioOut, nil
}

func (s *Supervisor) validateInstanceRequest(payload *proto.InstanceCreate) *proto.Error {
	if payload.Target != nil {
		if payload.Target.NodeID != "" && payload.Target.NodeID != s.cfg.NodeID && payload.Target.NodeID != s.nodeID {
			return &proto.Error{
				Code:    proto.ErrorCodeNodeUnavailable,
				Message: fmt.Sprintf("target node %q is not this agent", payload.Target.NodeID),
			}
		}
		if payload.Target.Environment != nil {
			return &proto.Error{
				Code:    proto.ErrorCodeEnvironmentUnavailable,
				Message: "execution environments are not supported in the PoC",
			}
		}
	}
	if payload.SampleRate != 0 && payload.SampleRate != s.cfg.Audio.SampleRate {
		return &proto.Error{
			Code: proto.ErrorCodeSampleRateMismatch,
			Message: fmt.Sprintf("instance sample rate %d does not match configured %d",
				payload.SampleRate, s.cfg.Audio.SampleRate),
		}
	}
	return nil
}

func (s *Supervisor) startPluginHostLocked(ctx context.Context, entry proto.CatalogEntry, payload *proto.InstanceCreate) (*pluginhost.Process, error) {
	startCtx, cancel := context.WithTimeout(ctx, s.opts.PluginHostStartTimeout)
	defer cancel()
	audioCfg := s.cfg.Audio
	if payload != nil {
		if payload.SampleRate != 0 {
			audioCfg.SampleRate = payload.SampleRate
		}
		if payload.FramesPerPacket != 0 {
			audioCfg.FramesPerPacket = payload.FramesPerPacket
		}
		audioCfg.Channels = pluginHostChannels(audioCfg, payload.Channels)
	}
	pluginID := entry.ID
	if entry.Format == proto.FormatVST2 {
		pluginID = ""
	}
	cfg := config.PluginHostConfig{
		PluginPath:   entry.Path,
		PluginFormat: string(entry.Format),
		PluginID:     pluginID,
		UDP:          s.cfg.UDP,
		Audio:        audioCfg,
	}
	var sourceProc atomic.Pointer[pluginhost.Process]
	proc, err := pluginhost.StartProcess(startCtx, pluginhost.ProcessOptions{
		Executable:      s.cfg.PluginHostPath,
		Config:          cfg,
		Stderr:          s.opts.PluginHostStderr,
		StartTimeout:    s.opts.PluginHostStartTimeout,
		RequestTimeout:  s.opts.PluginHostRequestTimeout,
		ShutdownTimeout: s.opts.PluginHostShutdownTimeout,
		AbortTimeout:    s.opts.PluginHostShutdownTimeout,
		EventHandler: func(event *pluginhost.EventParamChanged) {
			if proc := sourceProc.Load(); proc != nil {
				s.forwardParamChangedEvent(proc, event)
			}
		},
		StreamEventHandler: func(event *pluginhost.EventStreamState) {
			if proc := sourceProc.Load(); proc != nil {
				s.forwardStreamStateEvent(proc, event)
			}
		},
	})
	if err != nil {
		return nil, err
	}
	sourceProc.Store(proc)
	return proc, nil
}

// forwardParamChangedEvent relays a plugin-originated parameter change from
// the active pluginHost to the daemon with the agent-local instance ID. It
// runs on the Process event dispatcher goroutine, outside the control request
// loop and audio processing path. Send failures are logged and never tear down
// the instance.
func (s *Supervisor) forwardParamChangedEvent(proc *pluginhost.Process, event *pluginhost.EventParamChanged) {
	if event == nil {
		return
	}
	s.stateMu.Lock()
	inst := s.instance
	if inst == nil || inst.proc != proc || inst.stopping || s.closing {
		s.stateMu.Unlock()
		s.logDebugf("dropping parameter change without active instance: parameter=%s", event.ParameterID)
		return
	}
	instanceID := inst.id
	sessionID := inst.sessionID
	conn := s.conn
	s.stateMu.Unlock()
	if conn == nil || s.ctx.Err() != nil {
		return
	}
	payload := &proto.EventParamChanged{
		InstanceID:  instanceID,
		ParameterID: event.ParameterID,
		Value:       event.Value,
		Display:     event.Display,
	}
	if event.Index != nil {
		index := *event.Index
		payload.Index = &index
	}
	ctx, cancel := context.WithTimeout(s.ctx, s.opts.PluginHostRequestTimeout)
	err := conn.SendEvent(ctx, proto.TypeEventParamChanged, sessionID, payload)
	cancel()
	if err != nil {
		s.logWarnf("failed to send parameter change event: session=%s instance=%s parameter=%s: %v",
			sessionID, instanceID, event.ParameterID, err)
		return
	}
	s.logDebugf("parameter change event forwarded: session=%s instance=%s parameter=%s value=%v",
		sessionID, instanceID, event.ParameterID, event.Value)
}

// forwardStreamStateEvent relays a pluginHost-originated stream failure from
// the continuous pump to the daemon with the agent-local session and stream
// IDs. It runs on the Process event dispatcher goroutine, outside the audio
// processing path. The instance remains active so the control plane can close
// or destroy it normally.
func (s *Supervisor) forwardStreamStateEvent(proc *pluginhost.Process, event *pluginhost.EventStreamState) {
	if event == nil {
		return
	}
	s.stateMu.Lock()
	inst := s.instance
	if inst == nil || inst.proc != proc || inst.stopping || s.closing {
		s.stateMu.Unlock()
		s.logDebugf("dropping stream state event without active instance: stream=%d state=%s",
			event.StreamID, event.State)
		return
	}
	stream, exists := inst.streams[event.StreamID]
	if !exists {
		s.stateMu.Unlock()
		s.logDebugf("dropping stream state event for unknown stream: instance=%s stream=%d state=%s",
			inst.id, event.StreamID, event.State)
		return
	}
	stream.state = proto.StreamState(event.State)
	inst.streams[event.StreamID] = stream
	instanceID := inst.id
	sessionID := inst.sessionID
	conn := s.conn
	s.stateMu.Unlock()
	if conn == nil || s.ctx.Err() != nil {
		return
	}
	payload := &proto.EventStreamState{
		StreamID: event.StreamID,
		State:    proto.StreamState(event.State),
	}
	if event.Error != nil {
		errCopy := *event.Error
		payload.Error = &errCopy
	}
	ctx, cancel := context.WithTimeout(s.ctx, s.opts.PluginHostRequestTimeout)
	err := conn.SendEvent(ctx, proto.TypeEventStreamState, sessionID, payload)
	cancel()
	if err != nil {
		s.logWarnf("failed to send stream state event: session=%s instance=%s stream=%d state=%s: %v",
			sessionID, instanceID, event.StreamID, event.State, err)
		return
	}
	s.logDebugf("stream state event forwarded: session=%s instance=%s stream=%d state=%s",
		sessionID, instanceID, event.StreamID, event.State)
}

func pluginHostChannels(base config.AudioConfig, requested proto.AudioPorts) uint16 {
	candidates := []int{requested.AudioIn, requested.AudioOut, int(base.Channels)}
	for _, candidate := range candidates {
		if candidate <= 0 || candidate > 65535 {
			continue
		}
		probe := base
		probe.Channels = uint16(candidate)
		if err := probe.Validate(); err == nil {
			return uint16(candidate)
		}
	}
	if base.Channels > 0 {
		return base.Channels
	}
	return config.DefaultChannels
}

func (s *Supervisor) destroyInstanceLocked(inst *managedInstance) *proto.Error {
	if inst == nil || inst.stopping {
		return nil
	}
	if s.instance == inst {
		s.instance = nil
	}
	inst.stopping = true

	reqCtx, cancel := context.WithTimeout(context.Background(), s.opts.PluginHostRequestTimeout)
	_, destroyErr := inst.proc.DestroyInstance(reqCtx)
	cancel()
	var perr *proto.Error
	if destroyErr != nil {
		perr = mapPluginHostError(destroyErr, "destroy instance", proto.ErrorCodeNodeUnavailable)
	}
	if err := s.shutdownPluginHostLocked(inst.proc); err != nil && perr == nil {
		perr = mapPluginHostError(err, "shutdown pluginHost", proto.ErrorCodeNodeUnavailable)
	}
	return perr
}

func (s *Supervisor) shutdownInstances() {
	s.stateMu.Lock()
	s.closing = true
	inst := s.instance
	s.instance = nil
	if inst != nil {
		inst.stopping = true
	}
	s.stateMu.Unlock()
	if inst != nil {
		s.logInfof("stopping active instance: id=%s session=%s", inst.id, inst.sessionID)
		if err := s.shutdownPluginHostLocked(inst.proc); err != nil {
			s.logWarnf("failed to stop pluginHost: instance=%s session=%s: %v", inst.id, inst.sessionID, err)
		}
		s.logDebugf("active instance stopped: id=%s", inst.id)
	}
	s.logDebugf("waiting for pluginHost watchers")
	s.pluginHostWG.Wait()
	s.logDebugf("pluginHost watchers stopped")
}

func (s *Supervisor) shutdownPluginHostLocked(proc *pluginhost.Process) error {
	if proc == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.opts.PluginHostShutdownTimeout)
	err := proc.Shutdown(ctx)
	cancel()
	closeErr := proc.Close()
	if err != nil {
		_ = proc.Kill()
		_ = proc.Close()
		return err
	}
	return closeErr
}

func (s *Supervisor) terminatePluginHostLocked(proc *pluginhost.Process, graceful bool) {
	if proc == nil {
		return
	}
	if graceful {
		ctx, cancel := context.WithTimeout(context.Background(), s.opts.PluginHostShutdownTimeout)
		err := proc.Shutdown(ctx)
		cancel()
		if err == nil {
			_ = proc.Close()
			return
		}
		s.logDebugf("graceful pluginHost shutdown failed, killing: %v", err)
	}
	_ = proc.Kill()
	_ = proc.Close()
}

func (s *Supervisor) watchInstance(inst *managedInstance) {
	<-inst.proc.Done()
	procErr := inst.proc.Err()
	if err := inst.proc.Close(); err != nil {
		s.logWarnf("failed to close pluginHost: instance=%s session=%s: %v", inst.id, inst.sessionID, err)
	}
	s.stateMu.Lock()
	if inst.stopping || s.instance != inst {
		s.stateMu.Unlock()
		s.logDebugf("pluginHost stopped: instance=%s session=%s", inst.id, inst.sessionID)
		return
	}
	s.instance = nil
	inst.stopping = true
	streams := streamIDs(inst.streams)
	inst.streams = nil
	conn := s.conn
	s.stateMu.Unlock()

	message := "pluginHost process exited unexpectedly"
	if procErr != nil {
		message = fmt.Sprintf("pluginHost process exited: %v", procErr)
	}
	s.logWarnf("pluginHost exited unexpectedly: instance=%s session=%s: %s", inst.id, inst.sessionID, message)
	s.sendLostNotice(&lostNotice{
		conn:       conn,
		sessionID:  inst.sessionID,
		instanceID: inst.id,
		streams:    streams,
		code:       proto.ErrorCodeNodeUnavailable,
		message:    message,
	})
}

func (s *Supervisor) handlePluginHostFailureLocked(inst *managedInstance, action string, err error) (*proto.Error, *lostNotice) {
	if perr, ok := proto.AsError(err); ok && perr != nil {
		return perr, nil
	}
	code := proto.ErrorCodeNodeUnavailable
	if isTimeoutError(err) {
		code = proto.ErrorCodeTimeout
	}
	perr := mapPluginHostError(err, action, code)
	var notice *lostNotice
	if s.instance == inst && !inst.stopping {
		s.instance = nil
		inst.stopping = true
		streams := streamIDs(inst.streams)
		inst.streams = nil
		notice = &lostNotice{
			conn:       s.conn,
			sessionID:  inst.sessionID,
			instanceID: inst.id,
			streams:    streams,
			code:       perr.Code,
			message:    perr.Message,
		}
		_ = inst.proc.Kill()
		_ = inst.proc.Close()
	}
	return perr, notice
}

func (s *Supervisor) sendLostNotice(notice *lostNotice) {
	if notice == nil {
		return
	}
	s.logWarnf("instance lost: id=%s session=%s code=%s streams=%v message=%s",
		notice.instanceID, notice.sessionID, notice.code, notice.streams, notice.message)
	if notice.conn == nil || s.ctx.Err() != nil {
		s.logDebugf("skipping lost notice: instance=%s session=%s", notice.instanceID, notice.sessionID)
		return
	}
	message := truncateMessage(notice.message, 4096)
	for _, streamID := range notice.streams {
		event := &proto.EventStreamState{
			StreamID: streamID,
			State:    proto.StreamFailed,
			Error: &proto.Error{
				Code:    notice.code,
				Message: message,
			},
		}
		ctx, cancel := context.WithTimeout(s.ctx, s.opts.PluginHostRequestTimeout)
		s.logDebugf("sending stream failure event: session=%s stream=%d", notice.sessionID, streamID)
		err := notice.conn.SendEvent(ctx, proto.TypeEventStreamState, notice.sessionID, event)
		cancel()
		if err != nil {
			s.logWarnf("failed to send stream failure event: session=%s stream=%d: %v", notice.sessionID, streamID, err)
		} else {
			s.logDebugf("stream failure event sent: session=%s stream=%d", notice.sessionID, streamID)
		}
	}
	event := &proto.EventInstanceLost{
		InstanceID: notice.instanceID,
		Code:       notice.code,
		Message:    message,
	}
	ctx, cancel := context.WithTimeout(s.ctx, s.opts.PluginHostRequestTimeout)
	s.logDebugf("sending instance lost event: session=%s instance=%s", notice.sessionID, notice.instanceID)
	err := notice.conn.SendEvent(ctx, proto.TypeEventInstanceLost, notice.sessionID, event)
	cancel()
	if err != nil {
		s.logWarnf("failed to send instance lost event: session=%s instance=%s: %v", notice.sessionID, notice.instanceID, err)
	} else {
		s.logDebugf("instance lost event sent: session=%s instance=%s", notice.sessionID, notice.instanceID)
	}
}

func streamIDs(streams map[uint64]managedStream) []uint64 {
	if len(streams) == 0 {
		return nil
	}
	ids := make([]uint64, 0, len(streams))
	for id := range streams {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func protoEndpointFromPluginHost(endpoint *pluginhost.UDPEndpoint) *proto.UDPEndpoint {
	if endpoint == nil || strings.TrimSpace(endpoint.Host) == "" || endpoint.Port == 0 {
		return nil
	}
	return &proto.UDPEndpoint{Host: endpoint.Host, Port: endpoint.Port}
}

func cloneProtoEndpoint(endpoint *proto.UDPEndpoint) *proto.UDPEndpoint {
	if endpoint == nil {
		return nil
	}
	copied := *endpoint
	return &copied
}

func isStructuredError(err error) bool {
	_, ok := proto.AsError(err)
	return ok
}

func isTimeoutError(err error) bool {
	return errors.Is(err, pluginhost.ErrTimeout) || errors.Is(err, context.DeadlineExceeded)
}

func mapPluginHostError(err error, action string, defaultCode proto.ErrorCode) *proto.Error {
	if err == nil {
		return nil
	}
	if perr, ok := proto.AsError(err); ok && perr != nil {
		return perr
	}
	code := defaultCode
	if isTimeoutError(err) {
		code = proto.ErrorCodeTimeout
	}
	if code == "" {
		code = proto.ErrorCodeNodeUnavailable
	}
	return &proto.Error{
		Code:    code,
		Message: fmt.Sprintf("%s: %v", action, err),
	}
}

func invalidError(format string, args ...any) *proto.Error {
	return &proto.Error{
		Code:    proto.ErrorCodeInvalidMessage,
		Message: fmt.Sprintf(format, args...),
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func truncateMessage(message string, max int) string {
	if max <= 0 || len(message) <= max {
		return message
	}
	return message[:max]
}
