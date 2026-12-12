package standalone

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"

	vst3host "github.com/nyarla/plugwith/format/vst3"
)

func (o *options) vst3Options() vst3host.Options {
	// The CLI probes each plugin in a short-lived child process. Keep both
	// the module and the probed component alive until that process exits;
	// some plugins leave helper threads behind which crash while the module
	// or a controller is being torn down.
	opts := vst3host.Options{KeepModuleLoaded: true, KeepProbeAlive: true}
	if o.debug {
		// lib/vst3 writes its progress to stderr directly and also invokes
		// the callback for high-level operations. A non-nil callback is
		// enough to enable both forms of logging.
		opts.Debug = func(string) {}
	}
	return opts
}

// writeVST3Info prints the human readable form of a VST3 plugin information
// block.
func writeVST3Info(w io.Writer, info *vst3host.Info, short bool) {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	row := func(label, format string, args ...any) {
		fmt.Fprintf(tw, "%s\t%s\n", label, fmt.Sprintf(format, args...))
	}

	format := info.Format
	if info.Details.SDKVersion != "" {
		format = fmt.Sprintf("%s (%s)", format, info.Details.SDKVersion)
	}
	row("Path:", "%s", info.Path)
	row("Format:", "%s", format)
	row("Name:", "%s", orDash(info.PluginName))
	row("Vendor:", "%s", orDash(info.Vendor))
	row("Version:", "%s", orDash(info.Version))
	row("Category:", "%s", orDash(info.Details.Category))
	row("Sub-category:", "%s", joinOrDash(info.Details.SubCategories))
	row("Kind:", "%s", info.Kind)
	row("Unique ID:", "%s", orDash(info.UniqueID))
	row("Inputs / outputs:", "%d in / %d out", info.Inputs, info.Outputs)
	row("MIDI inputs / outputs:", "%d / %d", info.MIDIInputChannels, info.MIDIOutputChannels)
	row("Buses:", "%s", vst3BusSummary(info.Buses))
	row("Parameters:", "%s", intPtrString(info.NumParams))
	row("Programs:", "%s", intPtrString(info.NumPrograms))
	row("Latency:", "%s", vst3LatencyString(info.LatencySamples))
	row("Tail:", "%s", vst3TailString(info.TailSamples))
	row("Precision:", "%s", vst3PrecisionString(info))
	row("Editor:", "%s", yesNo(info.HasEditor))
	if len(info.Details.ClassFlagNames) > 0 {
		row("Flags:", "%s", joinOrDash(info.Details.ClassFlagNames))
	}
	if info.Details.ModulePath != "" && info.Details.ModulePath != info.Path {
		row("Module:", "%s", info.Details.ModulePath)
	}

	if short {
		tw.Flush()
		return
	}

	if len(info.Buses) > 0 {
		fmt.Fprintln(tw)
		fmt.Fprintln(tw, "Buses:")
		fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\t%s\t%s\n", "#", "Media", "Direction", "Type", "Channels", "Name")
		for index, bus := range info.Buses {
			fmt.Fprintf(tw, "  %d\t%s\t%s\t%s\t%d\t%s\n",
				index, bus.MediaType, bus.Direction, bus.BusType, bus.Channels, orDash(bus.Name))
		}
	}

	if len(info.Parameters) > 0 {
		fmt.Fprintln(tw)
		fmt.Fprintln(tw, "Parameters:")
		fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\t%s\t%s\n", "#", "Name", "Value", "Display", "Unit", "Kind")
		for _, p := range info.Parameters {
			fmt.Fprintf(tw, "  %d\t%s\t%.4g\t%s\t%s\t%s\n",
				p.Index, orDash(p.Name), p.Plain, orDash(p.Display), orDash(p.Unit),
				vst3ParameterKind(p),
			)
		}
	}

	if len(info.Programs) > 0 {
		fmt.Fprintln(tw)
		fmt.Fprintln(tw, "Programs:")
		for idx, name := range info.Programs {
			fmt.Fprintf(tw, "  %d\t%s\n", idx, orDash(name))
		}
	}

	tw.Flush()
}

// probeVST3InProcess inspects a VST3 plugin in the current process. A shell
// or a module with several audio module classes produces more than one
// plugin.
func probeVST3InProcess(path string, opts options) []probeResponse {
	infos, err := vst3host.ProbeWith(path, opts.vst3Options())
	responses := make([]probeResponse, 0, len(infos)+1)
	for _, info := range infos {
		responses = append(responses, newProbeResponse(path, vst3host.Format, info))
	}
	if err != nil {
		responses = append(responses, probeResponse{Path: path, Format: vst3host.Format, Error: err.Error()})
	}
	return responses
}

// vst3BusSummary returns a one-line count of the audio and event buses. It
// keeps the short info output useful without listing every bus.
func vst3BusSummary(buses []vst3host.Bus) string {
	if len(buses) == 0 {
		return "none"
	}
	counts := map[string]int{
		"audio in":  0,
		"audio out": 0,
		"event in":  0,
		"event out": 0,
	}
	for _, bus := range buses {
		if bus.Channels <= 0 {
			continue
		}
		var key string
		switch bus.MediaType {
		case vst3host.BusMediaAudio:
			key = "audio "
		case vst3host.BusMediaEvent:
			key = "event "
		default:
			continue
		}
		switch bus.Direction {
		case vst3host.BusDirectionInput:
			key += "in"
		case vst3host.BusDirectionOutput:
			key += "out"
		default:
			continue
		}
		counts[key]++
	}
	var parts []string
	for _, key := range []string{"audio in", "audio out", "event in", "event out"} {
		if counts[key] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[key], key))
		}
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ", ")
}

func vst3ParameterKind(p vst3host.Parameter) string {
	switch {
	case p.IsBypass():
		return "bypass"
	case p.IsList():
		return fmt.Sprintf("list %d", p.StepCount+1)
	case p.StepCount == 0:
		return "continuous"
	case p.StepCount == 1:
		return "switch"
	default:
		return fmt.Sprintf("int 0..%d", p.StepCount)
	}
}

func vst3PrecisionString(info *vst3host.Info) string {
	var kinds []string
	if info.FloatProcessing {
		kinds = append(kinds, "float32")
	}
	if info.DoubleProcessing {
		kinds = append(kinds, "float64")
	}
	return joinOrDash(kinds)
}

func vst3LatencyString(samples *uint32) string {
	if samples == nil {
		return "unknown"
	}
	if *samples == 0 {
		return "none"
	}
	return strconv.FormatUint(uint64(*samples), 10) + " samples"
}

func vst3TailString(samples *uint32) string {
	if samples == nil {
		return "unknown"
	}
	switch *samples {
	case 0:
		return "none"
	case ^uint32(0):
		return "infinite"
	default:
		return strconv.FormatUint(uint64(*samples), 10) + " samples"
	}
}
