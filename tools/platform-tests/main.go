// Command platform-tests reads `go test -json` output on stdin and fails
// unless every test on the platform's expected list ran and passed, so a test
// that was skipped or never built can't pass silently. It also prints the
// readable part of the run as it streams in: package results, build errors,
// and the full output of every failed test.
//
//	go test -race -json ./... | go run ./tools/platform-tests linux
//
// The platform is linux, darwin or windows; GitHub's runner.os names (Linux,
// macOS, Windows) are accepted too. The lists are lists/<platform>.txt.
//
// Exit status: 0 when every expected test passed and nothing failed, 1 when an
// expected test is missing, skipped or failed or any test or package failed,
// 2 for a usage error.
package main

import (
	"embed"
	"fmt"
	"io"
	"io/fs"
	"os"
)

//go:embed lists/*.txt
var embedded embed.FS

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: go test -json ./... | platform-tests linux|darwin|windows")
		os.Exit(2)
	}
	lists, err := fs.Sub(embedded, "lists")
	if err != nil {
		panic(err)
	}
	os.Exit(run(os.Args[1], lists, os.Stdin, os.Stdout))
}

// run is main, with the lists, input and output given.
func run(platform string, lists fs.FS, in io.Reader, out io.Writer) int {
	goos, ok := normalise(platform)
	if !ok {
		fmt.Fprintf(out, "platform-tests: unknown platform %q: want linux, darwin or windows\n", platform)
		return 2
	}
	data, err := fs.ReadFile(lists, goos+".txt")
	if err != nil {
		fmt.Fprintf(out, "platform-tests: no list for %s: %v\n", goos, err)
		return 2
	}
	expected, err := parseList(goos+".txt", data)
	if err != nil {
		fmt.Fprintln(out, "platform-tests:", err)
		return 2
	}
	res, err := readEvents(in, out)
	if err != nil {
		fmt.Fprintln(out, "platform-tests: reading go test -json:", err)
		return 1
	}
	problems := res.check(expected)
	code := 0
	if len(problems) > 0 {
		fmt.Fprintf(out, "\nplatform-tests %s: %d of %d expected tests didn't run and pass:\n", goos, len(problems), len(expected))
		for _, p := range problems {
			fmt.Fprintln(out, "  "+p)
		}
		code = 1
	}
	if res.failed {
		fmt.Fprintf(out, "\nplatform-tests %s: go test reported failures (above)\n", goos)
		code = 1
	}
	if code == 0 {
		fmt.Fprintf(out, "\nplatform-tests %s: all %d expected tests ran and passed\n", goos, len(expected))
	}
	return code
}
