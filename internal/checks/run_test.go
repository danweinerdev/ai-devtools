package checks

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// unixOnly skips a test of behaviour only Unix has.
func unixOnly(t *testing.T, why string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip(why)
	}
}

func run(t *testing.T, command string, timeout time.Duration) Result {
	t.Helper()
	return Run(context.Background(), t.TempDir(), command, timeout)
}

func TestPassAndFailByExitCode(t *testing.T) {
	if r := run(t, helper(t, "aid-exit 0"), 0); !r.Passed || r.ExitCode != 0 || r.Err != "" {
		t.Fatalf("pass: %+v", r)
	}
	if r := run(t, helper(t, "aid-exit 3"), 0); r.Passed || r.ExitCode != 3 || r.TimedOut {
		t.Fatalf("fail: %+v", r)
	}
}

func TestCommandNotFound(t *testing.T) {
	r := run(t, "aid-no-such-command-xyz", 0)
	if r.Passed || r.ExitCode != -1 || !strings.Contains(r.Err, "aid-no-such-command-xyz") {
		t.Fatalf("got %+v", r)
	}
}

func TestUnstartableRecordsErr(t *testing.T) {
	r := Run(context.Background(), filepath.Join(t.TempDir(), "missing"), helper(t, "aid-exit 0"), 0)
	// The start failed, so nothing ran and Argv must say nothing.
	if r.Passed || r.Err == "" || r.ExitCode != -1 || len(r.Argv) != 0 {
		t.Fatalf("got %+v", r)
	}
}

// A timeout kills the check's whole tree promptly: the process group on Unix,
// the Job Object on Windows. The grandchild shares the check's output, so if it
// survived, Run would also wait on the open pipe.
func TestTimeoutKillsGrandchildrenPromptly(t *testing.T) {
	dir := t.TempDir()
	started, marker := filepath.Join(dir, "started"), filepath.Join(dir, "survived")
	const timeout, delay = 2 * time.Second, 3 * time.Second
	begin := time.Now()
	r := Run(context.Background(), dir, helper(t, "aid-grandchild "+quoted(started)+" "+quoted(marker)+" 3000"), timeout)
	if elapsed := time.Since(begin); elapsed > timeout+3*time.Second {
		t.Fatalf("Run took %s", elapsed)
	}
	if !r.TimedOut || r.Passed {
		t.Fatalf("got %+v", r)
	}
	if _, err := os.Stat(started); err != nil {
		t.Fatal("the grandchild never started, so this test would prove nothing")
	}
	// The grandchild writes the marker delay after it started, which was
	// before the timeout; wait past that.
	time.Sleep(time.Until(begin.Add(timeout + delay + time.Second)))
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a grandchild outlived the timeout")
	}
}

func TestCancelIsNotATimeout(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()
	r := Run(ctx, t.TempDir(), helper(t, "aid-sleep 30000"), 0)
	if r.Passed || r.TimedOut || r.Err != "cancelled" {
		t.Fatalf("got %+v", r)
	}
}

func TestRunsFromRoot(t *testing.T) {
	dir := t.TempDir()
	r := Run(context.Background(), dir, helper(t, "aid-pwd"), 0)
	got, err := os.Stat(strings.TrimSpace(r.Output))
	if err != nil {
		t.Fatalf("pwd %q: %v (%+v)", r.Output, err, r)
	}
	want, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(got, want) {
		t.Fatalf("pwd %q, want %q", r.Output, dir)
	}
}

func TestStdinIsClosed(t *testing.T) {
	start := time.Now()
	r := run(t, helper(t, "aid-cat"), 5*time.Second)
	if !r.Passed || r.Output != "" || time.Since(start) > 2*time.Second {
		t.Fatalf("the check waited on stdin: %+v", r)
	}
}

func TestCapturesStdoutAndStderr(t *testing.T) {
	r := run(t, helper(t, "aid-out-err"), 0)
	if !strings.Contains(r.Output, "out") || !strings.Contains(r.Output, "err") {
		t.Fatalf("output %q", r.Output)
	}
}

func TestOutputKeepsTheTail(t *testing.T) {
	r := run(t, helper(t, "aid-lines 20000"), 0)
	if !strings.HasPrefix(r.Output, "[… ") || !strings.Contains(r.Output, "truncated") || !strings.HasSuffix(r.Output, "LAST\n") {
		t.Fatalf("head %q tail %q", r.Output[:min(40, len(r.Output))], r.Output[max(0, len(r.Output)-20):])
	}
	body := r.Output[strings.Index(r.Output, "\n")+1:]
	if len(body) != outputLimit {
		t.Fatalf("kept %d bytes, want %d", len(body), outputLimit)
	}
}

func TestRunAllContinuesAfterFailure(t *testing.T) {
	failing := helper(t, "aid-exit 1")
	rs := RunAll(context.Background(), t.TempDir(), []string{helper(t, "aid-exit 0"), failing, helper(t, "aid-exit 0")}, 0)
	if len(rs) != 3 || !rs[0].Passed || rs[1].Passed || !rs[2].Passed || rs[1].Command != failing {
		t.Fatalf("got %+v", rs)
	}
}

// A check that passes leaves nothing running: the background loop it started
// is killed with the group or job once the check ends.
func TestPassingCheckLeavesNoProcesses(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "alive")
	// The loop writes the marker every 20ms for as long as it lives. The
	// check only exits once the loop has written it, so the loop is provably
	// running when the check passes.
	if r := Run(context.Background(), t.TempDir(), helper(t, "aid-background "+quoted(marker)), 10*time.Second); !r.Passed {
		t.Fatalf("check failed: %+v", r)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("the background loop never ran, so this test would prove nothing")
	}
	// Windows may refuse the remove for a moment while the dying loop still
	// has the file open.
	for deadline := time.Now().Add(2 * time.Second); os.Remove(marker) != nil; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the marker can't be removed: a process is still writing it")
		}
	}
	time.Sleep(500 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a process the passing check started is still running")
	}
}

func TestExitZeroPassesEvenIfTheContextExpiredAfter(t *testing.T) {
	for _, ctxErr := range []error{context.DeadlineExceeded, context.Canceled} {
		if r := classify(nil, ctxErr); !r.Passed || r.ExitCode != 0 || r.TimedOut || r.Err != "" {
			t.Errorf("exit 0 with ctx %v: got %+v", ctxErr, r)
		}
	}
	failed := errors.New("signal: killed")
	if r := classify(failed, context.DeadlineExceeded); r.Passed || !r.TimedOut {
		t.Errorf("killed by the timeout: got %+v", r)
	}
	if r := classify(failed, context.Canceled); r.Passed || r.TimedOut || r.Err != "cancelled" {
		t.Errorf("killed by a cancel: got %+v", r)
	}
	if r := classify(failed, nil); r.Passed || r.Err != "signal: killed" {
		t.Errorf("failed to run: got %+v", r)
	}
}

func TestOutputTailNeverSplitsARune(t *testing.T) {
	tl := &tail{limit: 10}
	// "é" is two bytes; 7 of them are 14 bytes, so a plain byte cut at 10
	// would start inside the third character.
	tl.Write([]byte(strings.Repeat("é", 7)))
	s := tl.String()
	body := s[strings.Index(s, "\n")+1:]
	if !utf8.ValidString(body) || body != strings.Repeat("é", 5) {
		t.Fatalf("kept %q (%d bytes)", body, len(body))
	}
	// Writes that split a character between them are handled too.
	tl = &tail{limit: 3}
	tl.Write([]byte("aé"[:2]))
	tl.Write([]byte("aé"[2:] + "bc"))
	if body := tl.String()[strings.Index(tl.String(), "\n")+1:]; !utf8.ValidString(body) {
		t.Fatalf("kept invalid UTF-8 %q", body)
	}
}
