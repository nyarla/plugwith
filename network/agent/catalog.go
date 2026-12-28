// Package agent implements the agent supervisor's control-plane
// registration, catalog publication, heartbeat, and disconnect handling.
package agent

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/nyarla/plugwith/format"
	"github.com/nyarla/plugwith/logging"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

const (
	// DefaultHeartbeatInterval is the default interval between heartbeats
	// sent to the daemon node.
	DefaultHeartbeatInterval = time.Second

	// DefaultHeartbeatTimeout is the default time to wait for one heartbeat
	// acknowledgement.
	DefaultHeartbeatTimeout = 3 * time.Second

	// DefaultRequestTimeout is the default timeout for registration requests.
	DefaultRequestTimeout = 5 * time.Second

	// DefaultConnectTimeout is the default timeout for dialing the daemon
	// node.
	DefaultConnectTimeout = 5 * time.Second

	// DefaultIDPrefix is the default prefix for supervisor message IDs.
	DefaultIDPrefix = "agent-"

	// DefaultInstanceIDPrefix is the default prefix for generated instance IDs.
	DefaultInstanceIDPrefix = "inst-"

	// DefaultPluginHostStartTimeout is the default time to wait for a pluginHost ready
	// notification before forcibly terminating the pluginhost.
	DefaultPluginHostStartTimeout = 5 * time.Second

	// DefaultPluginHostRequestTimeout is the default timeout for pluginHost control
	// requests such as stream operations and instance destruction.
	DefaultPluginHostRequestTimeout = 5 * time.Second

	// DefaultInstanceCreateTimeout is the default timeout for loading a plugin
	// instance through the pluginHost's instance.create request.
	DefaultInstanceCreateTimeout = 10 * time.Second

	// DefaultPluginHostShutdownTimeout is the default time to wait for a graceful
	// pluginHost shutdown before killing it.
	DefaultPluginHostShutdownTimeout = 5 * time.Second
)

var (
	// ErrInvalidOptions reports invalid supervisor options.
	ErrInvalidOptions = errors.New("agent: invalid options")

	// ErrRegistration reports that hello registration with the daemon node
	// failed after the WebSocket connection was established.
	ErrRegistration = errors.New("agent: registration failed")

	// ErrHeartbeatTimeout reports that a heartbeat acknowledgement was not
	// received before its timeout.
	ErrHeartbeatTimeout = errors.New("agent: heartbeat timeout")

	// ErrHeartbeatFailed reports that a heartbeat request failed for a reason
	// other than a timeout.
	ErrHeartbeatFailed = errors.New("agent: heartbeat failed")
)

// Options configures the agent supervisor. Zero-valued durations and
// buffers use the package defaults; negative values are rejected.
type Options struct {
	// HeartbeatInterval is the interval between heartbeat requests.
	HeartbeatInterval time.Duration
	// HeartbeatTimeout bounds one heartbeat request/acknowledgement.
	HeartbeatTimeout time.Duration
	// RequestTimeout bounds the hello registration request.
	RequestTimeout time.Duration
	// ConnectTimeout bounds dialing the daemon node.
	ConnectTimeout time.Duration
	// IDPrefix is prepended to supervisor-originated message IDs.
	IDPrefix string
	// Handler handles daemon-node requests other than the supervisor's
	// built-in instance, stream, and session-close handling. Nil leaves the
	// transport default (unsupported_message responses).
	Handler transport.RequestHandler
	// Events receives unsolicited events from the daemon node in order. Nil
	// drains and discards them so the transport read loop cannot block.
	Events func(*proto.Message)
	// EventBuffer is the capacity of the transport event queue.
	EventBuffer int
	// MaxMessageBytes is the maximum received control message size.
	MaxMessageBytes int64
	// WriteTimeout bounds transport frame writes.
	WriteTimeout time.Duration
	// PluginHostStartTimeout bounds waiting for a pluginHost ready notification.
	PluginHostStartTimeout time.Duration
	// PluginHostRequestTimeout bounds pluginHost control requests other than instance
	// creation.
	PluginHostRequestTimeout time.Duration
	// InstanceCreateTimeout bounds the pluginHost instance.create request, which
	// may load and activate a native plugin.
	InstanceCreateTimeout time.Duration
	// PluginHostShutdownTimeout bounds graceful pluginHost shutdown and cleanup after
	// a failed start before the pluginHost is killed.
	PluginHostShutdownTimeout time.Duration
	// InstanceIDPrefix is prepended to generated instance IDs. Empty uses
	// DefaultInstanceIDPrefix.
	InstanceIDPrefix string
	// PluginHostStderr receives pluginHost stderr. PluginHost stderr is always captured
	// for error messages; nil discards the stream.
	PluginHostStderr io.Writer
	// Logger receives leveled agent diagnostics. Nil discards all output.
	Logger *logging.Logger
}

func resolveOptions(opts Options) (Options, error) {
	if opts.HeartbeatInterval < 0 {
		return Options{}, fmt.Errorf("%w: heartbeat interval must not be negative", ErrInvalidOptions)
	}
	if opts.HeartbeatTimeout < 0 {
		return Options{}, fmt.Errorf("%w: heartbeat timeout must not be negative", ErrInvalidOptions)
	}
	if opts.RequestTimeout < 0 {
		return Options{}, fmt.Errorf("%w: request timeout must not be negative", ErrInvalidOptions)
	}
	if opts.ConnectTimeout < 0 {
		return Options{}, fmt.Errorf("%w: connect timeout must not be negative", ErrInvalidOptions)
	}
	if opts.EventBuffer < 0 {
		return Options{}, fmt.Errorf("%w: event buffer must not be negative", ErrInvalidOptions)
	}
	if opts.MaxMessageBytes < 0 {
		return Options{}, fmt.Errorf("%w: max message bytes must not be negative", ErrInvalidOptions)
	}
	if opts.WriteTimeout < 0 {
		return Options{}, fmt.Errorf("%w: write timeout must not be negative", ErrInvalidOptions)
	}
	if opts.PluginHostStartTimeout < 0 {
		return Options{}, fmt.Errorf("%w: pluginHost start timeout must not be negative", ErrInvalidOptions)
	}
	if opts.PluginHostRequestTimeout < 0 {
		return Options{}, fmt.Errorf("%w: pluginHost request timeout must not be negative", ErrInvalidOptions)
	}
	if opts.InstanceCreateTimeout < 0 {
		return Options{}, fmt.Errorf("%w: instance create timeout must not be negative", ErrInvalidOptions)
	}
	if opts.PluginHostShutdownTimeout < 0 {
		return Options{}, fmt.Errorf("%w: pluginHost shutdown timeout must not be negative", ErrInvalidOptions)
	}
	if opts.HeartbeatInterval == 0 {
		opts.HeartbeatInterval = DefaultHeartbeatInterval
	}
	if opts.HeartbeatTimeout == 0 {
		opts.HeartbeatTimeout = DefaultHeartbeatTimeout
	}
	if opts.RequestTimeout == 0 {
		opts.RequestTimeout = DefaultRequestTimeout
	}
	if opts.ConnectTimeout == 0 {
		opts.ConnectTimeout = DefaultConnectTimeout
	}
	if opts.IDPrefix == "" {
		opts.IDPrefix = DefaultIDPrefix
	}
	if opts.PluginHostStartTimeout == 0 {
		opts.PluginHostStartTimeout = DefaultPluginHostStartTimeout
	}
	if opts.PluginHostRequestTimeout == 0 {
		opts.PluginHostRequestTimeout = DefaultPluginHostRequestTimeout
	}
	if opts.InstanceCreateTimeout == 0 {
		opts.InstanceCreateTimeout = DefaultInstanceCreateTimeout
	}
	if opts.PluginHostShutdownTimeout == 0 {
		opts.PluginHostShutdownTimeout = DefaultPluginHostShutdownTimeout
	}
	if opts.InstanceIDPrefix == "" {
		opts.InstanceIDPrefix = DefaultInstanceIDPrefix
	}
	return opts, nil
}

// BuildCatalog builds the public plugin catalog for the configured allowlist.
// It only examines the configured paths with format.Detect and never loads
// native plugin code. Entries preserve the configured path order, keep the
// configured path verbatim for selection matching, derive the display name
// from the path, and leave ID empty because plugin IDs cannot be read without
// loading the native plugin (PWN-001; ID-only selection is rejected for these
// entries and path must be supplied).
func BuildCatalog(paths []string) ([]proto.CatalogEntry, error) {
	if len(paths) == 0 {
		return nil, fmt.Errorf("agent: at least one allowed plugin path is required")
	}
	entries := make([]proto.CatalogEntry, 0, len(paths))
	for index, path := range paths {
		if strings.TrimSpace(path) == "" {
			return nil, fmt.Errorf("agent: plugin[%d] path is required", index)
		}
		if strings.ContainsRune(path, 0) {
			return nil, fmt.Errorf("agent: plugin[%d] path contains NUL", index)
		}
		detected, err := format.Detect(path)
		if err != nil {
			return nil, fmt.Errorf("agent: detect plugin[%d] %q: %w", index, path, err)
		}
		pf, err := protoPluginFormat(detected.Format)
		if err != nil {
			return nil, fmt.Errorf("agent: plugin[%d] %q: %w", index, path, err)
		}
		entries = append(entries, proto.CatalogEntry{
			Format: pf,
			Name:   pluginName(path),
			Path:   path,
			// ID stays empty: the agent does not load native code to query it.
		})
	}
	return entries, nil
}

func protoPluginFormat(f format.Format) (proto.PluginFormat, error) {
	switch f {
	case format.CLAP:
		return proto.FormatCLAP, nil
	case format.VST2:
		return proto.FormatVST2, nil
	case format.VST3:
		return proto.FormatVST3, nil
	default:
		return "", fmt.Errorf("unsupported plugin format %v", f)
	}
}

func pluginName(path string) string {
	base := filepath.Base(filepath.Clean(path))
	ext := filepath.Ext(base)
	name := strings.TrimSuffix(base, ext)
	if name == "" {
		return base
	}
	return name
}

func catalogCapabilities(entries []proto.CatalogEntry) []string {
	seen := make(map[proto.PluginFormat]struct{}, len(entries))
	var capabilities []string
	for _, entry := range entries {
		if _, ok := seen[entry.Format]; ok {
			continue
		}
		seen[entry.Format] = struct{}{}
		capabilities = append(capabilities, string(entry.Format))
	}
	return capabilities
}

func cloneCatalog(entries []proto.CatalogEntry) []proto.CatalogEntry {
	if entries == nil {
		return nil
	}
	out := make([]proto.CatalogEntry, len(entries))
	copy(out, entries)
	return out
}

func cloneConfig(cfg config.AgentConfig) config.AgentConfig {
	cfg.PluginPaths = append([]string(nil), cfg.PluginPaths...)
	return cfg
}
