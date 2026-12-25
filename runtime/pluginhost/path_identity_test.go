package pluginhost

import (
	"os"
	"path/filepath"
	"testing"
)

// copyPluginFixture copies a native fixture to dst so the same plugin can be
// opened from two different paths.
func copyPluginFixture(t *testing.T, src, dst string) {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, data, 0o755); err != nil {
		t.Fatal(err)
	}
}

// describeOpenedPath opens path with pluginhost.Open and returns its
// description. The path must be absolute: the test is about the wrapper's
// identity, not about path normalization.
func describeOpenedPath(t *testing.T, path string) Description {
	t.Helper()
	host, err := Open(Config{Plugin: path}, OpenOptions{SampleRate: 44100, BlockSize: 512})
	if err != nil {
		t.Fatalf("Open(%q): %v", path, err)
	}
	desc := host.Describe()
	if err := host.Close(); err != nil {
		t.Fatalf("Close(%q): %v", path, err)
	}
	return desc
}

// TestHostedUniqueIDIgnoresPluginPath guards the end-to-end X-13 contract:
// Describe().UniqueID must not include the plugin's file path for VST3 and
// CLAP, because the wrapper feeds it into pluginUIDs. The unit test for
// pluginUIDs alone cannot catch a path that inner_vst3 / inner_clap added
// before the description reaches it.
func TestHostedUniqueIDIgnoresPluginPath(t *testing.T) {
	t.Parallel()
	clapFixture := buildTracedCLAPFixture(t)
	vst3Fixture := buildTracedVST3Fixture(t)

	cases := []struct {
		name string
		src  string
		ext  string
	}{
		{name: "CLAP", src: clapFixture, ext: ".clap"},
		{name: "VST3", src: vst3Fixture, ext: ".vst3"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			first := filepath.Join(dir, "first", "Gain"+tc.ext)
			second := filepath.Join(dir, "second", "Gain"+tc.ext)
			copyPluginFixture(t, tc.src, first)
			copyPluginFixture(t, tc.src, second)

			firstDesc := describeOpenedPath(t, first)
			secondDesc := describeOpenedPath(t, second)
			if firstDesc.UniqueID == 0 || secondDesc.UniqueID == 0 {
				t.Fatalf("UniqueID = %d/%d, want non-zero", firstDesc.UniqueID, secondDesc.UniqueID)
			}
			if firstDesc.UniqueID != secondDesc.UniqueID {
				t.Errorf("UniqueID changed with the plugin path: %d != %d", firstDesc.UniqueID, secondDesc.UniqueID)
			}
		})
	}
}
