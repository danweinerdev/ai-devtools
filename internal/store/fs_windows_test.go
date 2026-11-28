//go:build windows

package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// holdOpen opens path the way a reader, indexer or antivirus might: without
// FILE_SHARE_DELETE, so Windows refuses to replace the file until it's closed.
func holdOpen(t *testing.T, path string) windows.Handle {
	t.Helper()
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// A replace that Windows refuses because another process briefly holds the
// target open is retried until the holder lets go.
func TestAtomicReplaceRetriesWhileTheTargetIsHeldOpen(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tasks.json")
	if err := WriteAtomic(path, []byte("original\n")); err != nil {
		t.Fatal(err)
	}
	h := holdOpen(t, path)
	const hold = 300 * time.Millisecond
	go func() { time.Sleep(hold); windows.CloseHandle(h) }()
	start := time.Now()
	if err := WriteAtomic(path, []byte("new\n")); err != nil {
		t.Fatalf("the replace wasn't retried until the holder closed: %v", err)
	}
	if took := time.Since(start); took < hold-50*time.Millisecond {
		t.Fatalf("the replace succeeded after %s, while the target was still held: the hold proved nothing", took)
	}
	if got, _ := os.ReadFile(path); string(got) != "new\n" {
		t.Fatalf("target is %q", got)
	}
	assertNoTemps(t, dir)
}

// A target held open past the retry window fails the write and leaves the
// target as it was.
func TestAtomicReplaceGivesUpAfterTheRetryWindow(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tasks.json")
	if err := WriteAtomic(path, []byte("original\n")); err != nil {
		t.Fatal(err)
	}
	h := holdOpen(t, path)
	defer windows.CloseHandle(h)
	start := time.Now()
	if err := WriteAtomic(path, []byte("new\n")); err == nil {
		t.Fatal("the replace succeeded while the target was held open")
	}
	if took := time.Since(start); took < replaceRetryWindow-100*time.Millisecond {
		t.Fatalf("gave up after %s, before the %s retry window", took, replaceRetryWindow)
	}
	if got, _ := os.ReadFile(path); string(got) != "original\n" {
		t.Fatalf("target changed to %q", got)
	}
	assertNoTemps(t, dir)
}
