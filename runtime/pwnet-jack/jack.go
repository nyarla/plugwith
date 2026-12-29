package pwnetjack

import (
	"errors"
	"fmt"
	"sync"
	"unsafe"

	jacklib "github.com/xthexder/go-jack"
)

const (
	// JackPortTypeAudio and JackPortTypeMIDI identify the JACK port types
	// registered by pwnet-jack.
	JackPortTypeAudio = "audio"
	JackPortTypeMIDI  = "midi"
)

// JackPort describes one registered JACK port. The handle field is opaque to
// tests and holds the native go-jack port for the real implementation.
type JackPort struct {
	Name  string
	Type  string
	Input bool

	native *jacklib.Port
}

// JackMIDIEvent is one JACK MIDI event delivered into a preallocated buffer.
// Data references the destination buffer supplied by the caller and is valid
// until the next ReadMIDI call. Overflow is set when the event data did not
// fit in the destination capacity.
type JackMIDIEvent struct {
	Time     uint32
	Data     []byte
	Overflow bool
}

// JackCallbacks are installed before the JACK client is activated. The
// process callback must not allocate, block, lock, log or touch the network.
type JackCallbacks struct {
	Process    func(nframes uint32) int
	BufferSize func(nframes uint32) int
	SampleRate func(rate uint32) int
	XRun       func() int
}

// Jack is the thin JACK dependency used by pwnet-jack. PWN-402 wraps port
// buffers and MIDI read/write so the bridge can be driven by a fake JACK
// implementation in tests while the real implementation uses go-jack.
type Jack interface {
	SampleRate() uint32
	BufferSize() uint32
	RegisterPort(name, portType string, input bool) (JackPort, error)
	UnregisterPort(port JackPort) error
	SetCallbacks(callbacks JackCallbacks) error
	Activate() error
	Deactivate() error
	Close() error
	Shutdown() <-chan struct{}

	// AudioBuffer returns the nframes audio sample buffer for port. It is
	// only valid inside the process callback.
	AudioBuffer(port JackPort, nframes uint32) []float32
	// ClearMIDI clears the output MIDI buffer for the current process cycle.
	ClearMIDI(port JackPort, nframes uint32)
	// ReadMIDI copies up to len(dst) input MIDI events into dst and returns
	// the number copied plus the total event count available.
	ReadMIDI(port JackPort, nframes uint32, dst []JackMIDIEvent) (n, total int)
	// WriteMIDI writes one raw MIDI event at frame offset within the current
	// process cycle.
	WriteMIDI(port JackPort, frame uint32, data []byte) error
}

// openRealJack connects to the already running JACK server and returns the
// real implementation of Jack.
func openRealJack(name string) (Jack, error) {
	client, status := jacklib.ClientOpen(name, jacklib.NoStartServer)
	if client == nil {
		if err := jacklib.StrError(status); err != nil {
			return nil, fmt.Errorf("cannot connect to JACK: %w", err)
		}
		return nil, errors.New("cannot connect to JACK")
	}
	j := &realJackClient{
		client:   client,
		shutdown: make(chan struct{}),
		ports:    make(map[string]*jacklib.Port),
	}
	client.OnShutdown(func() {
		j.shutdownOnce.Do(func() { close(j.shutdown) })
	})
	return j, nil
}

type realJackClient struct {
	client *jacklib.Client

	shutdown     chan struct{}
	shutdownOnce sync.Once

	mu               sync.Mutex
	ports            map[string]*jacklib.Port
	closed           bool
	callbacksSet     bool
	midiOutRawBuffer unsafe.Pointer
}

func (j *realJackClient) SampleRate() uint32 {
	if j == nil || j.client == nil {
		return 0
	}
	return j.client.GetSampleRate()
}

func (j *realJackClient) BufferSize() uint32 {
	if j == nil || j.client == nil {
		return 0
	}
	return j.client.GetBufferSize()
}

func (j *realJackClient) RegisterPort(name, portType string, input bool) (JackPort, error) {
	if j == nil || j.client == nil {
		return JackPort{}, errors.New("JACK client is not open")
	}
	var jackType string
	switch portType {
	case JackPortTypeAudio:
		jackType = jacklib.DEFAULT_AUDIO_TYPE
	case JackPortTypeMIDI:
		jackType = jacklib.DEFAULT_MIDI_TYPE
	default:
		return JackPort{}, fmt.Errorf("unsupported JACK port type %q", portType)
	}
	flags := uint64(jacklib.PortIsOutput)
	if input {
		flags = uint64(jacklib.PortIsInput)
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return JackPort{}, errors.New("JACK client is closed")
	}
	if _, exists := j.ports[name]; exists {
		return JackPort{}, fmt.Errorf("JACK port %s is already registered", name)
	}
	port := j.client.PortRegister(name, jackType, flags, 0)
	if port == nil {
		return JackPort{}, fmt.Errorf("cannot register JACK port %s", name)
	}
	j.ports[name] = port
	return JackPort{Name: name, Type: portType, Input: input, native: port}, nil
}

func (j *realJackClient) UnregisterPort(port JackPort) error {
	if j == nil || j.client == nil {
		return errors.New("JACK client is not open")
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return errors.New("JACK client is closed")
	}
	registered, ok := j.ports[port.Name]
	if !ok {
		return nil
	}
	if code := j.client.PortUnregister(registered); code != 0 {
		return fmt.Errorf("cannot unregister JACK port %s: %w", port.Name, jacklib.StrError(code))
	}
	delete(j.ports, port.Name)
	return nil
}

// SetCallbacks installs the JACK callbacks. It must be called before Activate.
func (j *realJackClient) SetCallbacks(callbacks JackCallbacks) error {
	if j == nil || j.client == nil {
		return errors.New("JACK client is not open")
	}
	process := callbacks.Process
	if process == nil {
		process = func(uint32) int { return 0 }
	}
	bufferSize := callbacks.BufferSize
	if bufferSize == nil {
		bufferSize = func(uint32) int { return 0 }
	}
	sampleRate := callbacks.SampleRate
	if sampleRate == nil {
		sampleRate = func(uint32) int { return 0 }
	}
	xrun := callbacks.XRun
	if xrun == nil {
		xrun = func() int { return 0 }
	}
	if code := j.client.SetProcessCallback(process); code != 0 {
		return fmt.Errorf("cannot set the JACK process callback: %w", jacklib.StrError(code))
	}
	if code := j.client.SetBufferSizeCallback(bufferSize); code != 0 {
		return fmt.Errorf("cannot set the JACK buffer size callback: %w", jacklib.StrError(code))
	}
	if code := j.client.SetSampleRateCallback(sampleRate); code != 0 {
		return fmt.Errorf("cannot set the JACK sample rate callback: %w", jacklib.StrError(code))
	}
	if code := j.client.SetXRunCallback(xrun); code != 0 {
		return fmt.Errorf("cannot set the JACK xrun callback: %w", jacklib.StrError(code))
	}
	j.mu.Lock()
	j.callbacksSet = true
	j.mu.Unlock()
	return nil
}

func (j *realJackClient) Activate() error {
	if j == nil || j.client == nil {
		return errors.New("JACK client is not open")
	}
	j.mu.Lock()
	callbacksSet := j.callbacksSet
	j.mu.Unlock()
	if !callbacksSet {
		if err := j.SetCallbacks(JackCallbacks{}); err != nil {
			return err
		}
	}
	if code := j.client.Activate(); code != 0 {
		return fmt.Errorf("cannot activate the JACK client: %w", jacklib.StrError(code))
	}
	return nil
}

func (j *realJackClient) Deactivate() error {
	if j == nil || j.client == nil {
		return errors.New("JACK client is not open")
	}
	if code := bridgeDeactivate(j.client); code != 0 {
		return fmt.Errorf("cannot deactivate the JACK client: status %d", int(code))
	}
	return nil
}

func (j *realJackClient) Close() error {
	if j == nil || j.client == nil {
		return nil
	}
	j.mu.Lock()
	if j.closed {
		j.mu.Unlock()
		return nil
	}
	j.closed = true
	j.mu.Unlock()
	code := j.client.Close()
	j.shutdownOnce.Do(func() { close(j.shutdown) })
	if code != 0 {
		return fmt.Errorf("cannot close JACK client: %w", jacklib.StrError(code))
	}
	return nil
}

func (j *realJackClient) Shutdown() <-chan struct{} {
	if j == nil {
		ch := make(chan struct{})
		close(ch)
		return ch
	}
	return j.shutdown
}
