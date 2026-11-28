package checks

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// cmd.exe's reading of a .bat or .cmd script's check. The scanner is pure, so
// it is tested on every platform even though only Windows uses it.
func TestCmdWords(t *testing.T) {
	tests := []windowsCase{
		{
			name:  "quoted argument keeps its quotes, as the script's %1 does",
			check: `build.bat "a b" c`,
			prog:  "build.bat",
			args:  []string{`"a b"`, "c"},
		},
		{
			name:  "operators and parentheses inside quotes are ordinary",
			check: `x.cmd "a & b | c < d > e (f)"`,
			prog:  "x.cmd",
			args:  []string{`"a & b | c < d > e (f)"`},
		},
		{
			name:  "quoted program path with spaces",
			check: `"C:\Program Files (x86)\nodejs\npm.cmd" test`,
			prog:  `C:\Program Files (x86)\nodejs\npm.cmd`,
			args:  []string{"test"},
		},
		{
			name:  "comma semicolon and equals separate arguments",
			check: `x.bat a,b;c=d`,
			prog:  "x.bat",
			args:  []string{"a", "b", "c", "d"},
		},
		{
			// cmd.exe has no backslash escape: the second quote closes, so
			// the ampersand that an MSVC-rule program would see as quoted
			// is outside quotes for cmd.exe.
			name:  "every quote toggles, backslash or not",
			check: `x.bat "a\" & calc"`,
			op:    "&",
		},
		{name: "ampersand refused", check: `x.bat a & b`, op: "&"},
		{name: "pipe refused", check: `x.bat a | b`, op: "|"},
		{name: "less than refused", check: `x.bat a < b`, op: "<"},
		{name: "greater than refused", check: `x.bat a > b`, op: ">"},
		{name: "logical and reported as written", check: `x.bat a && b`, op: "&&"},
		{name: "open parenthesis refused", check: `x.bat (a`, op: "("},
		{name: "close parenthesis refused", check: `x.bat a)`, op: ")"},
		{name: "percent refused outside quotes", check: `x.bat %PATH%`, op: "%"},
		{name: "percent refused inside quotes", check: `x.bat "%PATH%"`, op: "%"},
		{name: "caret refused outside quotes", check: `x.bat a^&b`, op: "^"},
		{name: "caret is ordinary inside quotes", check: `x.bat "a^b"`, prog: "x.bat", args: []string{`"a^b"`}},
		{name: "single-quoted argument refused", check: `npm.cmd test -- -t 'x'`, quote: "'x'"},
		{name: "single-quoted value after equals refused", check: `x.bat -t='x'`, quote: "'x'"},
		{name: "a single quote inside a word is ordinary", check: `x.bat it's`, prog: "x.bat", args: []string{"it's"}},
		{name: "single quotes inside double quotes are fine", check: `x.bat "'a b'"`, prog: "x.bat", args: []string{`"'a b'"`}},
		{name: "single quotes around words with a blank refused", check: `x.bat 'a b'`, quote: "'a"},
		{name: "unterminated quote refused", check: `x.bat "a b`, err: true},
		{name: "carriage return refused", check: "x.bat \"a\rb\"", op: "\r"},
		{name: "line feed refused", check: "x.bat a\nb", op: "\n"},
		{name: "leading assignment refused", check: `CI=1 x.bat`, env: "CI"},
		{name: "empty check", check: "", err: true},
		{name: "empty program", check: `"" a`, err: true},
		{
			name:  "quoted program running into its arguments refused",
			check: `"x.bat"y`,
			err:   true,
		},
		{
			name:  "quote inside an unquoted program refused",
			check: `x"y.bat a`,
			err:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			prog, args, err := CmdWords(tt.check)
			if tt.quote != "" {
				checkQuote(t, err, tt.quote)
				return
			}
			if tt.op != "" || tt.env != "" || tt.err {
				checkResult(t, nil, err, nil, tt.op, tt.env, tt.err)
				if prog != "" || args != nil {
					t.Fatalf("on error got program %q args %q, want none", prog, args)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if prog != tt.prog || !reflect.DeepEqual(args, tt.args) {
				t.Errorf("got %q %q, want %q %q", prog, args, tt.prog, tt.args)
			}
		})
	}
}

// On Windows a check is read by the rule of the program that runs: cmd.exe's
// for a program written as a .bat or .cmd script, the MSVC rule otherwise.
func TestWindowsValidationFollowsTheProgram(t *testing.T) {
	tests := []struct {
		check string
		want  []string
		op    string
	}{
		// Accepted by the MSVC rule, refused by cmd.exe's.
		{check: `x.exe "100%"`, want: []string{"x.exe", "100%"}},
		{check: `x.bat "100%"`, op: "%"},
		{check: `x.exe "a\" & calc"`, want: []string{"x.exe", `a" & calc`}},
		{check: `scripts\x.CMD "a\" & calc"`, op: "&"},
		{check: `x.exe (a)`, want: []string{"x.exe", "(a)"}},
		{check: `"C:\my dir\x.Bat" (a)`, op: "("},
		{check: `x.bat. %X%`, op: "%"},
		// A script that passes cmd.exe's rule reads as cmd.exe passes it on.
		{check: `x.bat "a b"`, want: []string{"x.bat", `"a b"`}},
		// cmd.exe as the program is read by cmd.exe's rules too.
		{check: `cmd /c "go build && go test"`, want: []string{"cmd", "/c", `"go build && go test"`}},
		{check: `C:\Windows\System32\CMD.EXE /d /c go test ./x`, want: []string{`C:\Windows\System32\CMD.EXE`, "/d", "/c", "go test ./x"}},
		{check: `cmd /r "a & b"`, want: []string{"cmd", "/r", `"a & b"`}},
		{check: `cmd /e:on /v:off /d /s /c "x y"`, want: []string{"cmd", "/e:on", "/v:off", "/d", "/s", "/c", `"x y"`}},
		{check: `cmd /c go test /config`, want: []string{"cmd", "/c", "go test /config"}},
		{check: `cmd /c x "a^b"`, want: []string{"cmd", "/c", `x "a^b"`}},
		{check: `cmd /?`, want: []string{"cmd", "/?"}},
		{check: `cmd /k "a & b"`, want: []string{"cmd", "/k", `"a & b"`}},
		{check: `cmd /c go build && go test`, op: "&&"},
		{check: `cmd.exe /c "go test 100%"`, op: "%"},
		{check: `cmd /c a^&b`, op: "^"},
	}
	for _, tt := range tests {
		got, err := windowsCheckWords(tt.check)
		if tt.op != "" {
			checkResult(t, got, err, nil, tt.op, "", false)
			continue
		}
		if err != nil || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: got %q %v, want %q", tt.check, got, err, tt.want)
		}
	}
}

func TestIsScript(t *testing.T) {
	for program, want := range map[string]bool{
		"x.bat": true, "X.CMD": true, `dir\x.Bat`: true, "dir/x.cmd": true,
		"x.bat.": true, "x.cmd. .": true,
		"x.bat.exe": false, "x.exe": false, "bat": false, ".bat": true,
		"x.batch": false, `x.bat\y`: false, "npm": false,
	} {
		if got := isScript(program); got != want {
			t.Errorf("isScript(%q) = %v, want %v", program, got, want)
		}
	}
}

func TestDriveRelative(t *testing.T) {
	for program, want := range map[string]bool{
		`C:foo`: true, `c:`: true, `C:bin\x`: true, `\foo`: true, `/foo`: true,
		`C:\foo`: false, `C:/foo`: false, `\\server\share\x`: false, `//server/share/x`: false,
		`foo`: false, `bin\foo`: false, `./foo`: false,
	} {
		if got := driveRelative(program); got != want {
			t.Errorf("driveRelative(%q) = %v, want %v", program, got, want)
		}
	}
}

func TestSingleQuotedOperatorOnWindowsSuggestsDoubleQuotes(t *testing.T) {
	const note = "single quotes are ordinary characters on Windows, so use double quotes"
	for _, check := range []string{`cargo nextest run -E 'a & b'`, `x.bat 'a | b'`} {
		_, err := windowsCheckWords(check)
		if err == nil || !strings.HasSuffix(err.Error(), "; "+note) {
			t.Errorf("%s: got %v, want the note", check, err)
		}
	}
	// No single quote, no note.
	if _, err := windowsCheckWords(`x a & b`); err == nil || strings.Contains(err.Error(), note) {
		t.Errorf("got %v, want an operator error without the note", err)
	}
}

func TestErrorMessages(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{&OperatorError{Check: "a\nb", Operator: "\n"},
			`check "a\nb" has a line break ("\n"): a check is one line, one program and its arguments`},
		{&OperatorError{Check: `x.bat %X%`, Operator: "%"},
			`check "x.bat %X%" has "%", which cmd.exe expands even inside quotes: a check that cmd.exe reads can't use "%" at all`},
		{&OperatorError{Check: `x.bat a^b`, Operator: "^"},
			`check "x.bat a^b" has "^" outside quotes, which cmd.exe reads as an escape: quote the argument it is in`},
		{&QuoteError{Check: `go test -run 'TestX'`, Arg: "'TestX'"},
			`check "go test -run 'TestX'" has a single quote at the edge of the word "'TestX'": single quotes are ordinary characters on Windows, so they would reach the program; use double quotes`},
		{&AssignmentError{Check: "CI=1 go test ./x", Name: "CI"},
			`check "CI=1 go test ./x" starts with the environment assignment CI=, and no shell runs a check to apply it: set CI in the environment aid runs in, or on Unix start the check with env (env CI=value program ...)`},
	} {
		if got := c.err.Error(); got != c.want {
			t.Errorf("got  %s\nwant %s", got, c.want)
		}
	}
}

// When the command after /c or /k starts with a quote, cmd.exe may strip that
// quote and the line's last one, so such a command must be wholly one pair of
// quotes, which reads the same stripped or not. One that doesn't start with a
// quote is never stripped.
func TestCmdProgramRefusesQuotesItWouldShift(t *testing.T) {
	for _, check := range []string{
		`cmd /c "x" "y & z"`,
		`cmd /s /c ""a b" c"`,
		`cmd /c "a" b`,
		`cmd /K "a"b"`,
		`cmd /cecho hi`,
		`cmd /c "a^b"`,
		`cmd /R "x" y`,
		`cmd /d/c x`,
		`cmd /s/c "x"`,
		`cmd /e:on/c x`,
		`cmd /qc x`,
		`cmd /config`,
		`cmd /Kecho hi`,
	} {
		_, err := windowsCheckWords(check)
		if err == nil {
			t.Errorf("%s: accepted", check)
			continue
		}
		var oe *OperatorError
		if errors.As(err, &oe) {
			t.Errorf("%s: got an operator error %v, want the /c refusal", check, err)
		}
	}
	for _, check := range []string{`cmd`, `cmd /?`, `cmd /c`, `cmd /c "go vet ./x"`, `cmd /d /c go vet ./x`, `cmd /c x "a & b"`} {
		if _, err := windowsCheckWords(check); err != nil {
			t.Errorf("%s: %v", check, err)
		}
	}
}

func TestIsCmd(t *testing.T) {
	for program, want := range map[string]bool{
		"cmd": true, "CMD.EXE": true, `C:\Windows\System32\cmd.exe`: true, "dir/Cmd": true, "cmd.exe.": true,
		"cmd.bat": false, "cmdx": false, "xcmd.exe": false, "cmd.com": false, `cmd\x`: false,
	} {
		if got := isCmd(program); got != want {
			t.Errorf("isCmd(%q) = %v, want %v", program, got, want)
		}
	}
}

// On Windows a ':' in the program anywhere but a drive letter's names an NTFS
// stream, which Windows can still run as a script, bypassing cmd.exe's rules;
// the \\?\ and \\.\ prefixes skip the path normalisation the rules rely on.
func TestWindowsProgramNamingAStreamIsRefused(t *testing.T) {
	for _, check := range []string{
		`x.bat::$DATA a`,
		`.\x.bat::$DATA`,
		`x.bat:stream`,
		`tools/x.exe:alt a`,
		`C:\dir\x.bat:s`,
		`"C:\my dir\x.bat::$DATA" a`,
		`c:x.cmd:s`,
		`cmd.exe:x /c y`,
		`\\server\share\x.bat:s`,
	} {
		_, err := windowsCheckWords(check)
		if err == nil || !strings.Contains(err.Error(), "NTFS stream") {
			t.Errorf("%s: got %v, want the stream refusal", check, err)
		}
	}
	for _, check := range []string{`\\?\C:\x.exe a`, `\\.\C:\x.exe`, `//?/C:/x.exe`} {
		_, err := windowsCheckWords(check)
		if err == nil || !strings.Contains(err.Error(), `\\?\`) {
			t.Errorf("%s: got %v, want the device-path refusal", check, err)
		}
	}
	// A drive letter's colon, a plain UNC path and colons in arguments are fine.
	for _, check := range []string{
		`C:\tools\x.exe a:b --url=http://h:80`,
		`"C:\my dir\x.exe" a`,
		`C:x.exe`, // drive-relative: refused when it runs, not here
		`\\server\share\x.exe a`,
		`x.bat c:d`,
	} {
		if _, err := windowsCheckWords(check); err != nil {
			t.Errorf("%s: %v", check, err)
		}
	}
}

func TestProgramPathProblemNamesTheProgram(t *testing.T) {
	err := programPathProblem(`x.bat::$DATA`, `x.bat::$DATA`)
	want := `check "x.bat::$DATA" names the program "x.bat::$DATA", which has a ':' other than a drive letter's: on Windows that names an NTFS stream, which Windows can still run as a script past cmd.exe's rules, so a check's program can't have one`
	if err == nil || err.Error() != want {
		t.Fatalf("got  %v\nwant %s", err, want)
	}
}
