package loopback_test

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nyarla/plugwith/logging"
	"github.com/nyarla/plugwith/network/ctl"
	"github.com/nyarla/plugwith/network/fixture"
	"github.com/nyarla/plugwith/network/loopback"
	pwnetjack "github.com/nyarla/plugwith/runtime/pwnet-jack"
)

type pwn404LogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *pwn404LogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *pwn404LogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type pwn404MIDIInput struct {
	time uint32
	data []byte
}

type pwn404MIDIOutput struct {
	port  string
	frame uint32
	data  []byte
}

type pwn404FakeJack struct {
	mu sync.Mutex

	sampleRate uint32
	bufferSize uint32
	ports      map[string]pwnetjack.JackPort
	audio      map[string][]float32
	callbacks  pwnetjack.JackCallbacks
	active     bool
	closed     bool
	shutdown   chan struct{}

	midiIn  []pwn404MIDIInput
	midiOut []pwn404MIDIOutput
	events  []string
}

func newPWN404FakeJack(sampleRate, bufferSize uint32) *pwn404FakeJack {
	return &pwn404FakeJack{
		sampleRate: sampleRate,
		bufferSize: bufferSize,
		ports:      make(map[string]pwnetjack.JackPort),
		audio:      make(map[string][]float32),
		shutdown:   make(chan struct{}),
	}
}

func (f *pwn404FakeJack) SampleRate() uint32 { return f.sampleRate }
func (f *pwn404FakeJack) BufferSize() uint32 { return f.bufferSize }

func (f *pwn404FakeJack) RegisterPort(name, portType string, input bool) (pwnetjack.JackPort, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, exists := f.ports[name]; exists {
		return pwnetjack.JackPort{}, fmt.Errorf("JACK port %s is already registered", name)
	}
	port := pwnetjack.JackPort{Name: name, Type: portType, Input: input}
	f.ports[name] = port
	if portType == pwnetjack.JackPortTypeAudio {
		f.audio[name] = make([]float32, max(8192, int(f.bufferSize)*4))
	}
	f.events = append(f.events, "register:"+name)
	return port, nil
}

func (f *pwn404FakeJack) UnregisterPort(port pwnetjack.JackPort) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.ports, port.Name)
	delete(f.audio, port.Name)
	f.events = append(f.events, "unregister:"+port.Name)
	return nil
}

func (f *pwn404FakeJack) SetCallbacks(callbacks pwnetjack.JackCallbacks) error {
	f.mu.Lock()
	f.callbacks = callbacks
	f.mu.Unlock()
	return nil
}

func (f *pwn404FakeJack) Activate() error {
	f.mu.Lock()
	f.active = true
	f.events = append(f.events, "activate")
	f.mu.Unlock()
	return nil
}

func (f *pwn404FakeJack) Deactivate() error {
	f.mu.Lock()
	f.active = false
	f.events = append(f.events, "deactivate")
	f.mu.Unlock()
	return nil
}

func (f *pwn404FakeJack) Close() error {
	f.mu.Lock()
	f.closed = true
	f.events = append(f.events, "close")
	f.mu.Unlock()
	return nil
}

func (f *pwn404FakeJack) Shutdown() <-chan struct{} { return f.shutdown }

func (f *pwn404FakeJack) AudioBuffer(port pwnetjack.JackPort, nframes uint32) []float32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	buf := f.audio[port.Name]
	if uint32(len(buf)) < nframes {
		return nil
	}
	return buf[:nframes]
}

func (f *pwn404FakeJack) ClearMIDI(port pwnetjack.JackPort, nframes uint32) {
	f.mu.Lock()
	f.midiOut = f.midiOut[:0]
	f.mu.Unlock()
}

func (f *pwn404FakeJack) ReadMIDI(port pwnetjack.JackPort, nframes uint32, dst []pwnetjack.JackMIDIEvent) (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	total := len(f.midiIn)
	n := total
	if n > len(dst) {
		n = len(dst)
	}
	for i := 0; i < n; i++ {
		ev := f.midiIn[i]
		out := &dst[i]
		out.Time = ev.time
		out.Overflow = false
		if len(ev.data) > cap(out.Data) {
			out.Overflow = true
			out.Data = out.Data[:cap(out.Data)]
			continue
		}
		buf := out.Data[:len(ev.data)]
		copy(buf, ev.data)
		out.Data = buf
	}
	f.midiIn = f.midiIn[:0]
	return n, total
}

func (f *pwn404FakeJack) WriteMIDI(port pwnetjack.JackPort, frame uint32, data []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.midiOut = append(f.midiOut, pwn404MIDIOutput{
		port:  port.Name,
		frame: frame,
		data:  append([]byte(nil), data...),
	})
	return nil
}

func (f *pwn404FakeJack) process(frames uint32) int {
	f.mu.Lock()
	callback := f.callbacks.Process
	f.mu.Unlock()
	if callback == nil {
		return 0
	}
	return callback(frames)
}

func (f *pwn404FakeJack) state() (active, closed bool, ports int, events []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.active, f.closed, len(f.ports), append([]string(nil), f.events...)
}

func (f *pwn404FakeJack) fillAudioInput(frames uint32, values map[string]float32) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for name, value := range values {
		buf := f.audio[name]
		if uint32(len(buf)) < frames {
			continue
		}
		for i := uint32(0); i < frames; i++ {
			buf[i] = value
		}
	}
}

func (f *pwn404FakeJack) readAudioOutput(name string, frames uint32) []float32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	buf := f.audio[name]
	if uint32(len(buf)) < frames {
		return nil
	}
	return append([]float32(nil), buf[:frames]...)
}

func (f *pwn404FakeJack) queueMIDIIn(time uint32, data []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.midiIn = append(f.midiIn, pwn404MIDIInput{
		time: time,
		data: append([]byte(nil), data...),
	})
}

func (f *pwn404FakeJack) takeMIDIOut() []pwn404MIDIOutput {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]pwn404MIDIOutput, len(f.midiOut))
	for i, ev := range f.midiOut {
		out[i] = pwn404MIDIOutput{
			port:  ev.port,
			frame: ev.frame,
			data:  append([]byte(nil), ev.data...),
		}
	}
	f.midiOut = f.midiOut[:0]
	return out
}

func pwn404AllNear(samples []float32, want float32, tolerance float64) bool {
	if len(samples) == 0 {
		return false
	}
	for _, sample := range samples {
		if math.Abs(float64(sample-want)) > tolerance {
			return false
		}
	}
	return true
}

func TestPWN404PwnetJackIntegrationWithRealDaemonAgentPluginHost(t *testing.T) {
	requireLoopbackEnvironment(t)
	_ = requireHarness(t)

	const (
		sampleRate      = fixture.SampleRate
		framesPerPacket = uint16(fixture.FramesPerPacket)
	)
	cases := []struct {
		name    string
		format  loopback.FixtureFormat
		variant string
		param   string
		gain    float64
	}{
		{
			name:    "clap",
			format:  loopback.FixtureFormatCLAP,
			variant: "gain",
			param:   "id:1=0.35",
			gain:    math.Pow(10, -6.0/20.0),
		},
		{
			name:    "vst3",
			format:  loopback.FixtureFormatVST3,
			variant: "gain-midi-cc",
			param:   "id:0=0.25",
			gain:    0.25,
		},
		{
			name:    "vst2",
			format:  loopback.FixtureFormatVST2,
			variant: "plugin",
			param:   "index:0=0.25",
			gain:    0.25,
		},
	}
	wantMIDI := []struct {
		frame uint32
		data  []byte
	}{
		{frame: 4, data: []byte{0x90, 60, 100}},
		{frame: 20, data: []byte{0x80, 60, 0}},
		{frame: 64, data: []byte{0xB0, 7, 64}},
		{frame: 100, data: []byte{0xF0, 0x7D, 0x01, 0x02, 0xF7}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx, err := loopback.BuildPluginFixture(tc.format, tc.variant)
			if err != nil {
				t.Fatalf("BuildPluginFixture: %v", err)
			}
			env := startPWN305Env(t, fx)
			waitAgentCatalogReady(t, env.daemonURL)

			fake := newPWN404FakeJack(sampleRate, uint32(framesPerPacket))
			logBuf := &pwn404LogBuffer{}
			logger, err := logging.New(logging.Config{Level: logging.LevelInfo, Output: logBuf})
			if err != nil {
				t.Fatalf("logging.New: %v", err)
			}
			defer logger.Close()

			port := strconv.Itoa(int(env.ctlPort))
			args := []string{
				"-daemon-url", env.daemonURL,
				"-node-id", "pwnet-jack-p404",
				"-target-node-id", "agent-poc",
				"-plugin", fx.Path,
				"-format", string(fx.Format),
				"-name", "pwnet-jack-p404",
				"-frames-per-packet", strconv.Itoa(int(framesPerPacket)),
				"-udp-host", "127.0.0.1",
				"-udp-port-min", port,
				"-udp-port-max", port,
				"-param", tc.param,
			}
			ctx, cancel := context.WithCancel(context.Background())
			var stderr bytes.Buffer
			opts := pwnetjack.Options{
				Logger: logger,
				OpenJack: func(name string) (pwnetjack.Jack, error) {
					return fake, nil
				},
				CtlOptions: ctl.Options{
					RequestTimeout: 5 * time.Second,
					ConnectTimeout: 5 * time.Second,
					CleanupTimeout: 3 * time.Second,
				},
			}
			errCh := make(chan error, 1)
			go func() {
				errCh <- pwnetjack.Run(ctx, args, opts, &stderr)
			}()
			runExited := false
			defer func() {
				cancel()
				if !runExited {
					select {
					case <-errCh:
					case <-time.After(5 * time.Second):
					}
				}
			}()

			deadline := time.Now().Add(5 * time.Second)
			for {
				select {
				case err := <-errCh:
					runExited = true
					t.Fatalf("pwnet-jack exited before JACK activation: %v (stderr: %s, logs: %s)",
						err, stderr.String(), logBuf.String())
				default:
				}
				active, closed, _, _ := fake.state()
				if active && !closed {
					break
				}
				if time.Now().After(deadline) {
					cancel()
					t.Fatalf("timed out waiting for JACK activation (logs: %s)", logBuf.String())
				}
				time.Sleep(2 * time.Millisecond)
			}

			const (
				input1 = float32(0.5)
				input2 = float32(-0.25)
			)
			expected1 := float32(float64(input1) * tc.gain)
			expected2 := float32(float64(input2) * tc.gain)
			interval := time.Duration(framesPerPacket) * time.Second / time.Duration(sampleRate)
			ticker := time.NewTicker(interval)
			defer ticker.Stop()

			audioMatched := false
			midiQueued := false
			var midiGot []pwn404MIDIOutput
			midiExtraCycles := 0
			deadline = time.Now().Add(8 * time.Second)
			for {
				select {
				case err := <-errCh:
					runExited = true
					t.Fatalf("pwnet-jack exited during stream: %v (stderr: %s, logs: %s)",
						err, stderr.String(), logBuf.String())
				default:
				}
				if time.Now().After(deadline) {
					cancel()
					t.Fatalf("timed out waiting for audio/MIDI roundtrip: audioMatched=%v midi=%+v logs=%s",
						audioMatched, midiGot, logBuf.String())
				}
				<-ticker.C

				fake.fillAudioInput(uint32(framesPerPacket), map[string]float32{
					"audio_in_1": input1,
					"audio_in_2": input2,
				})
				if audioMatched && !midiQueued {
					for _, event := range wantMIDI {
						fake.queueMIDIIn(event.frame, event.data)
					}
					midiQueued = true
				}
				fake.process(uint32(framesPerPacket))

				if !audioMatched {
					out1 := fake.readAudioOutput("audio_out_1", uint32(framesPerPacket))
					out2 := fake.readAudioOutput("audio_out_2", uint32(framesPerPacket))
					if pwn404AllNear(out1, expected1, 1e-4) && pwn404AllNear(out2, expected2, 1e-4) {
						audioMatched = true
					}
				}
				if midiQueued {
					midiGot = append(midiGot, fake.takeMIDIOut()...)
					if len(midiGot) >= len(wantMIDI) {
						midiExtraCycles++
						if midiExtraCycles >= 2 {
							break
						}
					}
				}
			}

			if !audioMatched {
				t.Fatal("audio output did not match configured parameter gain")
			}
			if len(midiGot) != len(wantMIDI) {
				t.Fatalf("MIDI output events = %+v, want %d events", midiGot, len(wantMIDI))
			}
			for i, want := range wantMIDI {
				got := midiGot[i]
				// A newly joined MIDI stream holds the plugin pump for the reorder
				// delay, so the event can arrive after its target JACK cycle. The
				// bridge then emits it at frame 0 in the current cycle and counts
				// it as late; otherwise the original frame offset is preserved.
				if got.port != "midi_out" || (got.frame != want.frame && got.frame != 0) ||
					!bytes.Equal(got.data, want.data) {
					t.Fatalf("MIDI output[%d] = %+v, want port=midi_out frame=%d or 0 data=%v",
						i, got, want.frame, want.data)
				}
			}

			logs := logBuf.String()
			if !strings.Contains(logs, "parameter set:") {
				t.Fatalf("logs missing startup parameter set entry:\n%s", logs)
			}

			cancel()
			select {
			case err := <-errCh:
				runExited = true
				if err != nil {
					t.Fatalf("pwnet-jack cleanup failed: %v (stderr: %s, logs: %s)",
						err, stderr.String(), logBuf.String())
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("pwnet-jack did not exit after cancellation (logs: %s)", logBuf.String())
			}
			if strings.TrimSpace(stderr.String()) != "" {
				t.Fatalf("pwnet-jack wrote stderr on clean shutdown: %q", stderr.String())
			}
			active, closed, ports, events := fake.state()
			if active || !closed || ports != 0 {
				t.Fatalf("JACK state after cleanup: active=%v closed=%v ports=%d events=%v",
					active, closed, ports, events)
			}
			if !pwn404HasEvent(events, "deactivate") || !pwn404HasEvent(events, "close") {
				t.Fatalf("JACK cleanup events missing deactivate/close: %v", events)
			}

			pluginHostPID := pwn305WaitPluginHostPID(t, env)
			pwn305AssertAgentCleanup(t, env, pluginHostPID)
			pwn305TerminateEnv(t, env)
		})
	}
}

func pwn404HasEvent(events []string, want string) bool {
	for _, event := range events {
		if event == want {
			return true
		}
	}
	return false
}
