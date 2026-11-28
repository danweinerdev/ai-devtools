package main

import (
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

var platforms = []string{"linux", "darwin", "windows"}

// moduleRoot is the repository root, two levels above this package.
const moduleRoot = "../.."

// testFuncs returns the Test functions declared in a _test.go file.
func testFuncs(t *testing.T, path string) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil && strings.HasPrefix(fn.Name.Name, "Test") && fn.Name.Name != "TestMain" {
			names = append(names, fn.Name.Name)
		}
	}
	return names
}

// testFiles maps each package directory (relative to the module root, slash
// separated) to its _test.go files.
func testFiles(t *testing.T) map[string][]string {
	t.Helper()
	files := map[string][]string{}
	for _, top := range []string{"cmd", "internal", "tools"} {
		err := filepath.WalkDir(filepath.Join(moduleRoot, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && (d.Name() == "testdata" || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			if !d.IsDir() && strings.HasSuffix(path, "_test.go") {
				rel, _ := filepath.Rel(moduleRoot, filepath.Dir(path))
				files[filepath.ToSlash(rel)] = append(files[filepath.ToSlash(rel)], path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return files
}

func readList(t *testing.T, platform string) []entry {
	t.Helper()
	data, err := fs.ReadFile(embedded, "lists/"+platform+".txt")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := parseList(platform+".txt", data)
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

// builtOn reports whether the file is built for goos, by its build
// constraint and file name, as the go command decides.
func builtOn(t *testing.T, path, goos string) bool {
	t.Helper()
	ctx := build.Default
	ctx.GOOS, ctx.GOARCH, ctx.CgoEnabled = goos, "amd64", false
	ok, err := ctx.MatchFile(filepath.Dir(path), filepath.Base(path))
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

// Every listed test exists, in a file built for that platform, so a typo or a
// renamed test fails here, on any machine, rather than only in that
// platform's CI job.
func TestListedTestsExistOnTheirPlatform(t *testing.T) {
	files := testFiles(t)
	for _, platform := range platforms {
		for _, e := range readList(t, platform) {
			want := strings.SplitN(e.test, "/", 2)[0]
			found := false
			for _, path := range files[e.pkg] {
				if !builtOn(t, path, platform) {
					continue
				}
				for _, name := range testFuncs(t, path) {
					found = found || name == want
				}
			}
			if !found {
				t.Errorf("%s.txt: %s: no such test in a %s file of %s", platform, e, platform, e.pkg)
			}
		}
	}
}

// Every test in a file built only for some platforms is on each of those
// platforms' lists: platform code's own tests can't be left off.
func TestEveryPlatformSpecificTestIsListed(t *testing.T) {
	listed := map[string]map[entry]bool{}
	for _, platform := range platforms {
		listed[platform] = map[entry]bool{}
		for _, e := range readList(t, platform) {
			listed[platform][e] = true
		}
	}
	var gated []string
	for pkg, paths := range testFiles(t) {
		for _, path := range paths {
			var on []string
			for _, platform := range platforms {
				if builtOn(t, path, platform) {
					on = append(on, platform)
				}
			}
			if len(on) == len(platforms) {
				continue
			}
			gated = append(gated, filepath.ToSlash(path))
			for _, name := range testFuncs(t, path) {
				for _, platform := range on {
					if !listed[platform][entry{pkg, name}] {
						t.Errorf("%s: %s is built only for %v but isn't on %s.txt", filepath.ToSlash(path), name, on, platform)
					}
				}
			}
		}
	}
	sort.Strings(gated)
	if len(gated) == 0 {
		t.Fatal("found no platform-specific test files, so this test checks nothing")
	}
	t.Logf("platform-specific test files: %s", strings.Join(gated, ", "))
}
