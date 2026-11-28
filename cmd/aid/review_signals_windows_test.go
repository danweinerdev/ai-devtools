//go:build windows

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// hasConsole reports whether this process has a console that CTRL_BREAK can
// be sent through: GenerateConsoleCtrlEvent reaches only processes sharing it.
func hasConsole() bool {
	var pids [1]uint32
	n, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleProcessList").
		Call(uintptr(unsafe.Pointer(&pids[0])), 1)
	return n > 0
}

// TestInterruptStopsChecksOnWindows: CTRL_BREAK to aid while a check runs,
// which Go delivers as os.Interrupt, must cancel the check, kill what it
// started, and leave the task undone, as SIGINT does on Unix
// (review_signals_unix_test.go).
func TestInterruptStopsChecksOnWindows(t *testing.T) {
	if !hasConsole() {
		// In CI a skip would hide that interrupt handling went unproven.
		if os.Getenv("CI") != "" {
			t.Fatal("this process has no console, so CTRL_BREAK can't be sent; interrupt handling is unproven on Windows")
		}
		t.Skip("this process has no console, so CTRL_BREAK can't be sent")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r := newRepo(t)
	pidfile := filepath.Join(t.TempDir(), "pid")
	r.ok("init", "Feature")
	r.ok("add-task", "--id", "t", "--title", "t", "--footprint", "a.go", "--result", "r",
		"--check", `"`+self+`" aid-test-sleep-pid "`+pidfile+`"`)
	r.ok("claim-task", "t", "--holder", "h")

	cmd := exec.Command(aidBin, "complete-task", "t", "--holder", "h")
	cmd.Dir = r.dir
	// Its own process group, so the event reaches aid and its check and
	// not this test.
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
	var errOut bytes.Buffer
	cmd.Stderr = &errOut
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var pid int
	if !waitFor(20*time.Second, func() bool {
		b, err := os.ReadFile(pidfile)
		if err != nil {
			return false
		}
		pid, err = strconv.Atoi(strings.TrimSpace(string(b)))
		return err == nil
	}) {
		cmd.Process.Kill()
		t.Fatal("the check never started")
	}
	child, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		cmd.Process.Kill()
		t.Fatalf("the check's process is already gone: %v", err)
	}
	defer windows.CloseHandle(child)
	// Whatever happens below, never leave the check behind.
	t.Cleanup(func() { windows.TerminateProcess(child, 1) })

	start := time.Now()
	if err := windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(cmd.Process.Pid)); err != nil {
		cmd.Process.Kill()
		t.Fatalf("sending CTRL_BREAK: %v", err)
	}
	err = cmd.Wait()
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("aid took %s to stop", took)
	}
	ee, ok := err.(*exec.ExitError)
	if !ok || ee.ExitCode() != 1 {
		t.Fatalf("want a clean exit 1 (a refusal), got %v\n%s", err, errOut.String())
	}
	if ev, err := windows.WaitForSingleObject(child, 5000); err != nil || ev != windows.WAIT_OBJECT_0 {
		t.Fatalf("the check's process %d outlived aid (%d, %v)", pid, ev, err)
	}
	var shown []struct {
		State struct {
			Status string `json:"status"`
		} `json:"state"`
	}
	if err := json.Unmarshal([]byte(r.ok("show", "t", "--json")), &shown); err != nil || len(shown) != 1 {
		t.Fatalf("show: %v", err)
	}
	if shown[0].State.Status != "in-progress" {
		t.Fatalf("task is %s after an interrupted run, want in-progress", shown[0].State.Status)
	}
}

// waitFor polls cond for up to d.
func waitFor(d time.Duration, cond func() bool) bool {
	for deadline := time.Now().Add(d); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if cond() {
			return true
		}
	}
	return cond()
}
