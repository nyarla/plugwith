package vst3

import (
	"os/exec"
	"strings"
	"testing"
)

// TestNoProjectImports keeps lib/vst3 independent of the rest of plugwith. A
// future migration can import this package from format/vst3, runtime/jack and
// runtime/pluginhost without creating a cycle or pulling in project packages.
func TestNoProjectImports(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping go list in short mode")
	}
	output, err := exec.Command("go", "list", "-f", "{{join .Imports \"\\n\"}}", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, output)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "github.com/nyarla/plugwith") {
			t.Errorf("lib/vst3 imports project package %q", line)
		}
	}
}
