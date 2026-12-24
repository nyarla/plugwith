// Package config defines the PoC network process configurations, their
// defaults, validation rules, and command-line flag parsing.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/nyarla/plugwith/network/audio"
)

const (
	// DefaultControlPath is the control-plane WebSocket endpoint path.
	DefaultControlPath = "/v1/control"

	// DefaultCentralListenAddr is the default central-node WebSocket listen
	// address.
	DefaultCentralListenAddr = "127.0.0.1:7070"

	// DefaultCentralURL is the default control-plane endpoint used by the
	// execution node supervisor and the client.
	DefaultCentralURL = "ws://" + DefaultCentralListenAddr + DefaultControlPath

	// DefaultExecNodeID is the default execution-node supervisor node ID.
	DefaultExecNodeID = "exec-1"

	// DefaultClientNodeID is the default client node ID.
	DefaultClientNodeID = "client-1"

	// DefaultWorkerPath is the default worker executable name or path.
	DefaultWorkerPath = "plugwith-net-worker"

	// DefaultUDPHost is the default bind host for worker and client UDP
	// sockets.
	DefaultUDPHost = "127.0.0.1"

	// DefaultWorkerUDPPortMin and DefaultWorkerUDPPortMax are the default
	// UDP port range allocated to worker processes.
	DefaultWorkerUDPPortMin = 20000
	DefaultWorkerUDPPortMax = 20099

	// DefaultClientUDPPortMin and DefaultClientUDPPortMax are the default
	// UDP port range used by the client.
	DefaultClientUDPPortMin = 20100
	DefaultClientUDPPortMax = 20199

	// DefaultSampleRate is the default fixed PoC stream sample rate.
	DefaultSampleRate = audio.SampleRate

	// DefaultChannels is the default PoC stream channel count.
	DefaultChannels = audio.Channels

	// DefaultFramesPerPacket is the default number of audio frames per UDP
	// packet.
	DefaultFramesPerPacket = audio.FramesPerPacket
)

const (
	maxUint16 = 1<<16 - 1
	maxUint32 = 1<<32 - 1
)

var (
	// ErrInvalidConfig reports a configuration value that is structurally
	// invalid but does not fit a more specific error category.
	ErrInvalidConfig = errors.New("config: invalid configuration")

	// ErrMissingField reports a required configuration field that is absent
	// or empty.
	ErrMissingField = errors.New("config: missing required field")

	// ErrInvalidAddress reports an invalid or unresolvable listen, control,
	// or UDP bind address.
	ErrInvalidAddress = errors.New("config: invalid address")

	// ErrInvalidPortRange reports an invalid UDP port or port range.
	ErrInvalidPortRange = errors.New("config: invalid port range")

	// ErrInvalidAudio reports invalid audio stream parameters.
	ErrInvalidAudio = errors.New("config: invalid audio parameters")

	// ErrUnexpectedArgs reports unexpected positional command-line arguments.
	ErrUnexpectedArgs = errors.New("config: unexpected arguments")
)

// AudioConfig holds the PoC audio stream parameters. Zero-valued optional
// codec fields use the defaults from network/audio.
type AudioConfig struct {
	SampleRate      uint32
	Channels        uint16
	FramesPerPacket uint16
	// MaxPacketSize overrides audio.Config.MaxPacketSize when positive.
	MaxPacketSize int
	// Version overrides audio.Config.Version when non-zero.
	Version uint8
	// Magic overrides audio.Config.Magic when non-empty.
	Magic string
}

// UDPConfig holds the UDP bind host and inclusive port range for a process.
type UDPConfig struct {
	BindHost string
	PortMin  uint16
	PortMax  uint16
}

// CentralConfig configures the central node process.
type CentralConfig struct {
	ListenAddr string
	Audio      AudioConfig
}

// ExecConfig configures the execution-node supervisor process.
type ExecConfig struct {
	CentralURL  string
	NodeID      string
	WorkerPath  string
	PluginPaths []string
	UDP         UDPConfig
	Audio       AudioConfig
}

// WorkerConfig configures a worker process.
type WorkerConfig struct {
	PluginPath    string
	UDP           UDPConfig
	Audio         AudioConfig
	MaxFrameBytes int
}

// ClientConfig configures the client process. The control-selection fields
// (PluginPath, PluginID, TargetNodeID, Duration) are optional in the base
// configuration and are consumed by the NET-014 client control sequence.
type ClientConfig struct {
	CentralURL   string
	NodeID       string
	UDP          UDPConfig
	Audio        AudioConfig
	PluginPath   string
	PluginID     string
	TargetNodeID string
	Duration     time.Duration
	// OutputPath, when non-empty, is the file to write the final client
	// pseudo output JSON snapshot to.
	OutputPath string
}

// DefaultAudioConfig returns the default PoC audio parameters.
func DefaultAudioConfig() AudioConfig {
	cfg := audio.DefaultConfig()
	return AudioConfig{
		SampleRate:      cfg.SampleRate,
		Channels:        cfg.Channels,
		FramesPerPacket: cfg.FramesPerPacket,
	}
}

// DefaultWorkerUDPConfig returns the default UDP bind configuration for
// worker processes.
func DefaultWorkerUDPConfig() UDPConfig {
	return UDPConfig{
		BindHost: DefaultUDPHost,
		PortMin:  DefaultWorkerUDPPortMin,
		PortMax:  DefaultWorkerUDPPortMax,
	}
}

// DefaultClientUDPConfig returns the default UDP bind configuration for the
// client process.
func DefaultClientUDPConfig() UDPConfig {
	return UDPConfig{
		BindHost: DefaultUDPHost,
		PortMin:  DefaultClientUDPPortMin,
		PortMax:  DefaultClientUDPPortMax,
	}
}

// DefaultCentralConfig returns the central node defaults.
func DefaultCentralConfig() CentralConfig {
	return CentralConfig{
		ListenAddr: DefaultCentralListenAddr,
		Audio:      DefaultAudioConfig(),
	}
}

// DefaultExecConfig returns the execution-node supervisor defaults. The
// plugin allowlist is empty and must be supplied with at least one -plugin
// flag before the configuration is valid.
func DefaultExecConfig() ExecConfig {
	return ExecConfig{
		CentralURL: DefaultCentralURL,
		NodeID:     DefaultExecNodeID,
		WorkerPath: DefaultWorkerPath,
		UDP:        DefaultWorkerUDPConfig(),
		Audio:      DefaultAudioConfig(),
	}
}

// DefaultWorkerConfig returns the worker defaults. PluginPath is empty and
// must be supplied before the configuration is valid.
func DefaultWorkerConfig() WorkerConfig {
	return WorkerConfig{
		UDP:   DefaultWorkerUDPConfig(),
		Audio: DefaultAudioConfig(),
	}
}

// DefaultClientConfig returns the client defaults.
func DefaultClientConfig() ClientConfig {
	return ClientConfig{
		CentralURL: DefaultCentralURL,
		NodeID:     DefaultClientNodeID,
		UDP:        DefaultClientUDPConfig(),
		Audio:      DefaultAudioConfig(),
	}
}

// Validate checks the audio stream parameters against the UDP audio codec
// constraints.
func (a AudioConfig) Validate() error {
	cfg := audio.DefaultConfig()
	cfg.SampleRate = a.SampleRate
	cfg.Channels = a.Channels
	cfg.FramesPerPacket = a.FramesPerPacket
	if a.MaxPacketSize < 0 {
		return fmt.Errorf("%w: max-packet-size must not be negative", ErrInvalidAudio)
	}
	if a.MaxPacketSize > 0 {
		cfg.MaxPacketSize = a.MaxPacketSize
	}
	if a.Version != 0 {
		cfg.Version = a.Version
	}
	if a.Magic != "" {
		cfg.Magic = a.Magic
	}
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidAudio, err)
	}
	return nil
}

// Validate checks the UDP bind host and port range.
func (u UDPConfig) Validate() error {
	if strings.TrimSpace(u.BindHost) == "" {
		return fmt.Errorf("%w: udp host is required", ErrMissingField)
	}
	if u.BindHost != strings.TrimSpace(u.BindHost) ||
		strings.ContainsAny(u.BindHost, "\x00\r\n") {
		return fmt.Errorf("%w: udp host %q is malformed", ErrInvalidAddress, u.BindHost)
	}
	if u.PortMin == 0 || u.PortMax == 0 {
		return fmt.Errorf("%w: udp ports must be between 1 and 65535", ErrInvalidPortRange)
	}
	if u.PortMin > u.PortMax {
		return fmt.Errorf("%w: udp port min %d exceeds max %d", ErrInvalidPortRange, u.PortMin, u.PortMax)
	}
	if err := resolveUDPHost(u.BindHost, u.PortMin); err != nil {
		return fmt.Errorf("%w: udp host %q is not resolvable: %v", ErrInvalidAddress, u.BindHost, err)
	}
	return nil
}

// Validate checks the central-node configuration.
func (c CentralConfig) Validate() error {
	if err := validateListenAddr(c.ListenAddr); err != nil {
		return err
	}
	if err := c.Audio.Validate(); err != nil {
		return err
	}
	return nil
}

// Validate checks the execution-node supervisor configuration.
func (e ExecConfig) Validate() error {
	if err := validateControlURL(e.CentralURL); err != nil {
		return err
	}
	if err := validateRequiredID("node-id", e.NodeID); err != nil {
		return err
	}
	if err := validateRequiredPath("worker", e.WorkerPath); err != nil {
		return err
	}
	if len(e.PluginPaths) == 0 {
		return fmt.Errorf("%w: at least one plugin path is required", ErrMissingField)
	}
	for i, path := range e.PluginPaths {
		if err := validateRequiredPath(fmt.Sprintf("plugin[%d]", i), path); err != nil {
			return err
		}
	}
	if err := e.UDP.Validate(); err != nil {
		return err
	}
	if err := e.Audio.Validate(); err != nil {
		return err
	}
	return nil
}

// Validate checks the worker configuration.
func (w WorkerConfig) Validate() error {
	if err := validateRequiredPath("plugin", w.PluginPath); err != nil {
		return err
	}
	if w.MaxFrameBytes < 0 {
		return fmt.Errorf("%w: max-frame-bytes must not be negative", ErrInvalidConfig)
	}
	if err := w.UDP.Validate(); err != nil {
		return err
	}
	if err := w.Audio.Validate(); err != nil {
		return err
	}
	return nil
}

// Validate checks the client configuration.
func (c ClientConfig) Validate() error {
	if err := validateControlURL(c.CentralURL); err != nil {
		return err
	}
	if err := validateRequiredID("node-id", c.NodeID); err != nil {
		return err
	}
	if err := c.UDP.Validate(); err != nil {
		return err
	}
	if err := c.Audio.Validate(); err != nil {
		return err
	}
	if c.PluginPath != "" {
		if err := validateRequiredPath("plugin", c.PluginPath); err != nil {
			return err
		}
	}
	if c.PluginID != "" {
		if err := validateRequiredID("plugin-id", c.PluginID); err != nil {
			return err
		}
	}
	if c.TargetNodeID != "" {
		if err := validateRequiredID("target-node-id", c.TargetNodeID); err != nil {
			return err
		}
	}
	if c.Duration < 0 {
		return fmt.Errorf("%w: duration must not be negative", ErrInvalidConfig)
	}
	if c.OutputPath != "" {
		if err := validateRequiredPath("output", c.OutputPath); err != nil {
			return err
		}
	}
	return nil
}

func validateRequiredID(field, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%w: %s is required", ErrMissingField, field)
	}
	if strings.ContainsAny(value, "\x00\r\n") {
		return fmt.Errorf("%w: %s is malformed", ErrInvalidConfig, field)
	}
	return nil
}

func validateRequiredPath(field, path string) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("%w: %s path is required", ErrMissingField, field)
	}
	if strings.ContainsRune(path, 0) {
		return fmt.Errorf("%w: %s path contains NUL", ErrInvalidConfig, field)
	}
	return nil
}

func validateListenAddr(addr string) error {
	if strings.TrimSpace(addr) == "" {
		return fmt.Errorf("%w: listen address is required", ErrMissingField)
	}
	if addr != strings.TrimSpace(addr) {
		return fmt.Errorf("%w: listen address %q contains leading or trailing whitespace", ErrInvalidAddress, addr)
	}
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("%w: listen address %q: %v", ErrInvalidAddress, addr, err)
	}
	if host == "" {
		return fmt.Errorf("%w: listen address %q requires a host", ErrInvalidAddress, addr)
	}
	port, err := parsePort(portText)
	if err != nil {
		return fmt.Errorf("%w: listen address %q: %v", ErrInvalidAddress, addr, err)
	}
	if _, err := net.ResolveTCPAddr("tcp", net.JoinHostPort(host, strconv.Itoa(int(port)))); err != nil {
		return fmt.Errorf("%w: listen address %q is not resolvable: %v", ErrInvalidAddress, addr, err)
	}
	return nil
}

func validateControlURL(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return fmt.Errorf("%w: central URL is required", ErrMissingField)
	}
	if raw != strings.TrimSpace(raw) {
		return fmt.Errorf("%w: central URL %q contains leading or trailing whitespace", ErrInvalidAddress, raw)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%w: central URL %q: %v", ErrInvalidAddress, raw, err)
	}
	if u.Scheme != "ws" && u.Scheme != "wss" {
		return fmt.Errorf("%w: central URL %q must use ws or wss", ErrInvalidAddress, raw)
	}
	if u.User != nil {
		return fmt.Errorf("%w: central URL %q must not contain user info", ErrInvalidAddress, raw)
	}
	if u.Host == "" {
		return fmt.Errorf("%w: central URL %q requires a host and port", ErrInvalidAddress, raw)
	}
	if u.Path != DefaultControlPath {
		return fmt.Errorf("%w: central URL %q must use path %s", ErrInvalidAddress, raw, DefaultControlPath)
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return fmt.Errorf("%w: central URL %q must not contain a query or fragment", ErrInvalidAddress, raw)
	}
	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("%w: central URL %q requires a host", ErrInvalidAddress, raw)
	}
	portText := u.Port()
	if portText == "" {
		return fmt.Errorf("%w: central URL %q requires an explicit port", ErrInvalidAddress, raw)
	}
	port, err := parsePort(portText)
	if err != nil {
		return fmt.Errorf("%w: central URL %q: %v", ErrInvalidAddress, raw, err)
	}
	if _, err := net.ResolveTCPAddr("tcp", net.JoinHostPort(host, strconv.Itoa(int(port)))); err != nil {
		return fmt.Errorf("%w: central URL %q is not resolvable: %v", ErrInvalidAddress, raw, err)
	}
	return nil
}

func parsePort(text string) (uint16, error) {
	if text == "" {
		return 0, errors.New("port is missing")
	}
	value, err := strconv.ParseUint(text, 10, 16)
	if err != nil || value == 0 {
		return 0, errors.New("port must be an integer between 1 and 65535")
	}
	return uint16(value), nil
}

func resolveUDPHost(host string, port uint16) error {
	_, err := net.ResolveUDPAddr("udp", net.JoinHostPort(host, strconv.Itoa(int(port))))
	return err
}
