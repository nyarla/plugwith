package pwnetjack

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/ctl"
	"github.com/nyarla/plugwith/network/proto"
)

type portPlan struct {
	audioIn  int
	audioOut int
	midiIn   bool
	midiOut  bool
}

func validateInstanceInfo(info *proto.InstanceInfo, sampleRate uint32, requestedFrames uint16) error {
	if info == nil {
		return errors.New("instance info is required")
	}
	if strings.TrimSpace(info.InstanceID) == "" {
		return errors.New("instance info is missing instanceId")
	}
	if info.Ports.AudioIn < 0 || info.Ports.AudioOut < 0 ||
		info.Ports.MidiIn < 0 || info.Ports.MidiOut < 0 {
		return errors.New("instance port counts must not be negative")
	}
	if info.Ports.AudioIn > 65535 || info.Ports.AudioOut > 65535 {
		return errors.New("instance audio port counts exceed uint16")
	}
	if info.SampleRate == 0 {
		return errors.New("instance sample rate is missing")
	}
	if info.SampleRate != sampleRate {
		return fmt.Errorf("instance sample rate %d does not match JACK sample rate %d", info.SampleRate, sampleRate)
	}
	if info.FramesPerPacket == 0 {
		return errors.New("instance framesPerPacket is missing")
	}
	if requestedFrames != 0 && info.FramesPerPacket != requestedFrames {
		return fmt.Errorf("instance framesPerPacket %d does not match requested %d", info.FramesPerPacket, requestedFrames)
	}
	return nil
}

func validateInstanceStreamConfigs(info *proto.InstanceInfo, sampleRate uint32, framesPerPacket uint16) error {
	if info.Ports.AudioIn == 0 && info.Ports.AudioOut == 0 {
		return nil
	}
	cfg := audio.DefaultConfig()
	cfg.SampleRate = sampleRate
	cfg.FramesPerPacket = framesPerPacket
	in, out := uint16(info.Ports.AudioIn), uint16(info.Ports.AudioOut)
	if in == out {
		cfg.Channels = in
	} else {
		cfg.Channels = 0
		cfg.SendChannels = in
		cfg.ReceiveChannels = out
	}
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("audio stream configuration: %w", err)
	}
	return nil
}

func planPorts(info *proto.InstanceInfo) (portPlan, error) {
	plan := portPlan{
		audioIn:  info.Ports.AudioIn,
		audioOut: info.Ports.AudioOut,
		midiIn:   info.Ports.MidiIn > 0,
		midiOut:  info.Ports.MidiOut > 0,
	}
	if plan.audioIn == 0 && plan.audioOut == 0 && !plan.midiIn && !plan.midiOut {
		return portPlan{}, errors.New("plugin has no audio or MIDI ports")
	}
	return plan, nil
}

type jackPorts struct {
	all        []JackPort
	audioIn    []JackPort
	audioOut   []JackPort
	midiIn     JackPort
	midiOut    JackPort
	hasMidiIn  bool
	hasMidiOut bool
}

func (p jackPorts) unregister(jack Jack) error {
	var firstErr error
	for i := len(p.all) - 1; i >= 0; i-- {
		if err := jack.UnregisterPort(p.all[i]); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func registerJackPorts(jack Jack, plan portPlan) (jackPorts, error) {
	var ports jackPorts
	ports.all = make([]JackPort, 0, plan.audioIn+plan.audioOut+2)
	ports.audioIn = make([]JackPort, 0, plan.audioIn)
	ports.audioOut = make([]JackPort, 0, plan.audioOut)
	cleanup := func() {
		for i := len(ports.all) - 1; i >= 0; i-- {
			_ = jack.UnregisterPort(ports.all[i])
		}
	}
	register := func(name, portType string, input bool) (JackPort, error) {
		port, err := jack.RegisterPort(name, portType, input)
		if err != nil {
			return JackPort{}, fmt.Errorf("register JACK port %s: %w", name, err)
		}
		ports.all = append(ports.all, port)
		return port, nil
	}
	for i := 1; i <= plan.audioIn; i++ {
		port, err := register(fmt.Sprintf("audio_in_%d", i), JackPortTypeAudio, true)
		if err != nil {
			cleanup()
			return jackPorts{}, err
		}
		ports.audioIn = append(ports.audioIn, port)
	}
	for i := 1; i <= plan.audioOut; i++ {
		port, err := register(fmt.Sprintf("audio_out_%d", i), JackPortTypeAudio, false)
		if err != nil {
			cleanup()
			return jackPorts{}, err
		}
		ports.audioOut = append(ports.audioOut, port)
	}
	if plan.midiIn {
		port, err := register("midi_in", JackPortTypeMIDI, true)
		if err != nil {
			cleanup()
			return jackPorts{}, err
		}
		ports.midiIn = port
		ports.hasMidiIn = true
	}
	if plan.midiOut {
		port, err := register("midi_out", JackPortTypeMIDI, false)
		if err != nil {
			cleanup()
			return jackPorts{}, err
		}
		ports.midiOut = port
		ports.hasMidiOut = true
	}
	return ports, nil
}

func buildStreamConfigs(info *proto.InstanceInfo, sampleRate uint32, framesPerPacket uint16) []ctl.StreamConfig {
	configs := make([]ctl.StreamConfig, 0, 2)
	if info.Ports.AudioIn > 0 || info.Ports.AudioOut > 0 {
		configs = append(configs, ctl.StreamConfig{
			Media:           proto.MediaAudio,
			AudioIn:         uint16(info.Ports.AudioIn),
			AudioOut:        uint16(info.Ports.AudioOut),
			FramesPerPacket: framesPerPacket,
			SampleRate:      sampleRate,
		})
	}
	if info.Ports.MidiIn > 0 || info.Ports.MidiOut > 0 {
		configs = append(configs, ctl.StreamConfig{
			Media:           proto.MediaMIDI,
			FramesPerPacket: framesPerPacket,
			SampleRate:      sampleRate,
		})
	}
	return configs
}

func cleanupClient(c *ctl.Client, opts Options) error {
	if c == nil {
		return nil
	}
	select {
	case <-c.Done():
		return nil
	default:
	}
	timeout := opts.CtlOptions.CleanupTimeout
	if timeout <= 0 {
		timeout = ctl.DefaultCleanupTimeout
	}
	var errs []error
	for _, conn := range c.Connections() {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		_, err := c.RemoveConnectionByID(ctx, conn.ConnectionID)
		cancel()
		if err != nil && !ignoreCleanupError(err) {
			errs = append(errs, fmt.Errorf("connection.remove: %w", err))
		}
	}
	if c.Instance() != nil {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		_, err := c.DestroyInstance(ctx)
		cancel()
		if err != nil && !ignoreCleanupError(err) {
			errs = append(errs, fmt.Errorf("instance.destroy: %w", err))
		}
	}
	if c.SessionID() != "" {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		_, err := c.CloseSession(ctx, "pwnet-jack shutdown")
		cancel()
		if err != nil && !ignoreCleanupError(err) {
			errs = append(errs, fmt.Errorf("session.close: %w", err))
		}
	}
	return errors.Join(errs...)
}

func ignoreCleanupError(err error) bool {
	perr, ok := proto.AsError(err)
	if !ok || perr == nil {
		return false
	}
	switch perr.Code {
	case proto.ErrorCodeUnknownSession, proto.ErrorCodeUnknownInstance:
		return true
	default:
		return false
	}
}
