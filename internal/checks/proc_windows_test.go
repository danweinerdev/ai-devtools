//go:build windows

package checks

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// script writes a batch file that prints its first two arguments, then, if
// marker is set, creates it, so a test can tell whether it ran.
func script(t *testing.T, dir, name, marker string) string {
	t.Helper()
	body := "@echo off\r\necho %1\r\necho %2\r\n"
	if marker != "" {
		body += "type nul > " + marker + "\r\n"
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func lines(r Result) []string {
	return strings.Split(strings.TrimRight(strings.ReplaceAll(r.Output, "\r\n", "\n"), "\n"), "\n")
}

// cmd.exe gets the script's resolved path and the arguments as written, and
// a quoted & stays quoted even with more than two quotes on the line, where a
// bare cmd /c would strip the first and last quote and run "z".
func TestScriptRunsThroughCmdWithItsArgumentsIntact(t *testing.T) {
	root := t.TempDir()
	path := script(t, root, "t.bat", "")
	r := Run(context.Background(), root, `.\t.bat "x" "y & z"`, 0)
	if !r.Passed {
		t.Fatalf("check failed: %+v", r)
	}
	if got, want := lines(r), []string{`"x"`, `"y & z"`}; !sameWords(got, want) {
		t.Fatalf("script printed %q, want %q", got, want)
	}
	abs, _ := filepath.Abs(path)
	if want := []string{abs, `"x"`, `"y & z"`}; !sameWords(r.Argv, want) {
		t.Fatalf("Argv %q, want %q", r.Argv, want)
	}
}

// A bare name that only resolves to a script when it runs is held to cmd.exe's
// rules then: the refusal fails the check and the script never runs.
func TestProgramResolvingToAScriptIsRefusedByCmdRules(t *testing.T) {
	root, bin := t.TempDir(), t.TempDir()
	script(t, bin, "aidtool.cmd", filepath.Join(root, "ran"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	r := Run(context.Background(), root, `aidtool "%X%"`, 0)
	if r.Passed || r.ExitCode != -1 || len(r.Argv) != 0 || !strings.Contains(r.Err, `"%"`) {
		t.Fatalf("got %+v", r)
	}
	if _, err := os.Stat(filepath.Join(root, "ran")); err == nil {
		t.Fatal("the script ran")
	}
	// The same script with a line cmd.exe accepts does run.
	if r := Run(context.Background(), root, `aidtool "a b"`, 0); !r.Passed || lines(r)[0] != `"a b"` {
		t.Fatalf("got %+v", r)
	}
}

func TestDriveRelativeProgramIsRefused(t *testing.T) {
	r := Run(context.Background(), t.TempDir(), `C:tool.exe x`, 0)
	if r.Passed || len(r.Argv) != 0 || !strings.Contains(r.Err, "relative to a drive's current directory") {
		t.Fatalf("got %+v", r)
	}
}

// cmd.exe as the program runs the line as written: its quoted command is
// one span, which cmd.exe strips and runs, both commands included.
func TestCmdAsTheProgramRunsTheQuotedCommand(t *testing.T) {
	r := run(t, `cmd /d /c "echo one&& echo two"`, 0)
	if !r.Passed {
		t.Fatalf("check failed: %+v", r)
	}
	if got := lines(r); !sameWords(got, []string{"one", "two"}) {
		t.Fatalf("printed %q", got)
	}
	if len(r.Argv) != 4 || !strings.EqualFold(filepath.Base(r.Argv[0]), "cmd.exe") || r.Argv[3] != `"echo one&& echo two"` {
		t.Fatalf("Argv %q", r.Argv)
	}
}

// A script's quoted argument with a ^ reaches it intact through /s /c: the
// outer quotes aid adds are the ones cmd.exe strips, so the ^ stays quoted.
func TestScriptGetsAQuotedCaretIntact(t *testing.T) {
	root := t.TempDir()
	script(t, root, "t.bat", "")
	r := Run(context.Background(), root, `.\t.bat "a^b"`, 0)
	if !r.Passed || lines(r)[0] != `"a^b"` {
		t.Fatalf("got %+v", r)
	}
}

// A program in the repository root, which a Windows shell would find, isn't
// looked up there; the error says how to write it.
func TestNotFoundSuggestsTheProgramInTheRoot(t *testing.T) {
	root := t.TempDir()
	copyHelper(t, root, "aid-root-xyz.exe")
	r := Run(context.Background(), root, "aid-root-xyz aid-exit 0", 0)
	if r.Passed || !strings.Contains(r.Err, `write .\aid-root-xyz.exe`) {
		t.Fatalf("got %+v", r)
	}
}

// When resuming the suspended program fails, none of its code ran: Run kills
// it, waits for it, and reports nothing as having run. A process left
// suspended would never exit, so Run returning at all shows it was killed.
func TestFailedResumeKillsTheProcessAndReportsNothingRan(t *testing.T) {
	failure := errors.New("resuming the check's process: injected failure")
	resumeProcess = func(uint32) error { return failure }
	t.Cleanup(func() { resumeProcess = resume })

	dir := t.TempDir()
	done := make(chan Result, 1)
	go func() { done <- Run(context.Background(), dir, helper(t, "aid-touch ran"), time.Minute) }()
	var r Result
	select {
	case r = <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("Run never returned: the suspended process was left behind")
	}
	if r.Passed || r.TimedOut || r.ExitCode != -1 || len(r.Argv) != 0 || r.Err != failure.Error() {
		t.Fatalf("got %+v", r)
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); err == nil {
		t.Fatal("the program ran although it was never resumed")
	}
}

// x.bat::$DATA is x.bat's own content, so Windows would run it as the script,
// but isScript can't see the .bat behind the stream name: the check is refused
// and nothing runs, rather than running a script past cmd.exe's rules.
func TestProgramNamingAStreamFailsWithoutStartingAnything(t *testing.T) {
	root := t.TempDir()
	marker := filepath.Join(root, "ran")
	script(t, root, "x.bat", marker)
	for _, check := range []string{`.\x.bat::$DATA`, `.\x.bat:stream a`} {
		r := Run(context.Background(), root, check, 0)
		if r.Passed || r.ExitCode != -1 || len(r.Argv) != 0 || !strings.Contains(r.Err, "NTFS stream") {
			t.Fatalf("%s: got %+v", check, r)
		}
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the script ran")
	}
}
