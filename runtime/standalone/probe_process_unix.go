//go:build unix

package standalone

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// configureProbeProcess puts the probe child in its own process group. A
// plugin can start arbitrary helper processes; without a dedicated group a
// timeout could only kill the direct child and the helpers would keep the
// inherited pipes (and themselves) alive.
func configureProbeProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killProbeProcess kills the probe child and every process in its group.
// It returns os.ErrProcessDone when the process (and its group) is already
// gone, matching the contract os/exec expects from Cmd.Cancel.
func killProbeProcess(proc *os.Process) error {
	if proc == nil {
		return os.ErrProcessDone
	}
	err := syscall.Kill(-proc.Pid, syscall.SIGKILL)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, syscall.ESRCH):
		// The process group does not exist yet (the child was canceled
		// before it could call setpgid) or it is already gone. Fall back to
		// the direct process so an early cancellation still terminates it.
		err = proc.Kill()
		if errors.Is(err, os.ErrProcessDone) {
			return os.ErrProcessDone
		}
		return err
	default:
		return err
	}
}
