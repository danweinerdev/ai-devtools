// Command yaml-check parses every tracked YAML file, and the frontmatter of
// every tracked markdown file that has one, as standard YAML, and fails on any
// that doesn't parse, naming the file and line.
//
//	go run ./tools/yaml-check
//
// It runs from the repository root and reads the file list from git ls-files,
// so ignored and untracked files are skipped. A markdown file has frontmatter
// when its first line is "---"; the block ends at the next "---" line.
//
// The plugin compiler reads skill and agent frontmatter through its own
// smaller subset (tools/plugin-compiler/frontmatter.go). This check holds the
// same files to standard YAML too, because other harnesses load skill
// frontmatter with their own YAML parsers. A value containing ": " is quoted.
//
// Exit status: 0 when everything parses, 1 when anything doesn't, 2 when the
// file list can't be read.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

func main() {
	out, err := exec.Command("git", "ls-files", "-z", "--", "*.yml", "*.yaml", "*.md").Output()
	if err != nil {
		fmt.Fprintln(os.Stderr, "yaml-check: git ls-files:", err)
		os.Exit(2)
	}
	files := 0
	var problems []string
	for _, name := range strings.Split(strings.TrimRight(string(out), "\x00"), "\x00") {
		if name == "" {
			continue
		}
		data, err := os.ReadFile(name)
		if err != nil {
			// A tracked file deleted from the work tree isn't there to check.
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			problems = append(problems, fmt.Sprintf("%s: %v", name, err))
			continue
		}
		files++
		problems = append(problems, check(name, data)...)
	}
	for _, p := range problems {
		fmt.Println(p)
	}
	if len(problems) > 0 {
		fmt.Printf("yaml-check: %d problem(s)\n", len(problems))
		os.Exit(1)
	}
	fmt.Printf("yaml-check: %d files parse as YAML\n", files)
}

// check returns one "file:line: message" per problem in a file: the whole
// file for .yml and .yaml, the frontmatter for .md.
func check(name string, data []byte) []string {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if strings.HasSuffix(name, ".md") {
		block, ok, err := frontmatter(text)
		if err != nil {
			return []string{fmt.Sprintf("%s:1: %v", name, err)}
		}
		if !ok {
			return nil
		}
		// The block starts on the file's second line.
		return parse(name, block, 1)
	}
	return parse(name, text, 0)
}

// frontmatter returns the YAML between a markdown file's opening "---" line
// and the next "---" line, and whether the file has frontmatter at all.
func frontmatter(text string) (string, bool, error) {
	rest, found := strings.CutPrefix(text, "---\n")
	if !found {
		return "", false, nil
	}
	if strings.HasPrefix(rest, "---\n") || rest == "---" {
		return "", true, nil
	}
	if i := strings.Index(rest, "\n---\n"); i >= 0 {
		return rest[:i+1], true, nil
	}
	if strings.HasSuffix(rest, "\n---") {
		return strings.TrimSuffix(rest, "---"), true, nil
	}
	return "", true, errors.New("frontmatter opened with --- but never closed")
}

var lineRe = regexp.MustCompile(`^yaml: line (\d+): `)

// parse decodes every document in text, reporting a problem's line in the
// file: offset is how many lines of the file come before text.
func parse(name, text string, offset int) []string {
	dec := yaml.NewDecoder(bytes.NewReader([]byte(text)))
	for {
		// Decoding into a value, not a Node, also reports duplicate keys.
		var v any
		err := dec.Decode(&v)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return []string{locate(name, err, offset)}
		}
	}
}

// locate turns a yaml error into "file:line: message", the line counted in
// the file rather than in the parsed text.
func locate(name string, err error, offset int) string {
	msg := err.Error()
	var te *yaml.TypeError
	if errors.As(err, &te) && len(te.Errors) > 0 {
		msg = "yaml: " + strings.Join(te.Errors, "; ")
	}
	line := offset + 1
	if m := lineRe.FindStringSubmatch(msg); m != nil {
		n, _ := strconv.Atoi(m[1])
		line = offset + n
		msg = strings.TrimPrefix(msg, m[0])
	} else {
		msg = strings.TrimPrefix(msg, "yaml: ")
	}
	return fmt.Sprintf("%s:%d: %s", name, line, msg)
}
