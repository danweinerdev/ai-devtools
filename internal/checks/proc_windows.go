//go:build windows

package checks

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Words reads check as Windows will run it, into the program and its
// arguments: by cmd.exe's rules when the program is written as a .bat or .cmd
// script, by the rule programs use for their own command line otherwise. It
// refuses what that reader would act on: a check is one program and its
// arguments, never a pipeline.
func Words(check string) ([]string, error) { return windowsCheckWords(check) }

// newCommand returns the process that runs check and the argv to report, or an
// error, and nothing to run, when the check doesn't parse, the program can't be
// found, or the line is refused by the reader of the program it resolves to.
// The reported argv[0] is always the resolved absolute path of the program.
//
// The program is resolved from root, PATHEXT included. Most programs get the
// check line itself, without its leading blanks, as their command line, so they
// read their arguments exactly as written rather than as os/exec would re-quote
// them; the reported arguments are that same line as an MSVC-rule program reads
// it. Trailing blanks stay, and the rule skips them: a quote left open, which
// would keep them, is refused.
//
// cmd.exe itself, as the program, is read by cmd.exe's rules (readCmd) and
// started with the line as written, trimmed of blanks at both ends: it is the
// shell the check asked for, so nothing is wrapped around it. The reported
// arguments are what cmd.exe gets: its switches, then the command after /c,
// /k or /r as one string.
//
// A program that resolves to a .bat or .cmd script, written as one or found
// through PATHEXT as npm finds npm.cmd, is run by cmd.exe, so the line is read
// by cmd.exe's rules (CmdWords) and refused if they refuse it. The script's
// resolved path, quoted, replaces the program as written, so cmd.exe can't pick
// a different file, and the rest of the line follows exactly as written. That
// line is handed to cmd.exe explicitly, as cmd.exe /d /e:on /v:off /s /c "line":
// left to CreateProcess, a script runs as cmd.exe /c line, and /c without /s
// strips the line's first and last quote whenever it has more than two, which
// shifts every quote after the first and can put a quoted & outside quotes.
// With /s the outer pair added here is the one stripped. /d skips AutoRun
// commands and /v:off keeps ! literal. The argv is the resolved path and the
// arguments as the script reads them.
func newCommand(ctx context.Context, root, check string) (*exec.Cmd, []string, error) {
	words, err := windowsCheckWords(check)
	if err != nil {
		return nil, nil, err
	}
	path, err := resolve(root, words[0])
	if err != nil {
		return nil, nil, err
	}
	// The resolved path is judged too: a PATH entry could add a stream name
	// the program as written didn't have. The script and cmd.exe checks below
	// are by the resolved file's name.
	if err := programPathProblem(check, path); err != nil {
		return nil, nil, err
	}
	switch {
	case isScript(path):
		return scriptCommand(ctx, check, path)
	case isCmd(path):
		// Read again: the program may only have become cmd.exe on resolving.
		_, _, args, err := readCmd(check, true)
		if err != nil {
			return nil, nil, fmt.Errorf("%w (the program is %s)", err, path)
		}
		cmd := exec.CommandContext(ctx, path)
		cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: strings.Trim(check, " \t")}
		return cmd, append([]string{path}, args...), nil
	}
	// Read again by the MSVC rule: a program written like a script or cmd.exe
	// may have resolved to neither.
	_, args, err := WindowsWords(check)
	if err != nil {
		return nil, nil, fmt.Errorf("%w (the program is %s)", err, path)
	}
	cmd := exec.CommandContext(ctx, path)
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: strings.TrimLeft(check, " \t")}
	return cmd, append([]string{path}, args...), nil
}

// scriptCommand runs check, whose program resolved to the script at path,
// through cmd.exe; see newCommand.
func scriptCommand(ctx context.Context, check, path string) (*exec.Cmd, []string, error) {
	_, rest, args, err := readCmd(check, false)
	if err != nil {
		return nil, nil, fmt.Errorf("%w (the program is the script %s, which cmd.exe runs)", err, path)
	}
	line := `"` + path + `"` + rest
	if err := cmdProblem(line); err != nil {
		return nil, nil, fmt.Errorf("check %q runs the script %s, whose path has a character cmd.exe would act on: %w", check, path, err)
	}
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, nil, fmt.Errorf("finding cmd.exe to run the script %s: %w", path, err)
	}
	cmd := exec.CommandContext(ctx, filepath.Join(sys, "cmd.exe"))
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd.exe /d /e:on /v:off /s /c "` + line + `"`}
	return cmd, append([]string{path}, args...), nil
}

// tree puts the check in a Job Object created with KILL_ON_JOB_CLOSE, so
// terminating or closing the job ends everything the check started.
//
// The program is started suspended and only resumed once it is in the job, so
// nothing it spawns can escape the job by starting before the assignment.
type tree struct {
	job windows.Handle // 0 when the job couldn't be made; kill falls back to the process
}

func newTree(cmd *exec.Cmd) *tree {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_SUSPENDED
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return &tree{}
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		return &tree{}
	}
	return &tree{job: job}
}

// started assigns the suspended process to the job, then resumes it. The
// assignment is best effort, as before: without it kill still reaches the
// process itself. A failure to resume is returned, and the caller kills the
// process rather than leave it suspended.
func (t *tree) started(cmd *exec.Cmd) error {
	pid := uint32(cmd.Process.Pid)
	if t.job != 0 {
		if h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, pid); err == nil {
			_ = windows.AssignProcessToJobObject(t.job, h)
			windows.CloseHandle(h)
		}
	}
	return resumeProcess(pid)
}

// resumeProcess is resume, through a variable only so a test can make the
// resume fail and prove the suspended process is killed rather than left.
var resumeProcess = resume

// resume resumes every thread of a process started suspended, which has just
// its main thread. os/exec closes the thread handle CreateProcess returned, so
// the thread is found through a snapshot. The pid can't have been reused: the
// os.Process holds a handle to the process until Wait.
func resume(pid uint32) error {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return fmt.Errorf("resuming the check's process: %w", err)
	}
	defer windows.CloseHandle(snap)
	entry := windows.ThreadEntry32{Size: uint32(unsafe.Sizeof(windows.ThreadEntry32{}))}
	resumed := 0
	var failed error
	for err = windows.Thread32First(snap, &entry); err == nil; err = windows.Thread32Next(snap, &entry) {
		if entry.OwnerProcessID != pid {
			continue
		}
		th, openErr := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, entry.ThreadID)
		if openErr != nil {
			failed = openErr
			continue
		}
		_, resumeErr := windows.ResumeThread(th)
		windows.CloseHandle(th)
		if resumeErr != nil {
			failed = resumeErr
			continue
		}
		resumed++
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return fmt.Errorf("resuming the check's process: %w", err)
	}
	if failed != nil {
		return fmt.Errorf("resuming the check's process: %w", failed)
	}
	if resumed == 0 {
		return errors.New("resuming the check's process: no thread found")
	}
	return nil
}

// kill terminates the job, and the process directly in case it never joined.
func (t *tree) kill(cmd *exec.Cmd) error {
	if t.job != 0 {
		_ = windows.TerminateJobObject(t.job, 1)
	}
	return cmd.Process.Kill()
}

// close releases the job; KILL_ON_JOB_CLOSE ends anything still in it.
func (t *tree) close() {
	if t.job != 0 {
		windows.CloseHandle(t.job)
		t.job = 0
	}
}
