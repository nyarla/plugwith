package clap

import (
	"os/exec"
	"strings"
	"testing"
)

// TestNoProjectImports keeps lib/clap independent of the rest of plugwith.
// format/clap, runtime/jack and runtime/pluginhost import this package; an
// import back into any project package would create a cycle.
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
			t.Errorf("lib/clap imports project package %q", line)
		}
	}
}
