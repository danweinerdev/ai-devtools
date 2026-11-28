// Package checks runs a task's checks: non-interactive commands run from the
// repository root that pass or fail by exit code.
//
// A check is one program and its arguments, never a shell pipeline. Run splits
// it into words by the quoting rule of the platform it runs on and starts the
// program directly, with no shell in between, so a quoted &, |, < or > reaches
// the program intact and an unquoted one fails the check instead of silently
// running only part of it.
package checks

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	// DefaultTimeout bounds a check when the caller gives no timeout.
	DefaultTimeout = 10 * time.Minute
	// outputLimit is how much output a Result keeps: the tail, where a
	// failing test run puts its summary.
	outputLimit = 64 << 10
	// waitDelay bounds the wait for output pipes after the process is gone,
	// in case something escaped the kill and still holds them.
	waitDelay = 5 * time.Second
)

// Result is one check's outcome.
type Result struct {
	Command  string
	Argv     []string // the program and arguments as run; empty when no process was started (a check that didn't parse, a program that wasn't found, a start that failed)
	Passed   bool
	ExitCode int // -1 when the command didn't exit normally
	TimedOut bool
	Output   string // combined stdout and stderr, last 64 KiB
	Duration time.Duration
	Err      string // set when the command couldn't be run at all
}

// Run runs command with root as the working directory, stdin from the null
// device, and the inherited environment. The command is split into a program
// and its arguments by the platform's rule (see newCommand) and started directly;
// one that doesn't parse, or whose program can't be found or is refused, fails
// with the error and starts nothing. The program is resolved from root: a path
// is relative to root, and a bare name is looked up in PATH. Argv is reported
// only when the program ran. On timeout or cancellation the whole process tree is
// killed, so a check that spawned a server can't outlive it. Zero timeout means
// DefaultTimeout.
func Run(ctx context.Context, root, command string, timeout time.Duration) Result {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd, argv, err := newCommand(ctx, root, command)
	if err != nil {
		return Result{Command: command, ExitCode: -1, Err: err.Error()}
	}
	cmd.Dir = root
	cmd.Stdin = nil // exec connects a nil Stdin to the null device
	out := &tail{limit: outputLimit}
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = waitDelay
	procs := newTree(cmd)
	defer procs.close()
	cmd.Cancel = func() error { return procs.kill(cmd) }

	start := time.Now()
	err = cmd.Start()
	ran := false
	if err == nil {
		if err = procs.started(cmd); err != nil {
			// The process is held suspended, so none of its code ran: never
			// leave it behind.
			_ = procs.kill(cmd)
			_ = cmd.Wait()
		} else {
			ran = true
			err = cmd.Wait()
		}
	}
	res := classify(err, ctx.Err())
	res.Command, res.Duration, res.Output = command, time.Since(start), out.String()
	if ran {
		res.Argv = argv // what ran; when nothing did, nothing is reported
	}
	return res
}

// resolve finds the program a check names, from root rather than from aid's own
// working directory: a name with a path separator or a drive is a file, relative
// to root unless absolute; a bare name is looked up in PATH. Relative PATH
// entries are skipped, as os/exec refuses them, since they would name different
// directories for aid and for the check. Each candidate goes through
// exec.LookPath, which checks it is executable and, on Windows, tries PATHEXT.
//
// On Windows a drive-relative program (C:foo, \foo) is refused: it names a
// file through a current directory that isn't root's.
func resolve(root, program string) (string, error) {
	if runtime.GOOS == "windows" && driveRelative(program) {
		return "", fmt.Errorf("program %q is relative to a drive's current directory, not to the repository root: write it relative to the root or as a full path", program)
	}
	if strings.ContainsAny(program, "/"+string(filepath.Separator)) || filepath.VolumeName(program) != "" {
		path := program
		if !filepath.IsAbs(path) {
			abs, err := filepath.Abs(root)
			if err != nil {
				return "", err
			}
			path = filepath.Join(abs, path)
		}
		return exec.LookPath(path)
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		if path, err := exec.LookPath(filepath.Join(dir, program)); err == nil {
			return path, nil
		}
	}
	return "", notFound(root, program)
}

// notFound is the error for a bare program name PATH doesn't have. When a
// relative PATH entry, checked from the repository root, or on Windows the root
// itself, which cmd.exe searches before PATH, has the program, the error says
// where it is and how to write it, since a check only looks in absolute PATH
// entries.
func notFound(root, program string) error {
	err := &exec.Error{Name: program, Err: exec.ErrNotFound}
	abs, absErr := filepath.Abs(root)
	if absErr != nil {
		return err
	}
	type place struct{ dir, what string }
	var places []place
	if runtime.GOOS == "windows" {
		places = append(places, place{".", "cmd.exe, which searches the current directory before PATH,"})
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" {
			if runtime.GOOS == "windows" {
				continue // Windows skips empty entries
			}
			places = append(places, place{".", "the empty PATH entry (the current directory)"})
		} else if !filepath.IsAbs(dir) {
			places = append(places, place{dir, fmt.Sprintf("the relative PATH entry %q", dir)})
		}
	}
	for _, p := range places {
		found, lookErr := exec.LookPath(filepath.Join(abs, p.dir, program))
		if lookErr != nil {
			continue
		}
		rel, relErr := filepath.Rel(abs, found)
		if relErr != nil {
			continue
		}
		if rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			rel = "." + string(filepath.Separator) + rel
		}
		write := rel
		if strings.ContainsAny(rel, " \t") {
			if runtime.GOOS == "windows" {
				write = `"` + rel + `"`
			} else {
				write = "'" + rel + "'"
			}
		}
		return fmt.Errorf("%w; %s would find it at %s (checked from the repository root), but a check's program is looked up in absolute PATH entries only: write %s", err, p.what, rel, write)
	}
	return err
}

// classify turns the process result into a Result. The process decides first:
// a command that exited 0 passed, even if the context expired a moment after.
// Only a failed run is blamed on the timeout or cancellation, when there was
// one, since the kill is what made it fail.
func classify(err, ctxErr error) Result {
	res := Result{ExitCode: -1}
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		res.Passed, res.ExitCode = true, 0
	case ctxErr != nil:
		res.TimedOut = errors.Is(ctxErr, context.DeadlineExceeded)
		if !res.TimedOut {
			res.Err = "cancelled"
		}
	case errors.As(err, &exitErr):
		res.ExitCode = exitErr.ExitCode()
	default:
		res.Err = err.Error()
	}
	return res
}

// RunAll runs every command in order, continuing after failures so the
// report is complete.
func RunAll(ctx context.Context, root string, commands []string, timeout time.Duration) []Result {
	results := make([]Result, 0, len(commands))
	for _, c := range commands {
		results = append(results, Run(ctx, root, c, timeout))
	}
	return results
}

// tail keeps the last limit bytes written to it. Stdout and stderr share it.
type tail struct {
	mu      sync.Mutex
	limit   int
	buf     []byte
	dropped int64
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - t.limit; over > 0 {
		// Never start the kept tail mid-character: skip to the next rune
		// start, keeping slightly less than the limit.
		for over < len(t.buf) && !utf8.RuneStart(t.buf[over]) {
			over++
		}
		t.dropped += int64(over)
		t.buf = append(t.buf[:0], t.buf[over:]...)
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.dropped == 0 {
		return string(t.buf)
	}
	return fmt.Sprintf("[… %d bytes of earlier output truncated …]\n", t.dropped) + string(t.buf)
}
