package standalone

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/nyarla/plugwith/format/clap"
	vst2host "github.com/nyarla/plugwith/format/vst2"
)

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
	row("Editor:", "%s", yesNo(info.HasEditor))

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
			fmt.Fprintf(tw, "%s\t%s\n", vst2PluginName(r.Info), r.Info.Path)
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
			vst2PluginName(info),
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

func vst2PluginName(info *vst2host.Info) string {
	if info.PluginName != "" {
		return info.PluginName
	}
	return info.FileName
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

func yesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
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

func joinOrDash(values []string) string {
	if len(values) == 0 {
		return "-"
	}
	return strings.Join(values, ", ")
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
