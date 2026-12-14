package standalone

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/nyarla/plugwith/format"
	vst2host "github.com/nyarla/plugwith/format/vst2"
	"github.com/nyarla/plugwith/host"
	"github.com/nyarla/plugwith/lib/vst2"
)

func runScan(args []string) error {
	return runScanWith(format.DiscoverPlugins, probePlugin, args, os.Stdout, os.Stderr)
}

func runScanWith(discover pluginDiscoverer, probe pluginProber, args []string, stdout, stderr io.Writer) error {
	var opts options
	fs := newFlagSet("scan", &opts)
	if err := fs.Parse(reorderArgs(args)); err != nil {
		return err
	}
	roots := fs.Args()
	if len(roots) == 0 {
		// The platform directories are often missing; skip them instead of
		// failing the scan. The defaults are the VST2 directories, but
		// discovery finds VST3 bundles and CLAP libraries below them too.
		roots = vst2host.ExistingDirs(vst2.ScanPaths())
		if len(roots) == 0 {
			return fmt.Errorf("no plugin directories found (checked %s)", strings.Join(vst2.ScanPaths(), ", "))
		}
	}

	paths, warnings := discover(roots)
	for _, warning := range warnings {
		fmt.Fprintf(stderr, "plugwith: %v\n", warning)
	}
	if len(paths) == 0 {
		if len(warnings) > 0 {
			return fmt.Errorf("no plugins found in %v (some paths could not be scanned)", roots)
		}
		return fmt.Errorf("no plugins found in %v", roots)
	}

	entries, probeErrs, inspected := scanEntries(probe, paths, opts)
	if err := writeScanReport(stdout, entries, opts); err != nil {
		return err
	}
	for _, err := range probeErrs {
		fmt.Fprintf(stderr, "plugwith: %v\n", err)
	}
	if inspected == 0 {
		return fmt.Errorf("%d of %d plugins could not be inspected", len(probeErrs), len(paths))
	}
	return nil
}

// scanEntries probes every candidate. inspected is the number of candidate
// paths that produced at least one usable result; a bundled library that
// reports one usable and one broken plugin still counts as one inspected path.
func scanEntries(probe pluginProber, paths []string, opts options) ([]reportEntry, []error, int) {
	entries := make([]reportEntry, 0, len(paths))
	var probeErrs []error
	inspected := 0
	for _, path := range paths {
		infos, err := probe(path, opts)
		if len(infos) == 0 {
			if err == nil {
				err = errors.New("plugin could not be inspected")
			}
			entries = append(entries, reportEntry{Path: path, Err: err})
			probeErrs = append(probeErrs, fmt.Errorf("%s: %w", path, err))
			continue
		}
		inspected++
		for _, info := range infos {
			entries = append(entries, reportEntry{Path: path, Info: info})
		}
		if err != nil {
			// Keep the usable entries and record the partial failure in both
			// stderr and the JSON form.
			entries = append(entries, reportEntry{Path: path, Err: err})
			probeErrs = append(probeErrs, fmt.Errorf("%s: %w", path, err))
		}
	}
	return entries, probeErrs, inspected
}

func writeScanReport(w io.Writer, entries []reportEntry, opts options) error {
	if opts.json {
		values := make([]jsonEntry, 0, len(entries))
		for _, entry := range entries {
			values = append(values, entry.json(opts.short))
		}
		return writeJSON(w, values)
	}
	writeScanTable(w, entries, opts.short)
	return nil
}

// writeScanTable prints one row per successfully inspected plugin. Failed
// candidates are written to stderr by runScanWith so the table stays a list of
// usable plugins.
func writeScanTable(w io.Writer, entries []reportEntry, short bool) {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	defer tw.Flush()

	if short {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", "Name", "Format", "Path")
		for _, entry := range entries {
			row, ok := scanRowFor(entry.Info)
			if !ok {
				continue
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\n", row.name, row.format, entry.Path)
		}
		return
	}

	fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
		"Name", "Format", "Vendor", "Category", "Kind", "I/O", "Params", "Programs", "Path")
	for _, entry := range entries {
		row, ok := scanRowFor(entry.Info)
		if !ok {
			continue
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			row.name, row.format, row.vendor, row.category, row.kind,
			row.io, row.params, row.programs, entry.Path,
		)
	}
}

type scanRow struct {
	name     string
	format   string
	vendor   string
	category string
	kind     string
	io       string
	params   string
	programs string
}

func scanRowFor(info pluginInfo) (scanRow, bool) {
	switch {
	case info.VST2 != nil:
		vst2Info := info.VST2
		return scanRow{
			name:     host.DisplayName(vst2Info.PluginName, vst2Info.FileName),
			format:   vst2Format,
			vendor:   orDash(vst2Info.Vendor),
			category: orDash(vst2Info.CategoryName),
			kind:     orDash(string(vst2Info.Kind)),
			io:       vst2IOString(vst2Info),
			params:   strconv.Itoa(vst2Info.NumParams),
			programs: strconv.Itoa(vst2Info.NumPrograms),
		}, true
	case info.VST3 != nil:
		vst3Info := info.VST3
		return scanRow{
			name:     host.DisplayName(vst3Info.PluginName, vst3Info.FileName),
			format:   info.formatName(),
			vendor:   orDash(vst3Info.Vendor),
			category: joinOrDash(vst3Info.Details.SubCategories),
			kind:     orDash(string(vst3Info.Kind)),
			io:       fmt.Sprintf("%d in / %d out", vst3Info.Inputs, vst3Info.Outputs),
			params:   intPtrString(vst3Info.NumParams),
			programs: intPtrString(vst3Info.NumPrograms),
		}, true
	case info.CLAP != nil:
		clapInfo := info.CLAP
		return scanRow{
			name:     host.DisplayName(clapInfo.PluginName, clapInfo.FileName),
			format:   info.formatName(),
			vendor:   orDash(clapInfo.Vendor),
			category: joinOrDash(clapInfo.Details.Features),
			kind:     orDash(string(clapInfo.Kind)),
			io:       clapIOString(clapInfo),
			params:   intPtrString(clapInfo.NumParams),
			programs: intPtrString(clapInfo.NumPrograms),
		}, true
	default:
		return scanRow{}, false
	}
}
