package standalone

import (
	"fmt"
	"io"
	"os"
	"text/tabwriter"

	vst2host "github.com/nyarla/plugwith/format/vst2"
	"github.com/nyarla/plugwith/host"
)

// vst2Format labels VST2 probe results on the wire. CLAP results use
// clap.Format.
const vst2Format = "VST2"

func (o *options) vst2Options() vst2host.Options {
	opts := vst2host.Options{}
	if o.debug {
		opts.Debug = func(line string) { fmt.Fprintf(os.Stderr, "debug: %s\n", line) }
	}
	return opts
}

// writeVST2Info prints the human readable form of a VST2 plugin information
// block.
func writeVST2Info(w io.Writer, info *vst2host.Info, short bool) {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	row := func(label, format string, args ...any) {
		fmt.Fprintf(tw, "%s\t%s\n", label, fmt.Sprintf(format, args...))
	}

	row("Path:", "%s", info.Path)
	row("Format:", "%s", vst2VersionString(info.VSTVersion))
	row("Name:", "%s", orDash(info.PluginName))
	row("Product:", "%s", orDash(info.ProductName))
	row("Vendor:", "%s", orDash(info.Vendor))
	row("Category:", "%s", info.CategoryName)
	row("Kind:", "%s", info.Kind)
	row("Unique ID:", "%s", vst2UniqueIDString(info))
	row("Version:", "%d", info.Version)
	row("Vendor version:", "%d", info.VendorVersion)
	row("Inputs / outputs:", "%s", vst2IOString(info))
	if info.HeaderAvailable {
		row("MIDI inputs / outputs:", "%d / %d", info.MIDIInputChannels, info.MIDIOutputChannels)
	}
	row("Parameters:", "%d", info.NumParams)
	row("Programs:", "%d", info.NumPrograms)
	row("Latency:", "%s", vst3LatencyString(info.LatencySamples))
	row("Tail:", "%s", vst3TailString(info.TailSamples))
	if info.CurrentProgram != "" {
		row("Current program:", "%s", info.CurrentProgram)
	}
	row("Precision:", "%s", vst2PrecisionString(info))
	row("Editor:", "%s", yesNo(info.HasEditor))
	row("Flags:", "%s", joinOrDash(info.FlagNames))
	if !info.HeaderAvailable {
		row("Note:", "%s", "plugin header not readable on this platform; inputs, outputs and unique ID are unknown")
	}

	if short {
		tw.Flush()
		return
	}

	if len(info.Capabilities) > 0 {
		fmt.Fprintln(tw)
		fmt.Fprintln(tw, "Capabilities:")
		for _, c := range info.Capabilities {
			fmt.Fprintf(tw, "  %s\t%s\n", c.Name, vst2AnswerString(c.Answer))
		}
	}

	if len(info.Parameters) > 0 {
		fmt.Fprintln(tw)
		fmt.Fprintln(tw, "Parameters:")
		fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\t%s\t%s\n", "#", "Name", "Value", "Display", "Unit", "Kind")
		for _, p := range info.Parameters {
			fmt.Fprintf(tw, "  %d\t%s\t%.4g\t%s\t%s\t%s\n",
				p.Index, orDash(p.Name), p.Value, orDash(p.Display), orDash(p.Unit), vst2ParameterKind(p),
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

// writeVST2Scan prints one line per successfully inspected plugin. With short,
// only the plugin name and path are printed.
func writeVST2Scan(w io.Writer, results []vst2host.Result, short bool) {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	if short {
		fmt.Fprintf(tw, "%s\t%s\n", "Name", "Path")
		for _, r := range results {
			if r.Info == nil {
				continue
			}
			fmt.Fprintf(tw, "%s\t%s\n", host.DisplayName(r.Info.PluginName, r.Info.FileName), r.Info.Path)
		}
		tw.Flush()
		return
	}
	fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
		"Name", "Vendor", "Category", "Kind", "I/O", "Params", "Programs", "Path")
	for _, r := range results {
		if r.Info == nil {
			continue
		}
		info := r.Info
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%d\t%d\t%s\n",
			host.DisplayName(info.PluginName, info.FileName),
			orDash(info.Vendor),
			info.CategoryName,
			info.Kind,
			vst2IOString(info),
			info.NumParams,
			info.NumPrograms,
			info.Path,
		)
	}
	tw.Flush()
}

// probeVST2InProcess inspects a VST2 plugin in the current process.
func probeVST2InProcess(path string, opts options) []probeResponse {
	info, err := vst2host.ProbeWith(path, opts.vst2Options())
	if err != nil {
		return []probeResponse{{Path: path, Format: vst2Format, Error: err.Error()}}
	}
	return []probeResponse{newProbeResponse(path, vst2Format, info)}
}

func vst2VersionString(v int32) string {
	if v <= 0 {
		return "unknown"
	}
	return fmt.Sprintf("VST %d.%d", v/1000, (v%1000)/100)
}

func vst2UniqueIDString(info *vst2host.Info) string {
	if !info.HeaderAvailable {
		return "unknown"
	}
	if info.UniqueID == "" {
		return fmt.Sprintf("0x%08x", uint32(info.UniqueIDValue))
	}
	return fmt.Sprintf("%s (0x%08x)", info.UniqueID, uint32(info.UniqueIDValue))
}

func vst2IOString(info *vst2host.Info) string {
	if !info.HeaderAvailable {
		return "unknown"
	}
	return fmt.Sprintf("%d in / %d out", info.Inputs, info.Outputs)
}

func vst2PrecisionString(info *vst2host.Info) string {
	var kinds []string
	if info.FloatProcessing {
		kinds = append(kinds, "float32")
	}
	if info.DoubleProcessing {
		kinds = append(kinds, "float64")
	}
	return joinOrDash(kinds)
}

func vst2ParameterKind(p vst2host.Parameter) string {
	switch {
	case p.Switch:
		return "switch"
	case p.IntegerRange:
		return fmt.Sprintf("int %d..%d", p.Min, p.Max)
	case p.FloatSteps:
		return fmt.Sprintf("step %.4g (large %.4g)", p.Step, p.LargeStep)
	default:
		return "-"
	}
}

func vst2AnswerString(answer int8) string {
	switch {
	case answer > 0:
		return "yes"
	case answer < 0:
		return "no"
	default:
		return "unknown"
	}
}
