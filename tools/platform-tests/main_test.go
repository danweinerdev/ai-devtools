package main

import (
	"encoding/json"
	"strings"
	"testing"
	"testing/fstest"
)

const mod = "example.com/m/"

// stream builds go test -json lines: each step is "action package test", with
// test "-" for a package-level event; an output step is "output package test
// text".
func stream(t *testing.T, steps ...string) string {
	t.Helper()
	var b strings.Builder
	for _, s := range steps {
		f := strings.SplitN(s, " ", 4)
		ev := map[string]string{"Action": f[0], "Package": mod + f[1]}
		if f[2] != "-" {
			ev["Test"] = f[2]
		}
		if len(f) == 4 {
			ev["Output"] = f[3] + "\n"
		}
		line, err := json.Marshal(ev)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	return b.String()
}

var lists = fstest.MapFS{
	"linux.txt": {Data: []byte("# a comment\n\npkg/a TestA\npkg/b TestB\n")},
}

func check(t *testing.T, platform, input string) (int, string) {
	t.Helper()
	var out strings.Builder
	code := run(platform, lists, strings.NewReader(input), &out)
	return code, out.String()
}

func TestEveryExpectedTestPassingPasses(t *testing.T) {
	code, out := check(t, "Linux", stream(t,
		"pass pkg/a TestA", "pass pkg/b TestB", "pass pkg/b TestOther",
		"output pkg/a - ok  \texample.com/m/pkg/a\t0.1s", "pass pkg/a -", "pass pkg/b -"))
	if code != 0 || !strings.Contains(out, "all 2 expected tests ran and passed") || !strings.Contains(out, "ok  \texample.com/m/pkg/a") {
		t.Fatalf("exit %d\n%s", code, out)
	}
}

func TestMissingTestFails(t *testing.T) {
	code, out := check(t, "linux", stream(t, "pass pkg/a TestA", "pass pkg/a -"))
	if code != 1 || !strings.Contains(out, "1 of 2 expected tests didn't run and pass") ||
		!strings.Contains(out, "missing: pkg/b TestB") {
		t.Fatalf("exit %d\n%s", code, out)
	}
}

func TestSkippedTestFails(t *testing.T) {
	code, out := check(t, "linux", stream(t, "pass pkg/a TestA", "skip pkg/b TestB", "pass pkg/b -"))
	if code != 1 || !strings.Contains(out, "skipped: pkg/b TestB") {
		t.Fatalf("exit %d\n%s", code, out)
	}
}

func TestFailedTestFailsAndShowsItsOutput(t *testing.T) {
	code, out := check(t, "linux", stream(t,
		"pass pkg/a TestA",
		"output pkg/b TestB === RUN   TestB", "output pkg/b TestB     b_test.go:9: boom", "fail pkg/b TestB",
		"output pkg/b TestQuiet noise of a passing test", "pass pkg/b TestQuiet", "fail pkg/b -"))
	if code != 1 || !strings.Contains(out, "failed:  pkg/b TestB") || !strings.Contains(out, "b_test.go:9: boom") {
		t.Fatalf("exit %d\n%s", code, out)
	}
	if strings.Contains(out, "noise of a passing test") {
		t.Fatalf("printed a passing test's output:\n%s", out)
	}
}

// A failure outside the list still fails the run: the checker must never turn
// a red go test green.
func TestUnlistedFailureFails(t *testing.T) {
	code, out := check(t, "linux", stream(t, "pass pkg/a TestA", "pass pkg/b TestB", "fail pkg/c TestC", "fail pkg/c -"))
	if code != 1 || !strings.Contains(out, "go test reported failures") {
		t.Fatalf("exit %d\n%s", code, out)
	}
}

// A parent counts as run only if every subtest under it passed too.
func TestSkippedSubtestLeavesItsParentIncomplete(t *testing.T) {
	code, out := check(t, "linux", stream(t,
		"pass pkg/a TestA/x", "skip pkg/a TestA/y", "pass pkg/a TestA", "pass pkg/b TestB"))
	if code != 1 || !strings.Contains(out, "incomplete: pkg/a TestA: subtests TestA/y (skip)") {
		t.Fatalf("exit %d\n%s", code, out)
	}
}

// A package that doesn't build runs none of its tests: they are missing, and
// the build errors are shown.
func TestPackageThatDoesntBuildFails(t *testing.T) {
	input := `{"ImportPath":"example.com/m/pkg/b [example.com/m/pkg/b.test]","Action":"build-output","Output":"b_test.go:3:1: undefined: x\n"}
{"ImportPath":"example.com/m/pkg/b [example.com/m/pkg/b.test]","Action":"build-fail"}
` + stream(t, "pass pkg/a TestA", "fail pkg/b -")
	code, out := check(t, "linux", input)
	if code != 1 || !strings.Contains(out, "undefined: x") || !strings.Contains(out, "missing: pkg/b TestB") {
		t.Fatalf("exit %d\n%s", code, out)
	}
}

func TestUnknownPlatformIsAUsageError(t *testing.T) {
	code, out := check(t, "plan9", stream(t, "pass pkg/a TestA"))
	if code != 2 || !strings.Contains(out, `unknown platform "plan9"`) {
		t.Fatalf("exit %d\n%s", code, out)
	}
}

func TestPlatformWithoutAListIsAUsageError(t *testing.T) {
	if code, out := check(t, "macOS", ""); code != 2 || !strings.Contains(out, "no list for darwin") {
		t.Fatalf("exit %d\n%s", code, out)
	}
}

func TestMalformedListIsRefused(t *testing.T) {
	for _, list := range []string{"pkg/a\n", "pkg/a NotATest\n", "./pkg/a TestA\n", "pkg/a TestA\npkg/a TestA\n", "# only comments\n"} {
		if _, err := parseList("x.txt", []byte(list)); err == nil {
			t.Errorf("accepted %q", list)
		}
	}
}

// The worst outcome of a test run more than once (-count) decides.
func TestRepeatedRunKeepsTheWorstOutcome(t *testing.T) {
	code, out := check(t, "linux", stream(t, "pass pkg/a TestA", "fail pkg/a TestA", "pass pkg/a TestA", "pass pkg/b TestB"))
	if code != 1 || !strings.Contains(out, "failed:  pkg/a TestA") {
		t.Fatalf("exit %d\n%s", code, out)
	}
}
