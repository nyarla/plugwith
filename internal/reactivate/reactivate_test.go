package reactivate

import (
	"errors"
	"strings"
	"testing"
)

func TestRunRollsBackOnce(t *testing.T) {
	rate, block := 48000.0, 128
	var events []string
	result := Run(Plan{
		Format:   "TEST",
		OldRate:  44100,
		OldBlock: 64,
		NewRate:  48000,
		NewBlock: 128,
		Deactivate: func() {
			events = append(events, "deactivate")
		},
		SetSettings: func(r float64, b int) {
			rate, block = r, b
			events = append(events, "settings")
		},
		Activate: func() error {
			events = append(events, "activate")
			if rate == 48000 {
				return errors.New("rejected")
			}
			return nil
		},
		Fail: func(error) {
			t.Error("Fail called after a successful rollback")
		},
		Logf: func(string, ...any) {},
	})
	if result != RolledBack {
		t.Errorf("result = %v, want RolledBack", result)
	}
	if rate != 44100 || block != 64 {
		t.Errorf("settings = %v/%d, want 44100/64", rate, block)
	}
	want := []string{"deactivate", "activate", "settings", "activate"}
	if len(events) != len(want) {
		t.Fatalf("events = %v, want %v", events, want)
	}
	for i := range want {
		if events[i] != want[i] {
			t.Fatalf("events = %v, want %v", events, want)
		}
	}
}

func TestRunFailsWhenRollbackFails(t *testing.T) {
	rate, block := 44100.0, 64
	var failure error
	result := Run(Plan{
		Format:   "TEST",
		OldRate:  rate,
		OldBlock: block,
		NewRate:  48000,
		NewBlock: 128,
		SetSettings: func(r float64, b int) {
			rate, block = r, b
		},
		Activate: func() error { return errors.New("rejected") },
		Fail:     func(err error) { failure = err },
	})
	if result != Failed {
		t.Errorf("result = %v, want Failed", result)
	}
	if failure == nil ||
		!strings.Contains(failure.Error(), "cannot reactivate the TEST plugin at 48000 Hz") ||
		!strings.Contains(failure.Error(), "cannot restore 44100 Hz / 64 frames") {
		t.Errorf("failure = %v", failure)
	}
	if rate != 48000 || block != 128 {
		t.Errorf("settings after failed rollback = %v/%d, want new settings", rate, block)
	}
}

func TestRunWithoutSettingsChangeDoesNotRetry(t *testing.T) {
	activations := 0
	var failure error
	result := Run(Plan{
		Format:   "TEST",
		OldRate:  44100,
		OldBlock: 64,
		NewRate:  44100,
		NewBlock: 64,
		SetSettings: func(float64, int) {
			t.Error("SetSettings called without a settings change")
		},
		Activate: func() error {
			activations++
			return errors.New("rejected")
		},
		Fail: func(err error) { failure = err },
	})
	if result != Failed || activations != 1 || failure == nil {
		t.Errorf("result=%v activations=%d failure=%v", result, activations, failure)
	}
}

func TestRunActivates(t *testing.T) {
	result := Run(Plan{
		Format:   "TEST",
		OldRate:  44100,
		OldBlock: 64,
		NewRate:  48000,
		NewBlock: 128,
		Activate: func() error { return nil },
	})
	if result != Activated {
		t.Errorf("result = %v, want Activated", result)
	}
}

func TestRunWithoutDeactivateOrFail(t *testing.T) {
	result := Run(Plan{
		Format:   "TEST",
		OldRate:  44100,
		OldBlock: 0,
		NewRate:  48000,
		NewBlock: 128,
		Activate: func() error { return errors.New("rejected") },
	})
	if result != Failed {
		t.Errorf("result = %v, want Failed", result)
	}
}
