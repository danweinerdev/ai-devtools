package checks

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"
)

// TestMain doubles as two helper processes, so tests start a real program of
// their own instead of relying on what the machine has installed.
//
//   - With AID_CHECKS_HELPER_DIR set it runs one long check, so a test can
//     SIGKILL it mid-check (deathsig_linux_test.go).
//   - With a first argument naming a helper mode it acts as a check's program:
//     aid-print-args prints each later argument on its own line;
//     aid-print-argv0 prints the argv[0] it was started with; aid-exit N
//     exits with N; aid-touch F creates F in the working directory. The rest,
//     in helperMode, stand in for what a check's program does with processes,
//     the working directory, stdin and output.
func TestMain(m *testing.M) {
	if dir := os.Getenv("AID_CHECKS_HELPER_DIR"); dir != "" {
		// The shell records its PID and execs sleep, so the PID is the check.
		Run(context.Background(), dir, `sh -c 'echo $$ > pid; exec sleep 30'`, time.Minute)
		os.Exit(0)
	}
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "aid-print-args":
			for _, a := range os.Args[2:] {
				fmt.Println(a)
			}
			os.Exit(0)
		case "aid-exit":
			code, err := strconv.Atoi(os.Args[2])
			if err != nil {
				os.Exit(100)
			}
			os.Exit(code)
		case "aid-print-argv0":
			fmt.Println(os.Args[0])
			os.Exit(0)
		case "aid-touch":
			if err := os.WriteFile(os.Args[2], nil, 0o644); err != nil {
				os.Exit(101)
			}
			os.Exit(0)
		default:
			if helperMode(os.Args[1], os.Args[2:]) {
				os.Exit(0)
			}
		}
	}
	os.Exit(m.Run())
}

// helper is a check that starts this test binary in a helper mode, with the
// path double-quoted, which reads the same on every platform for a path
// without quotes, backslash escapes or dollars.
func helper(t *testing.T, mode string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return `"` + exe + `" ` + mode
}

// helperMode runs one of the process helper modes and reports whether name
// was one; a failure exits non-zero.
//
//   - aid-sleep MS sleeps MS milliseconds.
//   - aid-grandchild STARTED MARKER MS starts a grandchild (aid-delayed-touch)
//     that shares its stdout and stderr, then sleeps a minute.
//   - aid-delayed-touch STARTED MARKER MS creates STARTED, sleeps MS
//     milliseconds, then creates MARKER: a survivor of a kill leaves MARKER.
//   - aid-background MARKER starts aid-touch-loop MARKER with no stdio and
//     exits 0 once MARKER exists, so the loop is provably running.
//   - aid-touch-loop MARKER creates MARKER every 20ms, forever.
//   - aid-pwd prints the working directory.
//   - aid-cat copies stdin to stdout.
//   - aid-out-err prints "out" to stdout and "err" to stderr.
//   - aid-lines N prints lines line0 … lineN-1, then LAST.
func helperMode(name string, args []string) bool {
	fail := func(err error) {
		fmt.Fprintln(os.Stderr, name+":", err)
		os.Exit(102)
	}
	ms := func(s string) time.Duration {
		n, err := strconv.Atoi(s)
		if err != nil {
			fail(err)
		}
		return time.Duration(n) * time.Millisecond
	}
	self := func(stdio bool, args ...string) {
		exe, err := os.Executable()
		if err != nil {
			fail(err)
		}
		cmd := exec.Command(exe, args...)
		if stdio {
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		}
		if err := cmd.Start(); err != nil {
			fail(err)
		}
	}
	touch := func(path string) {
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			fail(err)
		}
	}
	switch name {
	case "aid-sleep":
		time.Sleep(ms(args[0]))
	case "aid-grandchild":
		self(true, "aid-delayed-touch", args[0], args[1], args[2])
		time.Sleep(time.Minute)
	case "aid-delayed-touch":
		touch(args[0])
		time.Sleep(ms(args[2]))
		touch(args[1])
	case "aid-background":
		self(false, "aid-touch-loop", args[0])
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			if _, err := os.Stat(args[0]); err == nil {
				break
			}
			if time.Now().After(deadline) {
				fail(errors.New("the loop never wrote its marker"))
			}
		}
	case "aid-touch-loop":
		for {
			_ = os.WriteFile(args[0], nil, 0o644)
			time.Sleep(20 * time.Millisecond)
		}
	case "aid-pwd":
		wd, err := os.Getwd()
		if err != nil {
			fail(err)
		}
		fmt.Println(wd)
	case "aid-cat":
		if _, err := io.Copy(os.Stdout, os.Stdin); err != nil {
			fail(err)
		}
	case "aid-out-err":
		fmt.Println("out")
		fmt.Fprintln(os.Stderr, "err")
	case "aid-lines":
		n, err := strconv.Atoi(args[0])
		if err != nil {
			fail(err)
		}
		w := bufio.NewWriter(os.Stdout)
		for i := 0; i < n; i++ {
			fmt.Fprintf(w, "line%d\n", i)
		}
		fmt.Fprintln(w, "LAST")
		if err := w.Flush(); err != nil {
			fail(err)
		}
	default:
		return false
	}
	return true
}

// quoted double-quotes a path for a check, which reads the same on every
// platform for a path without quotes, backslash escapes or dollars.
func quoted(path string) string { return `"` + path + `"` }
