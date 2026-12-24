// Package exec implements the execution-node supervisor's control-plane
// registration, catalog publication, heartbeat, and disconnect handling.
package exec

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/nyarla/plugwith/format"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

const (
	// DefaultHeartbeatInterval is the default interval between heartbeats
	// sent to the central node.
	DefaultHeartbeatInterval = time.Second

	// DefaultHeartbeatTimeout is the default time to wait for one heartbeat
	// acknowledgement.
	DefaultHeartbeatTimeout = 3 * time.Second

	// DefaultRequestTimeout is the default timeout for registration requests.
	DefaultRequestTimeout = 5 * time.Second

	// DefaultConnectTimeout is the default timeout for dialing the central
	// node.
	DefaultConnectTimeout = 5 * time.Second

	// DefaultIDPrefix is the default prefix for supervisor message IDs.
	DefaultIDPrefix = "exec-"
)

var (
	// ErrInvalidOptions reports invalid supervisor options.
	ErrInvalidOptions = errors.New("exec: invalid options")

	// ErrRegistration reports that hello registration with the central node
	// failed after the WebSocket connection was established.
	ErrRegistration = errors.New("exec: registration failed")

	// ErrHeartbeatTimeout reports that a heartbeat acknowledgement was not
	// received before its timeout.
	ErrHeartbeatTimeout = errors.New("exec: heartbeat timeout")

	// ErrHeartbeatFailed reports that a heartbeat request failed for a reason
	// other than a timeout.
	ErrHeartbeatFailed = errors.New("exec: heartbeat failed")
)

// Options configures the execution-node supervisor. Zero-valued durations and
// buffers use the package defaults; negative values are rejected.
type Options struct {
	// HeartbeatInterval is the interval between heartbeat requests.
	HeartbeatInterval time.Duration
	// HeartbeatTimeout bounds one heartbeat request/acknowledgement.
	HeartbeatTimeout time.Duration
	// RequestTimeout bounds the hello registration request.
	RequestTimeout time.Duration
	// ConnectTimeout bounds dialing the central node.
	ConnectTimeout time.Duration
	// IDPrefix is prepended to supervisor-originated message IDs.
	IDPrefix string
	// Handler handles requests sent by the central node. Nil leaves the
	// transport default (unsupported_message responses).
	Handler transport.RequestHandler
	// Events receives unsolicited events from the central node in order. Nil
	// drains and discards them so the transport read loop cannot block.
	Events func(*proto.Message)
	// EventBuffer is the capacity of the transport event queue.
	EventBuffer int
	// MaxMessageBytes is the maximum received control message size.
	MaxMessageBytes int64
	// WriteTimeout bounds transport frame writes.
	WriteTimeout time.Duration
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
	return opts, nil
}

// BuildCatalog builds the public plugin catalog for the configured allowlist.
// It only examines the configured paths with format.Detect and never loads
// native plugin code. Entries preserve the configured path order.
func BuildCatalog(paths []string) ([]proto.CatalogEntry, error) {
	if len(paths) == 0 {
		return nil, fmt.Errorf("exec: at least one allowed plugin path is required")
	}
	entries := make([]proto.CatalogEntry, 0, len(paths))
	for index, path := range paths {
		if strings.TrimSpace(path) == "" {
			return nil, fmt.Errorf("exec: plugin[%d] path is required", index)
		}
		if strings.ContainsRune(path, 0) {
			return nil, fmt.Errorf("exec: plugin[%d] path contains NUL", index)
		}
		detected, err := format.Detect(path)
		if err != nil {
			return nil, fmt.Errorf("exec: detect plugin[%d] %q: %w", index, path, err)
		}
		pf, err := protoPluginFormat(detected.Format)
		if err != nil {
			return nil, fmt.Errorf("exec: plugin[%d] %q: %w", index, path, err)
		}
		entries = append(entries, proto.CatalogEntry{
			Format: pf,
			Name:   pluginName(path),
			Path:   path,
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

func cloneConfig(cfg config.ExecConfig) config.ExecConfig {
	cfg.PluginPaths = append([]string(nil), cfg.PluginPaths...)
	return cfg
}
