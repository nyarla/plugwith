//go:build unix

package standalone

import (
	"errors"
	"os"
	"os/exec"
	"testing"
)

func TestConfigureProbeProcessSetsOwnProcessGroup(t *testing.T) {
	t.Parallel()
	cmd := exec.Command("/bin/sh", "-c", "exit 0")
	configureProbeProcess(cmd)
	if cmd.SysProcAttr == nil {
		t.Fatal("SysProcAttr is nil")
	}
	if !cmd.SysProcAttr.Setpgid {
		t.Error("Setpgid is false, a timeout would not reach helper processes")
	}
}

func TestKillProbeProcessNilProcess(t *testing.T) {
	t.Parallel()
	if err := killProbeProcess(nil); !errors.Is(err, os.ErrProcessDone) {
		t.Errorf("killProbeProcess(nil) = %v, want os.ErrProcessDone", err)
	}
}

func TestKillProbeProcessAlreadyExited(t *testing.T) {
	t.Parallel()
	cmd := exec.Command("/bin/sh", "-c", "exit 0")
	configureProbeProcess(cmd)
	if err := cmd.Run(); err != nil {
		t.Fatalf("run helper: %v", err)
	}
	if err := killProbeProcess(cmd.Process); !errors.Is(err, os.ErrProcessDone) {
		t.Errorf("killProbeProcess(exited) = %v, want os.ErrProcessDone", err)
	}
}
