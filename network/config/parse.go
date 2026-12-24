package config

import (
	"flag"
	"fmt"
	"io"
	"strings"
)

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

// ParseCentral parses central-node command-line flags and validates the
// resulting configuration. Help requests return flag.ErrHelp.
func ParseCentral(args []string, output io.Writer) (CentralConfig, error) {
	cfg := DefaultCentralConfig()
	fs := newFlagSet("plugwith-net-central", output)
	fs.StringVar(&cfg.ListenAddr, "listen", cfg.ListenAddr, "WebSocket listen address (host:port)")
	audio := registerAudioFlags(fs, cfg.Audio)
	if err := fs.Parse(args); err != nil {
		return CentralConfig{}, err
	}
	if err := checkPositionalArgs(fs); err != nil {
		return CentralConfig{}, err
	}
	audioCfg, err := audio.config()
	if err != nil {
		return CentralConfig{}, err
	}
	cfg.Audio = audioCfg
	if err := cfg.Validate(); err != nil {
		return CentralConfig{}, err
	}
	return cfg, nil
}

// ParseExec parses execution-node supervisor command-line flags and validates
// the resulting configuration. Help requests return flag.ErrHelp.
func ParseExec(args []string, output io.Writer) (ExecConfig, error) {
	cfg := DefaultExecConfig()
	fs := newFlagSet("plugwith-net-exec", output)
	fs.StringVar(&cfg.CentralURL, "central-url", cfg.CentralURL, "central node WebSocket URL")
	fs.StringVar(&cfg.NodeID, "node-id", cfg.NodeID, "execution node ID")
	fs.StringVar(&cfg.WorkerPath, "worker", cfg.WorkerPath, "worker executable path")
	var plugins stringListFlag
	fs.Var(&plugins, "plugin", "allowed plugin path (repeatable)")
	udp := registerUDPFlags(fs, cfg.UDP)
	audio := registerAudioFlags(fs, cfg.Audio)
	if err := fs.Parse(args); err != nil {
		return ExecConfig{}, err
	}
	if err := checkPositionalArgs(fs); err != nil {
		return ExecConfig{}, err
	}
	if len(plugins) > 0 {
		cfg.PluginPaths = []string(plugins)
	}
	udpCfg, err := udp.config()
	if err != nil {
		return ExecConfig{}, err
	}
	audioCfg, err := audio.config()
	if err != nil {
		return ExecConfig{}, err
	}
	cfg.UDP = udpCfg
	cfg.Audio = audioCfg
	if err := cfg.Validate(); err != nil {
		return ExecConfig{}, err
	}
	return cfg, nil
}

// ParseWorker parses worker command-line flags and validates the resulting
// configuration. Help requests return flag.ErrHelp.
func ParseWorker(args []string, output io.Writer) (WorkerConfig, error) {
	cfg := DefaultWorkerConfig()
	fs := newFlagSet("plugwith-net-worker", output)
	fs.StringVar(&cfg.PluginPath, "plugin", cfg.PluginPath, "plugin path to load")
	var maxFrameBytes uint64
	fs.Uint64Var(&maxFrameBytes, "max-frame-bytes", 0, "maximum local IPC frame bytes (0 uses the default)")
	udp := registerUDPFlags(fs, cfg.UDP)
	audio := registerAudioFlags(fs, cfg.Audio)
	if err := fs.Parse(args); err != nil {
		return WorkerConfig{}, err
	}
	if err := checkPositionalArgs(fs); err != nil {
		return WorkerConfig{}, err
	}
	if maxFrameBytes > uint64(maxInt()) {
		return WorkerConfig{}, fmt.Errorf("%w: max-frame-bytes %d exceeds %d", ErrInvalidConfig, maxFrameBytes, maxInt())
	}
	cfg.MaxFrameBytes = int(maxFrameBytes)
	udpCfg, err := udp.config()
	if err != nil {
		return WorkerConfig{}, err
	}
	audioCfg, err := audio.config()
	if err != nil {
		return WorkerConfig{}, err
	}
	cfg.UDP = udpCfg
	cfg.Audio = audioCfg
	if err := cfg.Validate(); err != nil {
		return WorkerConfig{}, err
	}
	return cfg, nil
}

// ParseClient parses client command-line flags and validates the resulting
// configuration. Help requests return flag.ErrHelp.
func ParseClient(args []string, output io.Writer) (ClientConfig, error) {
	cfg := DefaultClientConfig()
	fs := newFlagSet("plugwith-net-client", output)
	fs.StringVar(&cfg.CentralURL, "central-url", cfg.CentralURL, "central node WebSocket URL")
	fs.StringVar(&cfg.NodeID, "node-id", cfg.NodeID, "client node ID")
	fs.StringVar(&cfg.PluginPath, "plugin", cfg.PluginPath, "plugin path to select for instance.create")
	fs.StringVar(&cfg.PluginID, "plugin-id", cfg.PluginID, "plugin ID to select for instance.create")
	fs.StringVar(&cfg.TargetNodeID, "target-node-id", cfg.TargetNodeID, "target execution node ID or name")
	fs.DurationVar(&cfg.Duration, "duration", cfg.Duration, "time to keep the stream running before stopping")
	fs.StringVar(&cfg.OutputPath, "output", cfg.OutputPath, "path to write the final pseudo output JSON snapshot")
	udp := registerUDPFlags(fs, cfg.UDP)
	audio := registerAudioFlags(fs, cfg.Audio)
	if err := fs.Parse(args); err != nil {
		return ClientConfig{}, err
	}
	if err := checkPositionalArgs(fs); err != nil {
		return ClientConfig{}, err
	}
	udpCfg, err := udp.config()
	if err != nil {
		return ClientConfig{}, err
	}
	audioCfg, err := audio.config()
	if err != nil {
		return ClientConfig{}, err
	}
	cfg.UDP = udpCfg
	cfg.Audio = audioCfg
	if err := cfg.Validate(); err != nil {
		return ClientConfig{}, err
	}
	return cfg, nil
}
