//go:build !unix

package standalone

import (
	"errors"
	"os"
	"os/exec"
)

// configureProbeProcess is a no-op on platforms without process groups.
func configureProbeProcess(cmd *exec.Cmd) {}

// killProbeProcess kills the direct probe child. Platforms without process
// groups cannot include grandchildren; Cmd.WaitDelay still bounds the
// inherited stdout/stderr pipes and readProbeResult bounds fd 3.
func killProbeProcess(proc *os.Process) error {
	if proc == nil {
		return os.ErrProcessDone
	}
	err := proc.Kill()
	if errors.Is(err, os.ErrProcessDone) {
		return os.ErrProcessDone
	}
	return err
}
