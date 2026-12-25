package jack

import (
	"strings"
	"testing"
)

func TestCLAPGUIError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		hasGUI    bool
		hasEditor bool
		want      string
	}{
		{name: "x11 editor", hasGUI: true, hasEditor: true},
		{name: "gui without x11", hasGUI: true, hasEditor: false, want: "no X11 windowing API"},
		{name: "no gui", hasGUI: false, hasEditor: false, want: "does not provide a CLAP GUI"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := clapGUIError("gain", test.hasGUI, test.hasEditor)
			if test.want == "" {
				if err != nil {
					t.Fatalf("clapGUIError = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("clapGUIError = %v, want a message containing %q", err, test.want)
			}
		})
	}
}
