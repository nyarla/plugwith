package exec

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
	"github.com/nyarla/plugwith/network/worker"
)

// managedInstance is one worker process and its single plugin instance. All
// fields except proc are protected by Supervisor.stateMu.
type managedInstance struct {
	id        string
	sessionID string
	proc      *worker.Process
	endpoint  *proto.UDPEndpoint
	streams   map[uint64]proto.StreamState
	stopping  bool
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
	switch req.Type {
	case proto.TypeInstanceCreate:
		return s.handleInstanceCreate(ctx, req)
	case proto.TypeInstanceDestroy:
		return s.handleInstanceDestroy(req)
	case proto.TypeStreamOpen:
		return s.handleStreamOpen(ctx, req)
	case proto.TypeStreamStart:
		return s.handleStreamStart(ctx, req)
	case proto.TypeStreamClose:
		return s.handleStreamClose(ctx, req)
	case proto.TypeSessionClose:
		return s.handleSessionClose(req)
	default:
		if s.opts.Handler != nil {
			return s.opts.Handler(ctx, req)
		}
		return nil, &proto.Error{
			Code:    proto.ErrorCodeUnsupportedMessage,
			Message: fmt.Sprintf("unsupported message type %q", req.Type),
		}
	}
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

	s.stateMu.Lock()
	if s.closing || !s.registered || s.ctx.Err() != nil {
		s.stateMu.Unlock()
		return nil, &proto.Error{Code: proto.ErrorCodeNodeUnavailable, Message: "exec supervisor is not available"}
	}
	if s.instance != nil {
		s.stateMu.Unlock()
		return nil, &proto.Error{
			Code:    proto.ErrorCodeConnectionConflict,
			Message: "exec supervisor already has an active instance",
		}
	}
	if perr := s.validateInstanceRequest(payload); perr != nil {
		s.stateMu.Unlock()
		return nil, perr
	}

	proc, err := s.startWorkerLocked(ctx, entry.Path)
	if err != nil {
		s.stateMu.Unlock()
		if isTimeoutError(err) {
			return nil, &proto.Error{Code: proto.ErrorCodeTimeout, Message: fmt.Sprintf("start worker: %v", err)}
		}
		return nil, &proto.Error{Code: proto.ErrorCodePluginLoadFailed, Message: fmt.Sprintf("start worker: %v", err)}
	}

	createCtx, createCancel := context.WithTimeout(ctx, s.opts.InstanceCreateTimeout)
	info, err := proc.CreateInstance(createCtx)
	createCancel()
	if err != nil {
		fatal := isTimeoutError(err) || errors.Is(err, context.Canceled) || !isStructuredError(err)
		s.terminateWorkerLocked(proc, !fatal)
		s.stateMu.Unlock()
		return nil, mapWorkerError(err, "create instance", proto.ErrorCodePluginLoadFailed)
	}
	endpoint := protoEndpointFromWorker(info.UDPEndpoint)
	if endpoint == nil {
		endpoint = protoEndpointFromWorker(proc.UDPEndpoint())
	}
	if endpoint == nil {
		s.terminateWorkerLocked(proc, true)
		s.stateMu.Unlock()
		return nil, &proto.Error{Code: proto.ErrorCodePluginLoadFailed, Message: "worker did not report a UDP endpoint"}
	}

	s.nextInstanceID++
	inst := &managedInstance{
		id:        s.opts.InstanceIDPrefix + strconv.FormatUint(s.nextInstanceID, 10),
		sessionID: req.SessionID,
		proc:      proc,
		endpoint:  endpoint,
		streams:   make(map[uint64]proto.StreamState),
	}
	s.instance = inst
	s.workerWG.Add(1)
	go func() {
		defer s.workerWG.Done()
		s.watchInstance(inst)
	}()
	nodeID := s.nodeID
	if nodeID == "" {
		nodeID = s.cfg.NodeID
	}
	s.stateMu.Unlock()

	return &proto.InstanceInfo{
		InstanceID:  inst.id,
		NodeID:      nodeID,
		UDPEndpoint: cloneProtoEndpoint(endpoint),
		Ports: proto.AudioPorts{
			AudioIn:  info.Inputs,
			AudioOut: info.Outputs,
		},
		State: proto.InstanceCreated,
	}, nil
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
	return &proto.InstanceDestroyed{
		InstanceID: payload.InstanceID,
		State:      proto.InstanceStopped,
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
	if inst != nil && inst.sessionID == req.SessionID {
		perr = s.destroyInstanceLocked(inst)
	}
	s.stateMu.Unlock()
	if perr != nil {
		return nil, perr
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
	s.stateMu.Lock()
	inst, perr := s.activeInstanceForSessionLocked(req.SessionID)
	if perr != nil {
		s.stateMu.Unlock()
		return nil, perr
	}
	if len(inst.streams) > 0 {
		s.stateMu.Unlock()
		return nil, &proto.Error{
			Code:    proto.ErrorCodeConnectionConflict,
			Message: "worker already has an open stream",
		}
	}
	reqCtx, cancel := context.WithTimeout(ctx, s.opts.WorkerRequestTimeout)
	result, err := inst.proc.StreamOpen(reqCtx, &worker.StreamOpen{
		StreamID:        payload.StreamID,
		Media:           string(payload.Media),
		Channels:        payload.Channels,
		SampleRate:      payload.SampleRate,
		FramesPerPacket: payload.FramesPerPacket,
	})
	cancel()
	if err != nil {
		perr, notice := s.handleWorkerFailureLocked(inst, "stream.open", err)
		s.stateMu.Unlock()
		s.sendLostNotice(notice)
		return nil, perr
	}
	if result.StreamID != payload.StreamID {
		perr, notice := s.handleWorkerFailureLocked(inst, "stream.open",
			fmt.Errorf("%w: stream.open returned streamId %d for request %d", worker.ErrProtocol, result.StreamID, payload.StreamID))
		s.stateMu.Unlock()
		s.sendLostNotice(notice)
		return nil, perr
	}
	inst.streams[result.StreamID] = proto.StreamCreated
	s.stateMu.Unlock()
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
	state, exists := inst.streams[payload.StreamID]
	if !exists {
		s.stateMu.Unlock()
		return nil, invalidError("stream %d is not open", payload.StreamID)
	}
	if state != proto.StreamCreated {
		s.stateMu.Unlock()
		return nil, invalidError("stream %d is already started", payload.StreamID)
	}
	reqCtx, cancel := context.WithTimeout(ctx, s.opts.WorkerRequestTimeout)
	result, err := inst.proc.StreamStart(reqCtx, payload.StreamID)
	cancel()
	if err != nil {
		perr, notice := s.handleWorkerFailureLocked(inst, "stream.start", err)
		s.stateMu.Unlock()
		s.sendLostNotice(notice)
		return nil, perr
	}
	if result.StreamID != payload.StreamID {
		perr, notice := s.handleWorkerFailureLocked(inst, "stream.start",
			fmt.Errorf("%w: stream.start returned streamId %d for request %d", worker.ErrProtocol, result.StreamID, payload.StreamID))
		s.stateMu.Unlock()
		s.sendLostNotice(notice)
		return nil, perr
	}
	inst.streams[result.StreamID] = proto.StreamStarted
	s.stateMu.Unlock()
	return &proto.StreamStartResult{
		StreamID: result.StreamID,
		State:    proto.StreamStarted,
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
	reqCtx, cancel := context.WithTimeout(ctx, s.opts.WorkerRequestTimeout)
	result, err := inst.proc.StreamClose(reqCtx, payload.StreamID)
	cancel()
	if err != nil {
		if perr, ok := proto.AsError(err); ok && perr != nil {
			if perr.Code == proto.ErrorCodeUDPUnreachable {
				delete(inst.streams, payload.StreamID)
			}
			s.stateMu.Unlock()
			return nil, perr
		}
		perr, notice := s.handleWorkerFailureLocked(inst, "stream.close", err)
		s.stateMu.Unlock()
		s.sendLostNotice(notice)
		return nil, perr
	}
	if result.StreamID != payload.StreamID {
		perr, notice := s.handleWorkerFailureLocked(inst, "stream.close",
			fmt.Errorf("%w: stream.close returned streamId %d for request %d", worker.ErrProtocol, result.StreamID, payload.StreamID))
		s.stateMu.Unlock()
		s.sendLostNotice(notice)
		return nil, perr
	}
	delete(inst.streams, result.StreamID)
	s.stateMu.Unlock()
	return &proto.StreamCloseResult{
		StreamID: result.StreamID,
		State:    proto.StreamStopped,
	}, nil
}

func (s *Supervisor) activeInstanceForSessionLocked(sessionID string) (*managedInstance, *proto.Error) {
	inst := s.instance
	if inst == nil {
		return nil, &proto.Error{Code: proto.ErrorCodeUnknownInstance, Message: "exec supervisor has no active instance"}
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
	for _, entry := range s.catalog {
		if entry.Format != selection.Format {
			continue
		}
		if selection.Path != "" && selection.Path != entry.Path {
			continue
		}
		if selection.ID != "" && selection.ID != entry.ID {
			continue
		}
		return entry, nil
	}
	return proto.CatalogEntry{}, &proto.Error{
		Code:    proto.ErrorCodePluginNotFound,
		Message: fmt.Sprintf("plugin %s %q is not in the execution node catalog", selection.Format, firstNonEmpty(selection.Path, selection.ID)),
	}
}

func (s *Supervisor) validateInstanceRequest(payload *proto.InstanceCreate) *proto.Error {
	if payload.Target != nil {
		if payload.Target.NodeID != "" && payload.Target.NodeID != s.cfg.NodeID && payload.Target.NodeID != s.nodeID {
			return &proto.Error{
				Code:    proto.ErrorCodeNodeUnavailable,
				Message: fmt.Sprintf("target node %q is not this execution node", payload.Target.NodeID),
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
	channels := int(s.cfg.Audio.Channels)
	if (payload.Channels.AudioIn != 0 && payload.Channels.AudioIn != channels) ||
		(payload.Channels.AudioOut != 0 && payload.Channels.AudioOut != channels) {
		return invalidError("instance channels %d in / %d out do not match configured %d / %d",
			payload.Channels.AudioIn, payload.Channels.AudioOut, channels, channels)
	}
	if payload.Channels.MidiIn != 0 || payload.Channels.MidiOut != 0 {
		return invalidError("MIDI channels are not supported in the PoC")
	}
	return nil
}

func (s *Supervisor) startWorkerLocked(ctx context.Context, pluginPath string) (*worker.Process, error) {
	startCtx, cancel := context.WithTimeout(ctx, s.opts.WorkerStartTimeout)
	defer cancel()
	cfg := config.WorkerConfig{
		PluginPath: pluginPath,
		UDP:        s.cfg.UDP,
		Audio:      s.cfg.Audio,
	}
	return worker.StartProcess(startCtx, worker.ProcessOptions{
		Executable:      s.cfg.WorkerPath,
		Config:          cfg,
		Stderr:          s.opts.WorkerStderr,
		StartTimeout:    s.opts.WorkerStartTimeout,
		RequestTimeout:  s.opts.WorkerRequestTimeout,
		ShutdownTimeout: s.opts.WorkerShutdownTimeout,
		AbortTimeout:    s.opts.WorkerShutdownTimeout,
	})
}

func (s *Supervisor) destroyInstanceLocked(inst *managedInstance) *proto.Error {
	if inst == nil || inst.stopping {
		return nil
	}
	if s.instance == inst {
		s.instance = nil
	}
	inst.stopping = true

	reqCtx, cancel := context.WithTimeout(context.Background(), s.opts.WorkerRequestTimeout)
	_, destroyErr := inst.proc.DestroyInstance(reqCtx)
	cancel()
	var perr *proto.Error
	if destroyErr != nil {
		perr = mapWorkerError(destroyErr, "destroy instance", proto.ErrorCodeNodeUnavailable)
	}
	if err := s.shutdownWorkerLocked(inst.proc); err != nil && perr == nil {
		perr = mapWorkerError(err, "shutdown worker", proto.ErrorCodeNodeUnavailable)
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
		_ = s.shutdownWorkerLocked(inst.proc)
	}
	s.workerWG.Wait()
}

func (s *Supervisor) shutdownWorkerLocked(proc *worker.Process) error {
	if proc == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.opts.WorkerShutdownTimeout)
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

func (s *Supervisor) terminateWorkerLocked(proc *worker.Process, graceful bool) {
	if proc == nil {
		return
	}
	if graceful {
		ctx, cancel := context.WithTimeout(context.Background(), s.opts.WorkerShutdownTimeout)
		err := proc.Shutdown(ctx)
		cancel()
		if err == nil {
			_ = proc.Close()
			return
		}
	}
	_ = proc.Kill()
	_ = proc.Close()
}

func (s *Supervisor) watchInstance(inst *managedInstance) {
	<-inst.proc.Done()
	procErr := inst.proc.Err()
	_ = inst.proc.Close()
	s.stateMu.Lock()
	if inst.stopping || s.instance != inst {
		s.stateMu.Unlock()
		return
	}
	s.instance = nil
	inst.stopping = true
	streams := streamIDs(inst.streams)
	inst.streams = nil
	conn := s.conn
	s.stateMu.Unlock()

	message := "worker process exited unexpectedly"
	if procErr != nil {
		message = fmt.Sprintf("worker process exited: %v", procErr)
	}
	s.sendLostNotice(&lostNotice{
		conn:       conn,
		sessionID:  inst.sessionID,
		instanceID: inst.id,
		streams:    streams,
		code:       proto.ErrorCodeNodeUnavailable,
		message:    message,
	})
}

func (s *Supervisor) handleWorkerFailureLocked(inst *managedInstance, action string, err error) (*proto.Error, *lostNotice) {
	if perr, ok := proto.AsError(err); ok && perr != nil {
		return perr, nil
	}
	code := proto.ErrorCodeNodeUnavailable
	if isTimeoutError(err) {
		code = proto.ErrorCodeTimeout
	}
	perr := mapWorkerError(err, action, code)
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
	if notice == nil || notice.conn == nil || s.ctx.Err() != nil {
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
		ctx, cancel := context.WithTimeout(s.ctx, s.opts.WorkerRequestTimeout)
		_ = notice.conn.SendEvent(ctx, proto.TypeEventStreamState, notice.sessionID, event)
		cancel()
	}
	event := &proto.EventInstanceLost{
		InstanceID: notice.instanceID,
		Code:       notice.code,
		Message:    message,
	}
	ctx, cancel := context.WithTimeout(s.ctx, s.opts.WorkerRequestTimeout)
	_ = notice.conn.SendEvent(ctx, proto.TypeEventInstanceLost, notice.sessionID, event)
	cancel()
}

func streamIDs(streams map[uint64]proto.StreamState) []uint64 {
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

func protoEndpointFromWorker(endpoint *worker.UDPEndpoint) *proto.UDPEndpoint {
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
	return errors.Is(err, worker.ErrTimeout) || errors.Is(err, context.DeadlineExceeded)
}

func mapWorkerError(err error, action string, defaultCode proto.ErrorCode) *proto.Error {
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
