//go:build !windows

package checks

import (
	"context"
	"os/exec"
	"syscall"
)

// Words splits check by the POSIX shell's quoting rule into the program and its
// arguments, refusing a shell operator outside quotes: a check is one program
// and its arguments, never a pipeline.
func Words(check string) ([]string, error) { return POSIXWords(check) }

// newCommand splits check into POSIX shell words and returns the process that
// runs them and the argv to report: the first word is the program, resolved
// from root. The process gets the words as its argv exactly, argv[0] as
// written, as a shell would start it; the reported argv has the resolved
// absolute path in its place, so it shows which program ran. It returns an
// error, and nothing to run, when the check doesn't parse or the program can't
// be found.
func newCommand(ctx context.Context, root, check string) (*exec.Cmd, []string, error) {
	words, err := POSIXWords(check)
	if err != nil {
		return nil, nil, err
	}
	path, err := resolve(root, words[0])
	if err != nil {
		return nil, nil, err
	}
	// path is absolute, so exec.CommandContext does no lookup of its own
	// relative to aid's working directory.
	cmd := exec.CommandContext(ctx, path)
	cmd.Args = words
	return cmd, append([]string{path}, words[1:]...), nil
}

// tree starts the check in its own process group, so kill reaches everything
// it spawned.
type tree struct{ pgid int }

func newTree(cmd *exec.Cmd) *tree {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
	setDeathSignal(cmd.SysProcAttr)
	return &tree{}
}

// started records the group; it can't fail, as the group was made at fork.
func (t *tree) started(cmd *exec.Cmd) error {
	t.pgid = cmd.Process.Pid
	return nil
}

// kill kills the check's whole process group.
func (*tree) kill(cmd *exec.Cmd) error {
	return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}

// close kills whatever the check left running once it has finished, passing
// or not, matching the Windows job object: a check is one run and leaves no
// processes behind.
func (t *tree) close() {
	if t.pgid > 0 {
		_ = syscall.Kill(-t.pgid, syscall.SIGKILL)
	}
}
