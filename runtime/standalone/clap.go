package standalone

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"text/tabwriter"

	"github.com/nyarla/plugwith/format/clap"
)

func (o *options) clapOptions() clap.Options {
	opts := clap.Options{}
	if o.debug {
		opts.Debug = func(line string) { fmt.Fprintf(os.Stderr, "debug: %s\n", line) }
	}
	return opts
}

// writeCLAPInfo prints the human readable form of a CLAP plugin.
func writeCLAPInfo(w io.Writer, info *clap.Info, short bool) {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	row := func(label, format string, args ...any) {
		fmt.Fprintf(tw, "%s\t%s\n", label, fmt.Sprintf(format, args...))
	}

	row("Path:", "%s", info.Path)
	row("Format:", "%s %s", info.Format, info.Details.CLAPVersion)
	row("Name:", "%s", orDash(info.PluginName))
	row("Product:", "%s", orDash(info.ProductName))
	row("Vendor:", "%s", orDash(info.Vendor))
	row("Kind:", "%s", info.Kind)
	row("Unique ID:", "%s", orDash(info.Details.ID))
	row("Version:", "%s", orDash(info.Version))
	row("Inputs / outputs:", "%s", clapIOString(info))
	row("MIDI inputs / outputs:", "%s", clapMIDIString(info))
	row("Parameters:", "%s", intPtrString(info.NumParams))
	row("Programs:", "%s", intPtrString(info.NumPrograms))
	row("Latency:", "%s", vst3LatencyString(info.LatencySamples))
	row("Tail:", "%s", vst3TailString(info.TailSamples))
	row("Editor:", "%s", yesNo(info.HasEditor))
	if info.DescriptorOnly {
		row("Probe:", "descriptor only (ports, parameters, latency and state are not inspected)")
	}

	if short {
		tw.Flush()
		return
	}

	if info.Details.Description != "" {
		row("Description:", "%s", info.Details.Description)
	}
	if info.Details.URL != "" {
		row("URL:", "%s", info.Details.URL)
	}
	if info.Details.ManualURL != "" {
		row("Manual:", "%s", info.Details.ManualURL)
	}
	if info.Details.SupportURL != "" {
		row("Support:", "%s", info.Details.SupportURL)
	}
	row("Features:", "%s", joinOrDash(info.Details.Features))

	tw.Flush()
}

// probeCLAPInProcess inspects a CLAP plugin in the current process. A bundled
// library may produce more than one plugin.
func probeCLAPInProcess(path string, opts options) []probeResponse {
	infos, err := clap.ProbeWith(path, opts.clapOptions())
	responses := make([]probeResponse, 0, len(infos)+1)
	for _, info := range infos {
		responses = append(responses, newProbeResponse(path, clap.Format, info))
	}
	if err != nil {
		responses = append(responses, probeResponse{Path: path, Format: clap.Format, Error: err.Error()})
	}
	return responses
}

func clapIOString(info *clap.Info) string {
	if info.Inputs == nil || info.Outputs == nil {
		return "unknown"
	}
	return fmt.Sprintf("%d in / %d out", *info.Inputs, *info.Outputs)
}

func clapMIDIString(info *clap.Info) string {
	if info.MIDIInputChannels == nil || info.MIDIOutputChannels == nil {
		return "unknown"
	}
	return fmt.Sprintf("%d / %d", *info.MIDIInputChannels, *info.MIDIOutputChannels)
}

func intPtrString(v *int) string {
	if v == nil {
		return "unknown"
	}
	return strconv.Itoa(*v)
}
