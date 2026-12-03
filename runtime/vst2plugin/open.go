package vst2plugin

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/nyarla/plugwith/format/clap"
	vst2host "github.com/nyarla/plugwith/format/vst2"
	vst3host "github.com/nyarla/plugwith/format/vst3"
)

type openOptions struct {
	sampleRate float64
	blockSize  int
	debug      func(string)
}

func openHosted(cfg config, opts openOptions, outer *Plugin) (hosted, error) {
	if strings.TrimSpace(cfg.Plugin) == "" {
		return newNullHosted(""), nil
	}
	format, err := detectHostedFormat(cfg.Plugin)
	if err != nil {
		return nil, err
	}
	switch format {
	case hostedCLAP:
		return openCLAPHosted(cfg.Plugin, cfg.PluginID, outer)
	case hostedVST3:
		return openVST3Hosted(cfg.Plugin, cfg.PluginID, outer)
	default:
		return openVST2Hosted(cfg.Plugin, opts, outer)
	}
}

type hostedFormat int

const (
	hostedVST2 hostedFormat = iota
	hostedVST3
	hostedCLAP
)

// detectHostedFormat mirrors runtime/jack: extensions are authoritative, and
// other files are checked for the VST2, CLAP and VST3 entry points in that
// order.
func detectHostedFormat(path string) (hostedFormat, error) {
	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".clap" {
		if err := clap.Preflight(path); err != nil {
			return 0, fmt.Errorf("CLAP plugin: %w", err)
		}
		return hostedCLAP, nil
	}
	if ext == ".vst3" {
		if err := vst3host.Preflight(path); err != nil {
			return 0, fmt.Errorf("VST3 plugin: %w", err)
		}
		return hostedVST3, nil
	}
	vst2Err := vst2host.Preflight(path)
	if vst2Err == nil {
		return hostedVST2, nil
	}
	clapErr := clap.Preflight(path)
	if clapErr == nil {
		return hostedCLAP, nil
	}
	vst3Err := vst3host.Preflight(path)
	if vst3Err == nil {
		return hostedVST3, nil
	}
	return 0, fmt.Errorf("not a VST2, VST3 or CLAP plugin: %v; %v; %v", vst2Err, clapErr, vst3Err)
}
