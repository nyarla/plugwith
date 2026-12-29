package pwnetjack

import (
	"errors"
	"fmt"
	"sync"

	jacklib "github.com/xthexder/go-jack"
)

const (
	// JackPortTypeAudio and JackPortTypeMIDI identify the JACK port types
	// registered by pwnet-jack.
	JackPortTypeAudio = "audio"
	JackPortTypeMIDI  = "midi"
)

// JackPort describes one registered JACK port. It is a value type so tests
// and the real go-jack wrapper can use the same interface.
type JackPort struct {
	Name  string
	Type  string
	Input bool
}

// Jack is the thin JACK dependency used by pwnet-jack. PWN-402 extends the
// process-callback side of this interface; PWN-401 only needs client setup,
// sample-rate discovery, port registration and lifecycle handling.
type Jack interface {
	SampleRate() uint32
	BufferSize() uint32
	RegisterPort(name, portType string, input bool) (JackPort, error)
	UnregisterPort(port JackPort) error
	Activate() error
	Close() error
	Shutdown() <-chan struct{}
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

	mu     sync.Mutex
	ports  map[string]*jacklib.Port
	closed bool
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
	return JackPort{Name: name, Type: portType, Input: input}, nil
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

func (j *realJackClient) Activate() error {
	if j == nil || j.client == nil {
		return errors.New("JACK client is not open")
	}
	// PWN-401 registers the ports and activates the client. PWN-402 replaces
	// these placeholder callbacks with the real audio/MIDI bridge.
	if code := j.client.SetProcessCallback(func(uint32) int { return 0 }); code != 0 {
		return fmt.Errorf("cannot set the JACK process callback: %w", jacklib.StrError(code))
	}
	if code := j.client.SetBufferSizeCallback(func(uint32) int { return 0 }); code != 0 {
		return fmt.Errorf("cannot set the JACK buffer size callback: %w", jacklib.StrError(code))
	}
	if code := j.client.SetSampleRateCallback(func(uint32) int { return 0 }); code != 0 {
		return fmt.Errorf("cannot set the JACK sample rate callback: %w", jacklib.StrError(code))
	}
	if code := j.client.SetXRunCallback(func() int { return 0 }); code != 0 {
		return fmt.Errorf("cannot set the JACK xrun callback: %w", jacklib.StrError(code))
	}
	if code := j.client.Activate(); code != 0 {
		return fmt.Errorf("cannot activate the JACK client: %w", jacklib.StrError(code))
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
