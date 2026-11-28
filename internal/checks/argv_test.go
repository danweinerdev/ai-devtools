package checks

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// printed is what the aid-print-args helper received, one argument per line.
func printed(r Result) []string {
	out := strings.TrimRight(strings.ReplaceAll(r.Output, "\r\n", "\n"), "\n")
	if out == "" {
		return nil
	}
	return strings.Split(out, "\n")
}

func sameWords(a, b []string) bool {
	return strings.Join(a, "\x00") == strings.Join(b, "\x00") && len(a) == len(b)
}

func TestQuotedOperatorsAndSpacesReachTheProgramAsOneArgument(t *testing.T) {
	const arg = "package(x) & (test(/a/) | test(/b/)) < in > out"
	r := run(t, helper(t, "aid-print-args")+` "`+arg+`" next`, 0)
	if !r.Passed {
		t.Fatalf("check failed: %+v", r)
	}
	if got, want := printed(r), []string{arg, "next"}; !sameWords(got, want) {
		t.Fatalf("program got %q, want %q", got, want)
	}
}

// TestArgvIsEmptyWhenNothingRan pins Argv to what ran: a program that couldn't
// be found leaves no argument list, even though the check parsed into words.
func TestArgvIsEmptyWhenNothingRan(t *testing.T) {
	r := run(t, "aid-no-such-command-xyz --flag", 0)
	if r.Err == "" || len(r.Argv) != 0 {
		t.Fatalf("got %+v", r)
	}
}

func TestDollarAndGlobReachTheProgramLiterally(t *testing.T) {
	dir := t.TempDir()
	// A file the glob would match if anything expanded it.
	if err := os.WriteFile(filepath.Join(dir, "match.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", "/expanded-home")
	r := Run(context.Background(), dir, helper(t, "aid-print-args")+` $HOME *.txt`, 0)
	if !r.Passed {
		t.Fatalf("check failed: %+v", r)
	}
	if got, want := printed(r), []string{"$HOME", "*.txt"}; !sameWords(got, want) {
		t.Fatalf("program got %q, want %q", got, want)
	}
}

func TestUnquotedOperatorFailsWithoutStartingAnything(t *testing.T) {
	dir := t.TempDir()
	check := helper(t, "aid-touch first") + " && " + helper(t, "aid-touch second")
	r := Run(context.Background(), dir, check, 0)
	want := (&OperatorError{Check: check, Operator: "&&"}).Error()
	if r.Passed || r.ExitCode != -1 || r.Err != want || r.Command != check || len(r.Argv) != 0 {
		t.Fatalf("got %+v\nwant Err %q", r, want)
	}
	for _, f := range []string{"first", "second"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			t.Fatalf("%s was created: a process ran", f)
		}
	}
}

// copyHelper puts a copy of this test binary at root/rel.
func copyHelper(t *testing.T, root, rel string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	dst := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, src); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRelativeProgramPathIsResolvedAgainstRoot(t *testing.T) {
	root := t.TempDir()
	name := "helper"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	copyHelper(t, root, filepath.Join("bin", name))
	// The test process runs elsewhere, so a path resolved against its own
	// working directory would not find the program.
	if wd, _ := os.Getwd(); wd == root {
		t.Fatal("the test must run outside root")
	}
	for _, program := range []string{"bin/helper", "./bin/helper"} {
		r := Run(context.Background(), root, program+" aid-print-args from-root", 0)
		if !r.Passed {
			t.Fatalf("%s: %+v", program, r)
		}
		if got := printed(r); !sameWords(got, []string{"from-root"}) {
			t.Fatalf("%s: program got %q", program, got)
		}
	}
}

func TestArgvRecordsWhatRan(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r := run(t, helper(t, "aid-print-args")+` "two words" plain`, 0)
	if !r.Passed {
		t.Fatalf("check failed: %+v", r)
	}
	if want := []string{exe, "aid-print-args", "two words", "plain"}; !sameWords(r.Argv, want) {
		t.Fatalf("Argv %q, want %q", r.Argv, want)
	}
	if got := printed(r); !sameWords(got, r.Argv[2:]) {
		t.Fatalf("program got %q, Argv says %q", got, r.Argv[2:])
	}
}

func TestInvalidUTF8ReachesTheProgramUnchanged(t *testing.T) {
	unixOnly(t, "Windows command lines are UTF-16, so they can't carry invalid UTF-8")
	arg := "a\xffb\xc3"
	r := run(t, helper(t, "aid-print-args")+" "+arg+" '\xfe'", 0)
	if !r.Passed {
		t.Fatalf("check failed: %+v", r)
	}
	if got, want := printed(r), []string{arg, "\xfe"}; !sameWords(got, want) {
		t.Fatalf("program got %q, want %q", got, want)
	}
}

func TestEnvironmentAssignmentFailsWithoutStartingAnything(t *testing.T) {
	dir := t.TempDir()
	check := "AID_X=1 " + helper(t, "aid-touch ran")
	r := Run(context.Background(), dir, check, 0)
	if r.Passed || r.ExitCode != -1 || len(r.Argv) != 0 || !strings.Contains(r.Err, "environment assignment AID_X=") {
		t.Fatalf("got %+v", r)
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); err == nil {
		t.Fatal("a process ran")
	}
}

// Argv[0] records the program that ran, resolved; the program itself still
// gets argv[0] as written, as it would from a shell.
func TestArgvZeroIsTheResolvedProgramWhileTheProgramSeesItAsWritten(t *testing.T) {
	root := t.TempDir()
	copyHelper(t, root, filepath.Join("bin", "helper"+exeSuffix()))
	abs, err := filepath.Abs(filepath.Join(root, "bin", "helper"+exeSuffix()))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Join(root, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, program := range []string{"bin/helper", "./bin/helper", "helper"} {
		r := Run(context.Background(), root, program+" aid-print-argv0", 0)
		if !r.Passed {
			t.Fatalf("%s: %+v", program, r)
		}
		if got := printed(r); !sameWords(got, []string{program}) {
			t.Errorf("%s: the program saw argv[0] %q", program, got)
		}
		if want := []string{abs, "aid-print-argv0"}; !sameWords(r.Argv, want) {
			t.Errorf("%s: Argv %q, want %q", program, r.Argv, want)
		}
	}
}

// A program that only a relative PATH entry would find isn't run, and the
// error says where it is and how to name it.
//
// On Unix the empty PATH entry is the current directory; on Windows it is
// skipped, and cmd.exe's search of the current directory stands in for it.
func TestNotFoundNamesTheProgramARelativePathEntryWouldFind(t *testing.T) {
	root := t.TempDir()
	x := exeSuffix()
	copyHelper(t, root, filepath.Join("tools", "aid-tool-xyz"+x))
	copyHelper(t, root, "aid-here-xyz"+x)
	copyHelper(t, root, filepath.Join("my tools", "aid-blank-xyz"+x))
	sep := string(os.PathListSeparator)
	t.Setenv("PATH", "tools"+sep+sep+"my tools"+sep+os.Getenv("PATH"))
	dot, q := "."+string(filepath.Separator), "'"
	if runtime.GOOS == "windows" {
		q = `"`
	}
	for program, hint := range map[string]string{
		"aid-tool-xyz":  dot + filepath.Join("tools", "aid-tool-xyz"+x),
		"aid-here-xyz":  dot + "aid-here-xyz" + x,
		"aid-blank-xyz": q + dot + filepath.Join("my tools", "aid-blank-xyz"+x) + q,
	} {
		r := Run(context.Background(), root, program+" aid-exit 0", 0)
		if r.Passed || len(r.Argv) != 0 || !strings.Contains(r.Err, "executable file not found") ||
			!strings.Contains(r.Err, "write "+hint) || !strings.Contains(r.Err, "checked from the repository root") {
			t.Errorf("%s: got %+v, want a not-found error suggesting %s", program, r, hint)
		}
	}
	// A program nowhere at all gets no suggestion.
	if r := run(t, "aid-no-such-command-xyz", 0); strings.Contains(r.Err, "write ") {
		t.Errorf("got a suggestion for a missing program: %s", r.Err)
	}
}

// An open double quote fails the check on every platform, and nothing runs.
func TestUnterminatedQuoteFailsWithoutStartingAnything(t *testing.T) {
	dir := t.TempDir()
	r := Run(context.Background(), dir, helper(t, "aid-touch ran")+` "a b  `, 0)
	if r.Passed || r.ExitCode != -1 || len(r.Argv) != 0 || !strings.Contains(r.Err, "unterminated quote") {
		t.Fatalf("got %+v", r)
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); err == nil {
		t.Fatal("a process ran")
	}
}

// exeSuffix is what a copy of the helper needs in its name to be found as a
// program: .exe on Windows, nothing elsewhere.
func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}
