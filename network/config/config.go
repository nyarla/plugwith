// Package config defines the PoC network process configurations, their
// defaults, validation rules, and command-line flag parsing.
package config

import (
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/nyarla/plugwith/logging"
	"github.com/nyarla/plugwith/network/audio"
)

const (
	// DefaultControlPath is the control-plane WebSocket endpoint path.
	DefaultControlPath = "/v1/control"

	// DefaultDaemonListenAddr is the default daemon WebSocket listen
	// address.
	DefaultDaemonListenAddr = "127.0.0.1:7070"

	// DefaultDaemonURL is the default control-plane endpoint used by the
	// agent and the control client.
	DefaultDaemonURL = "ws://" + DefaultDaemonListenAddr + DefaultControlPath

	// DefaultAgentNodeID is the default agent node ID.
	DefaultAgentNodeID = "agent-1"

	// DefaultCtlNodeID is the default control client node ID.
	DefaultCtlNodeID = "ctl-1"

	// DefaultJackNodeID is the default pwnet-jack control client node ID.
	DefaultJackNodeID = "pwnet-jack-1"

	// DefaultJackName is the default JACK client name used by pwnet-jack.
	DefaultJackName = "pwnet-jack"

	// DefaultPluginHostPath is the default plugin host executable name or path.
	DefaultPluginHostPath = "pwnet-plugin-host"

	// DefaultUDPHost is the default bind host for plugin host and control client UDP
	// sockets.
	DefaultUDPHost = "127.0.0.1"

	// DefaultPluginHostUDPPortMin and DefaultPluginHostUDPPortMax are the default
	// UDP port range allocated to plugin host processes.
	DefaultPluginHostUDPPortMin = 20000
	DefaultPluginHostUDPPortMax = 20099

	// DefaultCtlUDPPortMin and DefaultCtlUDPPortMax are the default
	// UDP port range used by the control client.
	DefaultCtlUDPPortMin = 20100
	DefaultCtlUDPPortMax = 20199

	// DefaultJackUDPPortMin and DefaultJackUDPPortMax are the default
	// UDP port range used by pwnet-jack. It is kept separate from the
	// pwnetctl range so both clients can run on the same host.
	DefaultJackUDPPortMin = 20200
	DefaultJackUDPPortMax = 20299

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

// DaemonConfig configures the daemon process.
type DaemonConfig struct {
	ListenAddr string
	Audio      AudioConfig
	// Logging selects the daemon log level and destination. Logging is
	// configured with PWNET_DAEMON_LOG_* (falling back to PWNET_LOG_* and
	// PLUGWITH_LOG_*) and the -log-level / -log-file flags.
	Logging logging.Config
}

// AgentConfig configures the agent process.
type AgentConfig struct {
	DaemonURL      string
	NodeID         string
	PluginHostPath string
	PluginPaths    []string
	UDP            UDPConfig
	Audio          AudioConfig
	// Logging selects the agent log level and destination. Logging is
	// configured with PWNET_AGENT_LOG_* (falling back to PWNET_LOG_* and
	// PLUGWITH_LOG_*) and the -log-level / -log-file flags.
	Logging logging.Config
}

// PluginHostConfig configures a plugin host process.
type PluginHostConfig struct {
	PluginPath string
	// PluginFormat optionally specifies the default plugin format (vst2, vst3,
	// or clap) used when instance.create omits a plugin selection. Empty lets
	// the loader detect the format from PluginPath.
	PluginFormat string
	// PluginID optionally specifies the default VST3/CLAP plugin ID used when
	// instance.create omits a plugin selection. It must be empty for vst2.
	PluginID      string
	UDP           UDPConfig
	Audio         AudioConfig
	MaxFrameBytes int
	// Logging selects the plugin host log level and destination. Logging is
	// configured with PWNET_PLUGIN_HOST_LOG_* (falling back to PWNET_LOG_* and
	// PLUGWITH_LOG_*) and the -log-level / -log-file flags.
	Logging logging.Config
}

// ParamSetting is one normalized parameter assignment applied by the control
// client before a stream starts. Exactly one of Index and ParameterID selects
// the parameter.
type ParamSetting struct {
	Index       *int
	ParameterID string
	Value       float64
}

func (p ParamSetting) validate(field string) error {
	if p.Index == nil && p.ParameterID == "" {
		return fmt.Errorf("%w: %s requires index or parameterId", ErrInvalidConfig, field)
	}
	if p.Index != nil && *p.Index < 0 {
		return fmt.Errorf("%w: %s index must not be negative", ErrInvalidConfig, field)
	}
	if p.ParameterID != "" && !validParameterID(p.ParameterID) {
		return fmt.Errorf("%w: %s parameterId %q is invalid", ErrInvalidConfig, field, p.ParameterID)
	}
	if math.IsNaN(p.Value) || math.IsInf(p.Value, 0) || p.Value < 0 || p.Value > 1 {
		return fmt.Errorf("%w: %s value must be finite and between 0 and 1", ErrInvalidConfig, field)
	}
	return nil
}

func validParameterID(id string) bool {
	prefix, value, ok := strings.Cut(id, ":")
	if !ok || (prefix != "index" && prefix != "id") || value == "" {
		return false
	}
	if len(value) > 1 && value[0] == '0' {
		return false
	}
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return false
		}
	}
	_, err := strconv.ParseUint(value, 10, 32)
	return err == nil
}

func parseParamSetting(text string) (ParamSetting, error) {
	selector, rawValue, ok := strings.Cut(text, "=")
	if !ok || strings.TrimSpace(selector) == "" || strings.TrimSpace(rawValue) == "" {
		return ParamSetting{}, fmt.Errorf("%w: param %q must be <parameterId>=<value>", ErrInvalidConfig, text)
	}
	value, err := strconv.ParseFloat(rawValue, 64)
	if err != nil {
		return ParamSetting{}, fmt.Errorf("%w: param %q has invalid value", ErrInvalidConfig, text)
	}
	setting := ParamSetting{Value: value}
	prefix, number, isIndex := strings.Cut(selector, ":")
	if isIndex && prefix == "index" {
		parsed, err := strconv.ParseUint(number, 10, 32)
		if err != nil || int(parsed) > maxIntValue() {
			return ParamSetting{}, fmt.Errorf("%w: param %q has invalid index", ErrInvalidConfig, text)
		}
		index := int(parsed)
		setting.Index = &index
	} else {
		setting.ParameterID = selector
	}
	if err := setting.validate("param"); err != nil {
		return ParamSetting{}, fmt.Errorf("%w (param %q)", err, text)
	}
	return setting, nil
}

func maxIntValue() int {
	return int(^uint(0) >> 1)
}

// CtlConfig configures the control client process. The control-selection fields
// (PluginPath, PluginID, PluginFormat, TargetNodeID, Duration) are optional in
// the base configuration and are consumed by the control client control
// sequence.
type CtlConfig struct {
	DaemonURL  string
	NodeID     string
	UDP        UDPConfig
	Audio      AudioConfig
	PluginPath string
	PluginID   string
	// PluginFormat optionally specifies the plugin format (vst2, vst3, or
	// clap). Empty lets the daemon resolve it from the agent catalog after
	// local format detection when possible.
	PluginFormat string
	TargetNodeID string
	Duration     time.Duration
	// Params are explicit parameter assignments applied after instance.create
	// and before the stream starts.
	Params []ParamSetting
	// ListParams requests the instance parameter list and prints it to stdout
	// after instance.create and before applying Params.
	ListParams bool
	// LogParamChanges writes event.param_changed notifications to stderr
	// while a stream is kept open. The default is false so successful PoC runs
	// keep stderr empty even when the plugin emits parameter changes.
	LogParamChanges bool
	// OutputPath, when non-empty, is the file to write the final control client
	// pseudo output JSON snapshot to.
	OutputPath string
}

// JackConfig configures the pwnet-jack JACK bridge client process. The
// session sample rate is taken from the JACK server at startup, so
// FramesPerPacket only describes the stream packet size and is validated
// against the default UDP MTU here (the actual channel count is validated by
// connection.create once the plugin instance is known).
type JackConfig struct {
	DaemonURL    string
	NodeID       string
	TargetNodeID string
	PluginPath   string
	PluginID     string
	PluginFormat string
	Name         string
	UDP          UDPConfig
	// FramesPerPacket is the stream packet frame count and instance.create
	// requested processing block size.
	FramesPerPacket uint16
	// Params are explicit parameter assignments applied after instance.create
	// and before streams start.
	Params []ParamSetting
	// Logging selects the pwnet-jack log level and destination. Logging is
	// configured with PWNET_JACK_LOG_* (falling back to PWNET_LOG_* and
	// PLUGWITH_LOG_*) and the -log-level / -log-file flags.
	Logging logging.Config
	// Debug is the -debug flag alias for debug logging.
	Debug bool
	// Version is the -version flag; it prints the version and exits without
	// loading a plugin.
	Version bool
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

// DefaultPluginHostUDPConfig returns the default UDP bind configuration for
// plugin host processes.
func DefaultPluginHostUDPConfig() UDPConfig {
	return UDPConfig{
		BindHost: DefaultUDPHost,
		PortMin:  DefaultPluginHostUDPPortMin,
		PortMax:  DefaultPluginHostUDPPortMax,
	}
}

// DefaultCtlUDPConfig returns the default UDP bind configuration for the
// control client process.
func DefaultCtlUDPConfig() UDPConfig {
	return UDPConfig{
		BindHost: DefaultUDPHost,
		PortMin:  DefaultCtlUDPPortMin,
		PortMax:  DefaultCtlUDPPortMax,
	}
}

// DefaultJackUDPConfig returns the default UDP bind configuration for
// pwnet-jack.
func DefaultJackUDPConfig() UDPConfig {
	return UDPConfig{
		BindHost: DefaultUDPHost,
		PortMin:  DefaultJackUDPPortMin,
		PortMax:  DefaultJackUDPPortMax,
	}
}

// DefaultDaemonConfig returns the daemon defaults.
func DefaultDaemonConfig() DaemonConfig {
	return DaemonConfig{
		ListenAddr: DefaultDaemonListenAddr,
		Audio:      DefaultAudioConfig(),
		Logging:    logging.DefaultConfig(),
	}
}

// DefaultAgentConfig returns the agent defaults. The
// plugin allowlist is empty and must be supplied with at least one -plugin
// flag before the configuration is valid.
func DefaultAgentConfig() AgentConfig {
	return AgentConfig{
		DaemonURL:      DefaultDaemonURL,
		NodeID:         DefaultAgentNodeID,
		PluginHostPath: DefaultPluginHostPath,
		UDP:            DefaultPluginHostUDPConfig(),
		Audio:          DefaultAudioConfig(),
		Logging:        logging.DefaultConfig(),
	}
}

// DefaultPluginHostConfig returns the plugin host defaults. PluginPath is empty and
// must be supplied before the configuration is valid.
func DefaultPluginHostConfig() PluginHostConfig {
	return PluginHostConfig{
		UDP:     DefaultPluginHostUDPConfig(),
		Audio:   DefaultAudioConfig(),
		Logging: logging.DefaultConfig(),
	}
}

// DefaultCtlConfig returns the control client defaults.
func DefaultCtlConfig() CtlConfig {
	return CtlConfig{
		DaemonURL: DefaultDaemonURL,
		NodeID:    DefaultCtlNodeID,
		UDP:       DefaultCtlUDPConfig(),
		Audio:     DefaultAudioConfig(),
	}
}

// DefaultJackConfig returns the pwnet-jack defaults. PluginPath and PluginID
// are empty and one of them must be supplied before the configuration is
// valid.
func DefaultJackConfig() JackConfig {
	return JackConfig{
		DaemonURL:       DefaultDaemonURL,
		NodeID:          DefaultJackNodeID,
		Name:            DefaultJackName,
		UDP:             DefaultJackUDPConfig(),
		FramesPerPacket: DefaultFramesPerPacket,
		Logging:         logging.DefaultConfig(),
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

// Validate checks the daemon configuration.
func (c DaemonConfig) Validate() error {
	if err := validateListenAddr(c.ListenAddr); err != nil {
		return err
	}
	if err := c.Audio.Validate(); err != nil {
		return err
	}
	if !c.Logging.Level.Valid() {
		return fmt.Errorf("%w: log level %d is invalid", ErrInvalidConfig, int(c.Logging.Level))
	}
	return nil
}

// Validate checks the agent configuration.
func (e AgentConfig) Validate() error {
	if err := validateControlURL(e.DaemonURL); err != nil {
		return err
	}
	if err := validateRequiredID("node-id", e.NodeID); err != nil {
		return err
	}
	if err := validateRequiredPath("plugin host", e.PluginHostPath); err != nil {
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
	if !e.Logging.Level.Valid() {
		return fmt.Errorf("%w: log level %d is invalid", ErrInvalidConfig, int(e.Logging.Level))
	}
	return nil
}

// Validate checks the plugin host configuration.
func (w PluginHostConfig) Validate() error {
	if err := validateRequiredPath("plugin", w.PluginPath); err != nil {
		return err
	}
	if w.PluginFormat != "" {
		switch w.PluginFormat {
		case "vst2", "vst3", "clap":
		default:
			return fmt.Errorf("%w: plugin-format %q must be vst2, vst3, or clap", ErrInvalidConfig, w.PluginFormat)
		}
	}
	if w.PluginFormat == "vst2" && w.PluginID != "" {
		return fmt.Errorf("%w: plugin-id is not allowed for vst2", ErrInvalidConfig)
	}
	if w.PluginID != "" {
		if err := validateRequiredID("plugin-id", w.PluginID); err != nil {
			return err
		}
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
	if !w.Logging.Level.Valid() {
		return fmt.Errorf("%w: log level %d is invalid", ErrInvalidConfig, int(w.Logging.Level))
	}
	return nil
}

// Validate checks the control client configuration.
func (c CtlConfig) Validate() error {
	if err := validateControlURL(c.DaemonURL); err != nil {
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
	switch c.PluginFormat {
	case "", "vst2", "vst3", "clap":
	default:
		return fmt.Errorf("%w: format %q must be vst2, vst3, or clap", ErrInvalidConfig, c.PluginFormat)
	}
	if c.PluginFormat == "vst2" && c.PluginID != "" {
		return fmt.Errorf("%w: plugin-id is not allowed for vst2", ErrInvalidConfig)
	}
	if c.TargetNodeID != "" {
		if err := validateRequiredID("target-node-id", c.TargetNodeID); err != nil {
			return err
		}
	}
	if c.Duration < 0 {
		return fmt.Errorf("%w: duration must not be negative", ErrInvalidConfig)
	}
	for i, param := range c.Params {
		if err := param.validate(fmt.Sprintf("params[%d]", i)); err != nil {
			return err
		}
	}
	if c.OutputPath != "" {
		if err := validateRequiredPath("output", c.OutputPath); err != nil {
			return err
		}
	}
	return nil
}

// Validate checks the pwnet-jack configuration.
func (j JackConfig) Validate() error {
	if err := validateControlURL(j.DaemonURL); err != nil {
		return err
	}
	if err := validateRequiredID("node-id", j.NodeID); err != nil {
		return err
	}
	if j.TargetNodeID != "" {
		if err := validateRequiredID("target-node-id", j.TargetNodeID); err != nil {
			return err
		}
	}
	if strings.TrimSpace(j.PluginPath) == "" && strings.TrimSpace(j.PluginID) == "" {
		return fmt.Errorf("%w: plugin or plugin-id is required", ErrMissingField)
	}
	if j.PluginPath != "" {
		if err := validateRequiredPath("plugin", j.PluginPath); err != nil {
			return err
		}
	}
	if j.PluginID != "" {
		if err := validateRequiredID("plugin-id", j.PluginID); err != nil {
			return err
		}
	}
	switch j.PluginFormat {
	case "", "vst2", "vst3", "clap":
	default:
		return fmt.Errorf("%w: format %q must be vst2, vst3, or clap", ErrInvalidConfig, j.PluginFormat)
	}
	if j.PluginFormat == "vst2" && j.PluginID != "" {
		return fmt.Errorf("%w: plugin-id is not allowed for vst2", ErrInvalidConfig)
	}
	if err := validateRequiredID("name", j.Name); err != nil {
		return err
	}
	if err := j.UDP.Validate(); err != nil {
		return err
	}
	if j.FramesPerPacket == 0 {
		return fmt.Errorf("%w: frames-per-packet must be positive", ErrInvalidAudio)
	}
	audioCfg := AudioConfig{
		SampleRate:      DefaultSampleRate,
		Channels:        1,
		FramesPerPacket: j.FramesPerPacket,
	}
	if err := audioCfg.Validate(); err != nil {
		return fmt.Errorf("%w: frames-per-packet %d: %v", ErrInvalidAudio, j.FramesPerPacket, err)
	}
	for i, param := range j.Params {
		if err := param.validate(fmt.Sprintf("params[%d]", i)); err != nil {
			return err
		}
	}
	if !j.Logging.Level.Valid() {
		return fmt.Errorf("%w: log level %d is invalid", ErrInvalidConfig, int(j.Logging.Level))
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
		return fmt.Errorf("%w: daemon URL is required", ErrMissingField)
	}
	if raw != strings.TrimSpace(raw) {
		return fmt.Errorf("%w: daemon URL %q contains leading or trailing whitespace", ErrInvalidAddress, raw)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%w: daemon URL %q: %v", ErrInvalidAddress, raw, err)
	}
	if u.Scheme != "ws" && u.Scheme != "wss" {
		return fmt.Errorf("%w: daemon URL %q must use ws or wss", ErrInvalidAddress, raw)
	}
	if u.User != nil {
		return fmt.Errorf("%w: daemon URL %q must not contain user info", ErrInvalidAddress, raw)
	}
	if u.Host == "" {
		return fmt.Errorf("%w: daemon URL %q requires a host and port", ErrInvalidAddress, raw)
	}
	if u.Path != DefaultControlPath {
		return fmt.Errorf("%w: daemon URL %q must use path %s", ErrInvalidAddress, raw, DefaultControlPath)
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return fmt.Errorf("%w: daemon URL %q must not contain a query or fragment", ErrInvalidAddress, raw)
	}
	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("%w: daemon URL %q requires a host", ErrInvalidAddress, raw)
	}
	portText := u.Port()
	if portText == "" {
		return fmt.Errorf("%w: daemon URL %q requires an explicit port", ErrInvalidAddress, raw)
	}
	port, err := parsePort(portText)
	if err != nil {
		return fmt.Errorf("%w: daemon URL %q: %v", ErrInvalidAddress, raw, err)
	}
	if _, err := net.ResolveTCPAddr("tcp", net.JoinHostPort(host, strconv.Itoa(int(port)))); err != nil {
		return fmt.Errorf("%w: daemon URL %q is not resolvable: %v", ErrInvalidAddress, raw, err)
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
