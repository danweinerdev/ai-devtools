package graph

import (
	"runtime"
	"strings"
	"testing"
)

// A check is one program and its arguments, so a shell operator outside quotes
// is a validation problem and names the operator it found.
func TestValidateRejectsShellOperatorChecks(t *testing.T) {
	cases := []struct {
		name     string
		check    string
		operator string
		unixOnly bool
	}{
		{"and", "go test ./x && echo ok", "&&", false},
		{"pipe", "go test ./x | tee log", "|", false},
		{"semicolon", "go test ./x; echo ok", ";", true},
		{"redirect", "go test ./x > out", ">", false},
	}
	for _, c := range cases {
		if c.unixOnly && runtime.GOOS == "windows" {
			continue // Windows doesn't treat ; as a command separator
		}
		t.Run(c.name, func(t *testing.T) {
			g := graphOf(task("a", Todo))
			g.Tasks[0].Done.Checks = []string{c.check}
			want := "task `a`: done.checks[0]: check"
			problems := g.Validate()
			for _, p := range problems {
				if strings.HasPrefix(p, want) && strings.Contains(p, `has the shell operator "`+c.operator+`"`) {
					return
				}
			}
			t.Fatalf("want a problem naming %q, got %q", c.operator, problems)
		})
	}
}

// Quoted, an operator is an ordinary argument, on either platform's rule.
func TestValidateAcceptsQuotedOperatorChecks(t *testing.T) {
	checks := []string{`cargo nextest run -E "package(x) & test(/y/)"`}
	if runtime.GOOS != "windows" {
		checks = append(checks, `cargo nextest run -E 'package(x) & test(/y/)'`)
	}
	for _, check := range checks {
		g := graphOf(task("a", Todo))
		g.Tasks[0].Done.Checks = []string{check}
		if p := g.Validate(); len(p) != 0 {
			t.Errorf("check %q: unexpected problems: %q", check, p)
		}
	}
}

// A leading NAME=value needs a shell to apply it, and a check runs with none,
// so it makes the graph invalid on every platform.
func TestValidateRejectsLeadingEnvironmentAssignment(t *testing.T) {
	g := graphOf(task("a", Todo))
	g.Tasks[0].Done.Checks = []string{"CI=1 go test ./x"}
	problems := g.Validate()
	want := "task `a`: done.checks[0]: check \"CI=1 go test ./x\" starts with the environment assignment CI="
	for _, p := range problems {
		if strings.HasPrefix(p, want) {
			return
		}
	}
	t.Fatalf("want a problem starting %q, got %q", want, problems)
}

// A check whose program is written as a .bat or .cmd script is read by
// cmd.exe's rules on Windows, where cmd.exe runs it; elsewhere it is just a
// program and the POSIX rule reads it.
func TestValidateReadsAScriptCheckByCmdRulesOnWindows(t *testing.T) {
	for _, c := range []struct {
		check, windowsOperator string
	}{
		{`build.bat "100%"`, "%"},
		{`run.cmd (x)`, "("},
		{`tools\run.CMD "a\" & calc"`, "&"},
	} {
		g := graphOf(task("a", Todo))
		g.Tasks[0].Done.Checks = []string{c.check}
		problems := g.Validate()
		if runtime.GOOS != "windows" {
			if len(problems) != 0 {
				t.Errorf("%s: unexpected problems %q", c.check, problems)
			}
			continue
		}
		if len(problems) != 1 || !strings.Contains(problems[0], `"`+c.windowsOperator+`"`) {
			t.Errorf("%s: want one problem naming %q, got %q", c.check, c.windowsOperator, problems)
		}
	}
}

// On Windows single quotes are ordinary characters, so a single-quoted
// argument would reach the program quotes and all; and a check whose program is
// cmd.exe is read by cmd.exe's rules, which refuse a command after /c whose
// quotes cmd.exe would shift. On Unix both are ordinary programs and arguments.
func TestValidateWindowsOnlyRefusals(t *testing.T) {
	for _, c := range []struct{ check, windows string }{
		{`go test -run 'TestX' ./x`, `at the edge of the word "'TestX'"`},
		{`cmd /c "a^b"`, "no ^"},
		{`cmd /c "x" "y z"`, "isn't one quoted span"},
	} {
		g := graphOf(task("a", Todo))
		g.Tasks[0].Done.Checks = []string{c.check}
		problems := g.Validate()
		if runtime.GOOS != "windows" {
			if len(problems) != 0 {
				t.Errorf("%s: unexpected problems %q", c.check, problems)
			}
			continue
		}
		if len(problems) != 1 || !strings.Contains(problems[0], c.windows) {
			t.Errorf("%s: want one problem containing %q, got %q", c.check, c.windows, problems)
		}
	}
}
