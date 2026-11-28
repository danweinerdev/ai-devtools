package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

// resolvedProgram is where a check finds a bare program name, looked up as aid
// does: in the absolute PATH entries only, in order. argv[0] of a check that
// ran is that path.
func resolvedProgram(t *testing.T, name string) string {
	t.Helper()
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		if path, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
			return path
		}
	}
	t.Fatalf("%s isn't in any absolute PATH entry", name)
	return ""
}

// TestCompleteTaskArgvShowsWhatRan pins the text form of a check's evidence: the
// argument list that actually ran, each word quoted, so a misquote is visible
// and an argument with spaces and an & stays one element.
func TestCompleteTaskArgvShowsWhatRan(t *testing.T) {
	r := newRepo(t)
	r.ok("init", "Feature")
	r.ok("add-task", "--id", "a", "--title", "t", "--footprint", "a.go", "--result", "r",
		"--check", `sh -c "exit 0 && true"`)
	r.ok("claim-task", "a", "--holder", "h")
	contains(t, r.ok("complete-task", "a", "--holder", "h"), `ran: `+strconv.Quote(resolvedProgram(t, "sh"))+` "-c" "exit 0 && true"`)
}

// TestCheckJSONArgv pins the structured form: --json carries the same argument
// list per check, for passing and failing checks alike.
func TestCheckJSONArgv(t *testing.T) {
	r := newRepo(t)
	r.ok("init", "Feature")
	r.ok("add-task", "--id", "a", "--title", "t", "--footprint", "a.go", "--result", "r",
		"--check", `sh -c "exit 0 && true"`)
	out := r.ok("check", "--json")
	var res batchResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(res.Tasks) != 1 || len(res.Tasks[0].Checks) != 1 {
		t.Fatalf("got %+v", res)
	}
	want := []string{resolvedProgram(t, "sh"), "-c", "exit 0 && true"}
	got := res.Tasks[0].Checks[0].Argv
	if len(got) != len(want) {
		t.Fatalf("argv %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("argv %q, want %q", got, want)
		}
	}
}

// TestArgvNothingWhenTheProgramIsMissing pins both forms for a check that
// started nothing: text says so, and --json carries an empty array, never null.
func TestArgvNothingWhenTheProgramIsMissing(t *testing.T) {
	r := newRepo(t)
	r.ok("init", "Feature")
	r.ok("add-task", "--id", "a", "--title", "t", "--footprint", "a.go", "--result", "r",
		"--check", "aid-no-such-command-xyz")
	r.ok("claim-task", "a", "--holder", "h")
	contains(t, r.refused("complete-task", "a", "--holder", "h"), "ran: nothing")

	out, _, code := r.aid("complete-task", "a", "--holder", "h", "--json")
	if code != 1 {
		t.Fatalf("exit %d", code)
	}
	contains(t, out, `"argv": []`)
	var res struct {
		Detail struct {
			Checks []struct {
				Argv []string `json:"argv"`
			} `json:"checks"`
		} `json:"detail"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(res.Detail.Checks) != 1 || res.Detail.Checks[0].Argv == nil {
		t.Fatalf("checks: %+v", res.Detail.Checks)
	}
}
