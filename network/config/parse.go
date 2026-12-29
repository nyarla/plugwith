package config

import (
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/nyarla/plugwith/logging"
)

const (
	daemonLogEnvPrefix     = "PWNET_DAEMON"
	agentLogEnvPrefix      = "PWNET_AGENT"
	pluginHostLogEnvPrefix = "PWNET_PLUGIN_HOST"
	jackLogEnvPrefix       = "PWNET_JACK"
	pwnetLogEnvPrefix      = "PWNET"
)

func loggingEnvPrefixes(commandPrefix string) []string {
	return []string{commandPrefix, pwnetLogEnvPrefix, logging.EnvPrefix}
}

func resolveLoggingEnvError(fs *flag.FlagSet, envErr error) error {
	if envErr == nil || logging.FlagProvided(fs, logging.FlagLevel) {
		return nil
	}
	return envErr
}

type audioFlags struct {
	sampleRate      uint64
	channels        uint64
	framesPerPacket uint64
	maxPacketSize   uint64
	version         uint64
	magic           string
}

func registerAudioFlags(fs *flag.FlagSet, defaults AudioConfig) *audioFlags {
	f := &audioFlags{
		sampleRate:      uint64(defaults.SampleRate),
		channels:        uint64(defaults.Channels),
		framesPerPacket: uint64(defaults.FramesPerPacket),
	}
	fs.Uint64Var(&f.sampleRate, "sample-rate", f.sampleRate, "audio sample rate in Hz")
	fs.Uint64Var(&f.channels, "channels", f.channels, "audio channel count")
	fs.Uint64Var(&f.framesPerPacket, "frames-per-packet", f.framesPerPacket, "audio frames per UDP packet")
	var defaultMaxPacketSize uint64
	if defaults.MaxPacketSize > 0 {
		defaultMaxPacketSize = uint64(defaults.MaxPacketSize)
	}
	fs.Uint64Var(&f.maxPacketSize, "max-packet-size", defaultMaxPacketSize, "maximum UDP audio packet size in bytes (0 uses the codec default)")
	fs.Uint64Var(&f.version, "packet-version", uint64(defaults.Version), "UDP audio packet format version (0 uses the codec default)")
	fs.StringVar(&f.magic, "magic", defaults.Magic, "UDP audio packet magic (empty uses the codec default)")
	return f
}

func (f *audioFlags) config() (AudioConfig, error) {
	if f.sampleRate > maxUint32 {
		return AudioConfig{}, fmt.Errorf("%w: sample-rate %d exceeds %d", ErrInvalidAudio, f.sampleRate, maxUint32)
	}
	if f.channels > maxUint16 {
		return AudioConfig{}, fmt.Errorf("%w: channels %d exceeds %d", ErrInvalidAudio, f.channels, maxUint16)
	}
	if f.framesPerPacket > maxUint16 {
		return AudioConfig{}, fmt.Errorf("%w: frames-per-packet %d exceeds %d", ErrInvalidAudio, f.framesPerPacket, maxUint16)
	}
	if f.maxPacketSize > uint64(maxInt()) {
		return AudioConfig{}, fmt.Errorf("%w: max-packet-size %d exceeds %d", ErrInvalidAudio, f.maxPacketSize, maxInt())
	}
	if f.version > 0xff {
		return AudioConfig{}, fmt.Errorf("%w: packet-version %d exceeds 255", ErrInvalidAudio, f.version)
	}
	return AudioConfig{
		SampleRate:      uint32(f.sampleRate),
		Channels:        uint16(f.channels),
		FramesPerPacket: uint16(f.framesPerPacket),
		MaxPacketSize:   int(f.maxPacketSize),
		Version:         uint8(f.version),
		Magic:           f.magic,
	}, nil
}

func maxInt() int {
	return int(^uint(0) >> 1)
}

type udpFlags struct {
	bindHost string
	portMin  uint64
	portMax  uint64
}

func registerUDPFlags(fs *flag.FlagSet, defaults UDPConfig) *udpFlags {
	f := &udpFlags{
		bindHost: defaults.BindHost,
		portMin:  uint64(defaults.PortMin),
		portMax:  uint64(defaults.PortMax),
	}
	fs.StringVar(&f.bindHost, "udp-host", f.bindHost, "UDP bind host")
	fs.Uint64Var(&f.portMin, "udp-port-min", f.portMin, "minimum UDP port")
	fs.Uint64Var(&f.portMax, "udp-port-max", f.portMax, "maximum UDP port")
	return f
}

func (f *udpFlags) config() (UDPConfig, error) {
	if f.portMin > maxUint16 {
		return UDPConfig{}, fmt.Errorf("%w: udp-port-min %d exceeds %d", ErrInvalidPortRange, f.portMin, maxUint16)
	}
	if f.portMax > maxUint16 {
		return UDPConfig{}, fmt.Errorf("%w: udp-port-max %d exceeds %d", ErrInvalidPortRange, f.portMax, maxUint16)
	}
	return UDPConfig{
		BindHost: f.bindHost,
		PortMin:  uint16(f.portMin),
		PortMax:  uint16(f.portMax),
	}, nil
}

type stringListFlag []string

func (f *stringListFlag) String() string {
	if f == nil {
		return ""
	}
	return strings.Join(*f, ",")
}

func (f *stringListFlag) Set(value string) error {
	*f = append(*f, value)
	return nil
}

func newFlagSet(name string, output io.Writer) *flag.FlagSet {
	if output == nil {
		output = io.Discard
	}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(output)
	return fs
}

func checkPositionalArgs(fs *flag.FlagSet) error {
	if fs.NArg() == 0 {
		return nil
	}
	return fmt.Errorf("%w: %s", ErrUnexpectedArgs, strings.Join(fs.Args(), " "))
}

// ParseDaemon parses daemon command-line flags and validates the
// resulting configuration. Help requests return flag.ErrHelp.
func ParseDaemon(args []string, output io.Writer) (DaemonConfig, error) {
	cfg := DefaultDaemonConfig()
	logCfg, envErr := logging.ConfigFromEnvFor(nil, loggingEnvPrefixes(daemonLogEnvPrefix)...)
	cfg.Logging = logCfg
	fs := newFlagSet("pwnet-daemon", output)
	fs.StringVar(&cfg.ListenAddr, "listen", cfg.ListenAddr, "WebSocket listen address (host:port)")
	logging.RegisterFlags(fs, &cfg.Logging)
	audio := registerAudioFlags(fs, cfg.Audio)
	if err := fs.Parse(args); err != nil {
		return DaemonConfig{}, err
	}
	if err := resolveLoggingEnvError(fs, envErr); err != nil {
		return DaemonConfig{}, err
	}
	if err := checkPositionalArgs(fs); err != nil {
		return DaemonConfig{}, err
	}
	audioCfg, err := audio.config()
	if err != nil {
		return DaemonConfig{}, err
	}
	cfg.Audio = audioCfg
	if err := cfg.Validate(); err != nil {
		return DaemonConfig{}, err
	}
	return cfg, nil
}

// ParseAgent parses agent command-line flags and validates
// the resulting configuration. Help requests return flag.ErrHelp.
func ParseAgent(args []string, output io.Writer) (AgentConfig, error) {
	cfg := DefaultAgentConfig()
	logCfg, envErr := logging.ConfigFromEnvFor(nil, loggingEnvPrefixes(agentLogEnvPrefix)...)
	cfg.Logging = logCfg
	fs := newFlagSet("pwnet-agent", output)
	fs.StringVar(&cfg.DaemonURL, "daemon-url", cfg.DaemonURL, "daemon WebSocket URL")
	fs.StringVar(&cfg.NodeID, "node-id", cfg.NodeID, "agent node ID")
	fs.StringVar(&cfg.PluginHostPath, "plugin-host", cfg.PluginHostPath, "plugin host executable path")
	var plugins stringListFlag
	fs.Var(&plugins, "plugin", "allowed plugin path (repeatable)")
	logging.RegisterFlags(fs, &cfg.Logging)
	udp := registerUDPFlags(fs, cfg.UDP)
	audio := registerAudioFlags(fs, cfg.Audio)
	if err := fs.Parse(args); err != nil {
		return AgentConfig{}, err
	}
	if err := resolveLoggingEnvError(fs, envErr); err != nil {
		return AgentConfig{}, err
	}
	if err := checkPositionalArgs(fs); err != nil {
		return AgentConfig{}, err
	}
	if len(plugins) > 0 {
		cfg.PluginPaths = []string(plugins)
	}
	udpCfg, err := udp.config()
	if err != nil {
		return AgentConfig{}, err
	}
	audioCfg, err := audio.config()
	if err != nil {
		return AgentConfig{}, err
	}
	cfg.UDP = udpCfg
	cfg.Audio = audioCfg
	if err := cfg.Validate(); err != nil {
		return AgentConfig{}, err
	}
	return cfg, nil
}

// ParsePluginHost parses plugin host command-line flags and validates the resulting
// configuration. Help requests return flag.ErrHelp.
func ParsePluginHost(args []string, output io.Writer) (PluginHostConfig, error) {
	cfg := DefaultPluginHostConfig()
	logCfg, envErr := logging.ConfigFromEnvFor(nil, loggingEnvPrefixes(pluginHostLogEnvPrefix)...)
	cfg.Logging = logCfg
	fs := newFlagSet("pwnet-plugin-host", output)
	fs.StringVar(&cfg.PluginPath, "plugin", cfg.PluginPath, "plugin path to load")
	fs.StringVar(&cfg.PluginFormat, "plugin-format", cfg.PluginFormat, "default plugin format (vst2, vst3, or clap)")
	fs.StringVar(&cfg.PluginID, "plugin-id", cfg.PluginID, "default plugin ID for vst3 or clap")
	var maxFrameBytes uint64
	fs.Uint64Var(&maxFrameBytes, "max-frame-bytes", 0, "maximum local IPC frame bytes (0 uses the default)")
	logging.RegisterFlags(fs, &cfg.Logging)
	udp := registerUDPFlags(fs, cfg.UDP)
	audio := registerAudioFlags(fs, cfg.Audio)
	if err := fs.Parse(args); err != nil {
		return PluginHostConfig{}, err
	}
	if err := resolveLoggingEnvError(fs, envErr); err != nil {
		return PluginHostConfig{}, err
	}
	if err := checkPositionalArgs(fs); err != nil {
		return PluginHostConfig{}, err
	}
	if maxFrameBytes > uint64(maxInt()) {
		return PluginHostConfig{}, fmt.Errorf("%w: max-frame-bytes %d exceeds %d", ErrInvalidConfig, maxFrameBytes, maxInt())
	}
	cfg.MaxFrameBytes = int(maxFrameBytes)
	udpCfg, err := udp.config()
	if err != nil {
		return PluginHostConfig{}, err
	}
	audioCfg, err := audio.config()
	if err != nil {
		return PluginHostConfig{}, err
	}
	cfg.UDP = udpCfg
	cfg.Audio = audioCfg
	if err := cfg.Validate(); err != nil {
		return PluginHostConfig{}, err
	}
	return cfg, nil
}

// ParseJack parses pwnet-jack command-line flags and validates the resulting
// configuration. Help requests return flag.ErrHelp.
func ParseJack(args []string, output io.Writer) (JackConfig, error) {
	cfg := DefaultJackConfig()
	logCfg, envErr := logging.ConfigFromEnvFor(nil, loggingEnvPrefixes(jackLogEnvPrefix)...)
	cfg.Logging = logCfg
	fs := newFlagSet("pwnet-jack", output)
	fs.StringVar(&cfg.DaemonURL, "daemon-url", cfg.DaemonURL, "daemon WebSocket URL")
	fs.StringVar(&cfg.NodeID, "node-id", cfg.NodeID, "control client node ID")
	fs.StringVar(&cfg.TargetNodeID, "target-node-id", cfg.TargetNodeID, "target agent node ID or name")
	fs.StringVar(&cfg.PluginPath, "plugin", cfg.PluginPath, "plugin path to select for instance.create")
	fs.StringVar(&cfg.PluginID, "plugin-id", cfg.PluginID, "plugin ID to select for instance.create")
	fs.StringVar(&cfg.PluginFormat, "format", cfg.PluginFormat, "plugin format: vst2, vst3, or clap (empty resolves from catalog/local info)")
	fs.StringVar(&cfg.Name, "name", cfg.Name, "JACK client name")
	var framesPerPacket uint64
	fs.Uint64Var(&framesPerPacket, "frames-per-packet", uint64(cfg.FramesPerPacket), "audio/MIDI frames per UDP packet")
	var params stringListFlag
	fs.Var(&params, "param", "parameter assignment <parameterId|index:n>=<normalizedValue> (repeatable)")
	fs.BoolVar(&cfg.Debug, "debug", false, "enable debug logging")
	fs.BoolVar(&cfg.Version, "version", false, "print the version")
	logging.RegisterFlags(fs, &cfg.Logging)
	udp := registerUDPFlags(fs, cfg.UDP)
	if err := fs.Parse(args); err != nil {
		return JackConfig{}, err
	}
	if err := resolveJackLoggingEnvError(fs, envErr, cfg.Debug); err != nil {
		return JackConfig{}, err
	}
	if cfg.Debug {
		cfg.Logging.Level = logging.LevelDebug
	}
	if err := checkPositionalArgs(fs); err != nil {
		return JackConfig{}, err
	}
	if framesPerPacket > maxUint16 {
		return JackConfig{}, fmt.Errorf("%w: frames-per-packet %d exceeds %d", ErrInvalidAudio, framesPerPacket, maxUint16)
	}
	cfg.FramesPerPacket = uint16(framesPerPacket)
	for _, raw := range params {
		setting, err := parseParamSetting(raw)
		if err != nil {
			return JackConfig{}, err
		}
		cfg.Params = append(cfg.Params, setting)
	}
	udpCfg, err := udp.config()
	if err != nil {
		return JackConfig{}, err
	}
	cfg.UDP = udpCfg
	if cfg.Version {
		return cfg, nil
	}
	if err := cfg.Validate(); err != nil {
		return JackConfig{}, err
	}
	return cfg, nil
}

func resolveJackLoggingEnvError(fs *flag.FlagSet, envErr error, debug bool) error {
	if envErr == nil || debug || logging.FlagProvided(fs, logging.FlagLevel) {
		return nil
	}
	return envErr
}

// ParseCtl parses control client command-line flags and validates the resulting
// configuration. Help requests return flag.ErrHelp.
func ParseCtl(args []string, output io.Writer) (CtlConfig, error) {
	cfg := DefaultCtlConfig()
	fs := newFlagSet("pwnetctl", output)
	fs.StringVar(&cfg.DaemonURL, "daemon-url", cfg.DaemonURL, "daemon WebSocket URL")
	fs.StringVar(&cfg.NodeID, "node-id", cfg.NodeID, "control client node ID")
	fs.StringVar(&cfg.PluginPath, "plugin", cfg.PluginPath, "plugin path to select for instance.create")
	fs.StringVar(&cfg.PluginID, "plugin-id", cfg.PluginID, "plugin ID to select for instance.create")
	fs.StringVar(&cfg.PluginFormat, "format", cfg.PluginFormat, "plugin format: vst2, vst3, or clap (empty resolves from catalog/local info)")
	fs.StringVar(&cfg.TargetNodeID, "target-node-id", cfg.TargetNodeID, "target agent node ID or name")
	fs.DurationVar(&cfg.Duration, "duration", cfg.Duration, "time to keep the stream running before stopping")
	fs.StringVar(&cfg.OutputPath, "output", cfg.OutputPath, "path to write the final pseudo output JSON snapshot")
	fs.BoolVar(&cfg.ListParams, "list-params", false, "fetch and print the instance parameter list as JSON")
	fs.BoolVar(&cfg.LogParamChanges, "log-param-changes", false, "write event.param_changed notifications to stderr")
	var params stringListFlag
	fs.Var(&params, "param", "parameter assignment <parameterId|index:n>=<normalizedValue> (repeatable)")
	udp := registerUDPFlags(fs, cfg.UDP)
	audio := registerAudioFlags(fs, cfg.Audio)
	if err := fs.Parse(args); err != nil {
		return CtlConfig{}, err
	}
	if err := checkPositionalArgs(fs); err != nil {
		return CtlConfig{}, err
	}
	for _, raw := range params {
		setting, err := parseParamSetting(raw)
		if err != nil {
			return CtlConfig{}, err
		}
		cfg.Params = append(cfg.Params, setting)
	}
	udpCfg, err := udp.config()
	if err != nil {
		return CtlConfig{}, err
	}
	audioCfg, err := audio.config()
	if err != nil {
		return CtlConfig{}, err
	}
	cfg.UDP = udpCfg
	cfg.Audio = audioCfg
	if err := cfg.Validate(); err != nil {
		return CtlConfig{}, err
	}
	return cfg, nil
}
