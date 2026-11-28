package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
)

// entry is one expected test: a package relative to the module root, and a
// test name, which may name a subtest (TestX/sub).
type entry struct {
	pkg, test string
}

func (e entry) String() string { return e.pkg + " " + e.test }

// parseList reads a list: one "package TestName" per line; blank lines and
// lines starting with # are ignored.
func parseList(name string, data []byte) ([]entry, error) {
	var entries []entry
	seen := map[entry]bool{}
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		if len(f) != 2 || !strings.HasPrefix(f[1], "Test") || strings.HasPrefix(f[0], "/") || strings.HasPrefix(f[0], ".") {
			return nil, fmt.Errorf("%s:%d: want \"package TestName\", got %q", name, i+1, line)
		}
		e := entry{f[0], f[1]}
		if seen[e] {
			return nil, fmt.Errorf("%s:%d: %s is listed twice", name, i+1, e)
		}
		seen[e] = true
		entries = append(entries, e)
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("%s lists no tests", name)
	}
	return entries, nil
}

// event is one line of go test -json (cmd/test2json), with the fields used.
type event struct {
	ImportPath string // build-output and build-fail lines
	Action     string
	Package    string
	Test       string
	Output     string
}

// results is what a run did: each test's outcome by package import path,
// and whether anything failed.
type results struct {
	tests  map[string]map[string]string // package → test → pass, fail or skip
	failed bool
}

// readEvents reads go test -json, printing the readable part as it goes:
// package-level output (ok and FAIL lines, panics outside a test), build
// output, and each failed test's output when it fails. A line that isn't JSON
// is printed as it is.
func readEvents(in io.Reader, out io.Writer) (*results, error) {
	res := &results{tests: map[string]map[string]string{}}
	buffered := map[string][]string{} // package + "\x00" + test → output so far
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for sc.Scan() {
		line := sc.Bytes()
		var ev event
		if err := json.Unmarshal(line, &ev); err != nil || ev.Action == "" {
			fmt.Fprintf(out, "%s\n", line)
			continue
		}
		key := ev.Package + "\x00" + ev.Test
		switch {
		case ev.Action == "build-output":
			fmt.Fprint(out, ev.Output)
		case ev.Action == "build-fail":
			res.failed = true
		case ev.Test == "":
			if ev.Action == "output" {
				fmt.Fprint(out, ev.Output)
			} else if ev.Action == "fail" {
				res.failed = true
			}
		case ev.Action == "output":
			buffered[key] = append(buffered[key], ev.Output)
		case ev.Action == "pass" || ev.Action == "fail" || ev.Action == "skip":
			if ev.Action == "fail" {
				res.failed = true
				fmt.Fprint(out, strings.Join(buffered[key], ""))
			}
			res.record(ev.Package, ev.Test, ev.Action)
			delete(buffered, key)
		}
	}
	return res, sc.Err()
}

// record keeps the worst outcome of a test that ran more than once.
func (r *results) record(pkg, test, outcome string) {
	rank := map[string]int{"pass": 0, "skip": 1, "fail": 2}
	if r.tests[pkg] == nil {
		r.tests[pkg] = map[string]string{}
	}
	if old, ok := r.tests[pkg][test]; !ok || rank[outcome] > rank[old] {
		r.tests[pkg][test] = outcome
	}
}

// check returns one problem per expected test that didn't run and pass. A test
// counts only if it passed and none of its subtests was skipped or failed.
func (r *results) check(expected []entry) []string {
	var problems []string
	for _, e := range expected {
		tests := r.pkg(e.pkg)
		outcome, ran := tests[e.test]
		switch {
		case !ran:
			problems = append(problems, "missing: "+e.String()+" (not run, or its package didn't build)")
		case outcome == "skip":
			problems = append(problems, "skipped: "+e.String())
		case outcome == "fail":
			problems = append(problems, "failed:  "+e.String())
		default:
			var bad []string
			for name, o := range tests {
				if strings.HasPrefix(name, e.test+"/") && o != "pass" {
					bad = append(bad, name+" ("+o+")")
				}
			}
			if len(bad) > 0 {
				sort.Strings(bad)
				problems = append(problems, "incomplete: "+e.String()+": subtests "+strings.Join(bad, ", "))
			}
		}
	}
	return problems
}

// pkg returns the outcomes of the package whose import path is the module
// path followed by rel; the module path itself isn't needed, since rel names
// whole path segments.
func (r *results) pkg(rel string) map[string]string {
	for path, tests := range r.tests {
		if path == rel || strings.HasSuffix(path, "/"+rel) {
			return tests
		}
	}
	return nil
}

// normalise maps a platform name to its GOOS.
func normalise(platform string) (string, bool) {
	switch strings.ToLower(platform) {
	case "linux":
		return "linux", true
	case "darwin", "macos":
		return "darwin", true
	case "windows":
		return "windows", true
	}
	return "", false
}
