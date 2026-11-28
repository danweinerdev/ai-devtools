package checks

import (
	"errors"
	"reflect"
	"testing"
)

type posixCase struct {
	name  string
	check string
	want  []string // expected words when there's no error
	op    string   // expected OperatorError.Operator, when non-empty
	env   string   // expected AssignmentError.Name, when non-empty
	err   bool     // expect any other error
}

func TestPOSIXWords(t *testing.T) {
	tests := []posixCase{
		{
			name:  "plain words",
			check: "go test ./internal/checks -run TestThing",
			want:  []string{"go", "test", "./internal/checks", "-run", "TestThing"},
		},
		{
			// The case that motivated refusing operators: a nextest filter
			// with single quotes and shell metacharacters inside them.
			name:  "single quoted filter keeps operators",
			check: `cargo nextest run -E 'package(ark-agent-core) & (test(/location/) | test(/launch/))'`,
			want: []string{
				"cargo", "nextest", "run", "-E",
				"package(ark-agent-core) & (test(/location/) | test(/launch/))",
			},
		},
		{
			name:  "double quoted filter keeps operators",
			check: `cargo nextest run -E "package(ark-agent-core) & (test(/location/) | test(/launch/))"`,
			want: []string{
				"cargo", "nextest", "run", "-E",
				"package(ark-agent-core) & (test(/location/) | test(/launch/))",
			},
		},
		{
			name:  "tab separates words",
			check: "a\tb",
			want:  []string{"a", "b"},
		},
		{
			name:  "spaces inside double quotes",
			check: `echo "a b" c`,
			want:  []string{"echo", "a b", "c"},
		},
		{
			name:  "adjacent pieces join into one word",
			check: `a'b c'd`,
			want:  []string{"ab cd"},
		},
		{
			name:  "empty quotes make empty words",
			check: `a '' b "" c`,
			want:  []string{"a", "", "b", "", "c"},
		},
		{
			name:  "single quotes keep backslash literal",
			check: `echo 'a\b'`,
			want:  []string{"echo", `a\b`},
		},
		{
			name:  "double quote escapes only special characters",
			check: "echo \"a\\\"b\\\\c\\$d\\`e\"",
			want:  []string{"echo", "a\"b\\c$d`e"},
		},
		{
			name:  "double quote backslash before ordinary character stays",
			check: `echo "a\qb"`,
			want:  []string{"echo", `a\qb`},
		},
		{
			name:  "outside backslash escapes a space",
			check: `echo a\ b`,
			want:  []string{"echo", "a b"},
		},
		{
			name:  "backslash newline refused outside quotes",
			check: "echo a\\\nb",
			op:    "\n",
		},
		{
			name:  "backslash newline refused in double quotes",
			check: "echo \"a\\\nb\"",
			op:    "\n",
		},
		{
			name:  "newline refused inside single quotes",
			check: "echo 'a\nb'",
			op:    "\n",
		},
		{
			name:  "newline refused inside double quotes",
			check: "echo \"a\nb\"",
			op:    "\n",
		},
		{
			name:  "carriage return refused outside quotes",
			check: "echo a\rb",
			op:    "\r",
		},
		{
			name:  "carriage return refused inside single quotes",
			check: "echo 'a\rb'",
			op:    "\r",
		},
		{
			name:  "carriage return refused inside double quotes",
			check: "echo \"a\rb\"",
			op:    "\r",
		},
		{
			name:  "leading assignment refused",
			check: "CI=1 go test ./x",
			env:   "CI",
		},
		{
			name:  "leading assignment after blanks refused",
			check: " \tGOFLAGS=-count=1 go test",
			env:   "GOFLAGS",
		},
		{
			name:  "assignment with a quoted value refused",
			check: `A_1="x y" go test`,
			env:   "A_1",
		},
		{
			name:  "empty assignment refused",
			check: `X= go test`,
			env:   "X",
		},
		{
			name:  "quoted assignment is the program",
			check: `'A=1' x`,
			want:  []string{"A=1", "x"},
		},
		{
			name:  "escaped equals is not an assignment",
			check: `A\=1 x`,
			want:  []string{"A=1", "x"},
		},
		{
			name:  "name starting with a digit is not an assignment",
			check: `1A=x y`,
			want:  []string{"1A=x", "y"},
		},
		{
			name:  "assignment as an argument is literal",
			check: `env CI=1 go test`,
			want:  []string{"env", "CI=1", "go", "test"},
		},
		{
			name:  "invalid UTF-8 reaches the word unchanged",
			check: "echo a\xffb '\xfe' \"\xc3\" \\\xff",
			want:  []string{"echo", "a\xffb", "\xfe", "\xc3", "\xff"},
		},
		{
			name:  "multibyte characters stay whole",
			check: "echo é '日本' \\é",
			want:  []string{"echo", "é", "日本", "é"},
		},
		{
			name:  "dollar variable is literal",
			check: `echo $HOME`,
			want:  []string{"echo", "$HOME"},
		},
		{
			name:  "glob tilde and a later assignment are literal",
			check: `echo FOO=1 * ~`,
			want:  []string{"echo", "FOO=1", "*", "~"},
		},
		{
			name:  "parentheses are literal",
			check: `echo (a)`,
			want:  []string{"echo", "(a)"},
		},
		{
			name:  "hash mid-word is literal",
			check: `echo a#b`,
			want:  []string{"echo", "a#b"},
		},
		{
			name:  "hash at word start is a comment and refused",
			check: `echo #comment`,
			op:    "#",
		},
		{
			name:  "pipe refused",
			check: `a | b`,
			op:    "|",
		},
		{
			name:  "ampersand refused",
			check: `a & b`,
			op:    "&",
		},
		{
			name:  "semicolon refused",
			check: `a ; b`,
			op:    ";",
		},
		{
			name:  "less than refused",
			check: `a < b`,
			op:    "<",
		},
		{
			name:  "greater than refused",
			check: `a > b`,
			op:    ">",
		},
		{
			name:  "logical and reported as written",
			check: `a && b`,
			op:    "&&",
		},
		{
			name:  "logical or reported as written",
			check: `a || b`,
			op:    "||",
		},
		{
			name:  "append redirect reported as written",
			check: `a >> b`,
			op:    ">>",
		},
		{
			name:  "here document reported as written",
			check: `a << b`,
			op:    "<<",
		},
		{
			name:  "newline refused",
			check: "a\nb",
			op:    "\n",
		},
		{
			name:  "operator inside single quotes accepted",
			check: `echo 'a|b && c > d'`,
			want:  []string{"echo", "a|b && c > d"},
		},
		{
			name:  "operator inside double quotes accepted",
			check: `echo "a|b && c > d"`,
			want:  []string{"echo", "a|b && c > d"},
		},
		{
			name:  "backquote refused outside quotes",
			check: "echo `date`",
			op:    "`",
		},
		{
			name:  "backquote refused inside double quotes",
			check: "echo \"`date`\"",
			op:    "`",
		},
		{
			name:  "backquote accepted inside single quotes",
			check: "echo '`date`'",
			want:  []string{"echo", "`date`"},
		},
		{
			name:  "command substitution refused outside quotes",
			check: `echo $(date)`,
			op:    "$(",
		},
		{
			name:  "command substitution refused inside double quotes",
			check: `echo "$(date)"`,
			op:    "$(",
		},
		{
			name:  "backslash-escaped backquote is literal outside quotes",
			check: "echo \\`date\\`",
			want:  []string{"echo", "`date`"},
		},
		{
			name:  "backslash-escaped backquote is literal in double quotes",
			check: "echo \"\\`date\\`\"",
			want:  []string{"echo", "`date`"},
		},
		{
			name:  "backslash-escaped command substitution is literal outside quotes",
			check: `echo \$(date)`,
			want:  []string{"echo", "$(date)"},
		},
		{
			name:  "backslash-escaped command substitution is literal in double quotes",
			check: `echo "\$(date)"`,
			want:  []string{"echo", "$(date)"},
		},
		{
			name:  "command substitution accepted inside single quotes",
			check: `echo '$(date)'`,
			want:  []string{"echo", "$(date)"},
		},
		{
			name:  "unterminated single quote",
			check: `echo 'abc`,
			err:   true,
		},
		{
			name:  "unterminated double quote",
			check: `echo "abc`,
			err:   true,
		},
		{
			name:  "empty check",
			check: "",
			err:   true,
		},
		{
			name:  "blank check",
			check: "  \t ",
			err:   true,
		},
		{
			name:  "empty program from single quotes",
			check: `''`,
			err:   true,
		},
		{
			name:  "empty program from double quotes",
			check: `""`,
			err:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := POSIXWords(tt.check)
			checkResult(t, got, err, tt.want, tt.op, tt.env, tt.err)
		})
	}
}

type windowsCase struct {
	name  string
	check string
	prog  string   // expected program when there's no error
	args  []string // expected arguments when there's no error
	op    string   // expected OperatorError.Operator, when non-empty
	env   string   // expected AssignmentError.Name, when non-empty
	quote string   // expected QuoteError.Arg, when non-empty
	err   bool     // expect any other error
}

func TestWindowsWords(t *testing.T) {
	tests := []windowsCase{
		{
			// Single quotes are ordinary characters on Windows, so the
			// ampersand is outside any quote and gets refused.
			name:  "single quoted filter refuses ampersand",
			check: `cargo nextest run -E 'package(ark-agent-core) & (test(/location/) | test(/launch/))'`,
			op:    "&",
		},
		{
			name:  "double quoted filter stays one argument",
			check: `cargo nextest run -E "package(ark-agent-core) & (test(/location/) | test(/launch/))"`,
			prog:  "cargo",
			args: []string{
				"nextest", "run", "-E",
				"package(ark-agent-core) & (test(/location/) | test(/launch/))",
			},
		},
		{
			name:  "quoted program path with spaces",
			check: `"C:\Program Files\x.exe" a`,
			prog:  `C:\Program Files\x.exe`,
			args:  []string{"a"},
		},
		{
			name:  "unquoted program path",
			check: `C:\tools\x.exe /flag`,
			prog:  `C:\tools\x.exe`,
			args:  []string{"/flag"},
		},
		{
			// Single quotes are ordinary characters: split at the blank, each
			// half has one at its edge.
			name:  "single quotes around words with a blank refused",
			check: `x 'a b'`,
			quote: "'a",
		},
		{
			name:  "double quoted spaces",
			check: `x "a b" c`,
			prog:  "x",
			args:  []string{"a b", "c"},
		},
		{
			name:  "escaped quote inside quotes",
			check: `x "a\"b" c`,
			prog:  "x",
			args:  []string{`a"b`, "c"},
		},
		{
			// Two backslashes then a quote: one backslash and the quote
			// closes the argument.
			name:  "doubled backslash before quote",
			check: `x "a\\" b`,
			prog:  "x",
			args:  []string{`a\`, "b"},
		},
		{
			name:  "empty quoted argument",
			check: `x "" y`,
			prog:  "x",
			args:  []string{"", "y"},
		},
		{
			name:  "doubled quote inside quotes is literal",
			check: `x "a""b" c`,
			prog:  "x",
			args:  []string{`a"b`, "c"},
		},
		{
			name:  "program with no arguments",
			check: `x`,
			prog:  "x",
		},
		{
			name:  "unterminated quote refused",
			check: `x "a b`,
			err:   true,
		},
		{
			name:  "unterminated quote refused with an operator inside",
			check: `x "a & b`,
			err:   true,
		},
		{
			name:  "unterminated quoted program refused",
			check: `"C:\x.exe a`,
			err:   true,
		},
		{
			// A doubled quote inside quotes is a literal quote, so this
			// line's quotes do close.
			name:  "doubled quote inside quotes doesn't leave the quote open",
			check: `x "a""b"`,
			prog:  "x",
			args:  []string{`a"b`},
		},
		{
			name:  "pipe refused",
			check: `x | y`,
			op:    "|",
		},
		{
			name:  "ampersand refused",
			check: `x & y`,
			op:    "&",
		},
		{
			name:  "less than refused",
			check: `x < y`,
			op:    "<",
		},
		{
			name:  "greater than refused",
			check: `x > y`,
			op:    ">",
		},
		{
			name:  "logical and reported as written",
			check: `x && y`,
			op:    "&&",
		},
		{
			name:  "logical or reported as written",
			check: `x || y`,
			op:    "||",
		},
		{
			name:  "append redirect reported as written",
			check: `x >> y`,
			op:    ">>",
		},
		{
			name:  "here document reported as written",
			check: `x << y`,
			op:    "<<",
		},
		{
			name:  "carriage return refused",
			check: "x a\rb",
			op:    "\r",
		},
		{
			name:  "line feed refused",
			check: "x a\nb",
			op:    "\n",
		},
		{
			name:  "operators inside quotes accepted",
			check: `x "a|b && c > d"`,
			prog:  "x",
			args:  []string{"a|b && c > d"},
		},
		{
			name:  "semicolon is ordinary on windows",
			check: `x a;b`,
			prog:  "x",
			args:  []string{"a;b"},
		},
		{
			name:  "hash is ordinary on windows",
			check: `x #y`,
			prog:  "x",
			args:  []string{"#y"},
		},
		{
			name:  "empty check",
			check: "",
			err:   true,
		},
		{
			name:  "blank check",
			check: "  \t ",
			err:   true,
		},
		{
			name:  "empty program",
			check: `""`,
			err:   true,
		},
		{
			// argv[0] has no backslash escapes: the quote after C:\dir\
			// closes the program, so the ampersand is outside quotes.
			name:  "quoted program ending in a backslash closes at its quote",
			check: `"C:\dir\" & calc`,
			op:    "&",
		},
		{
			name:  "quoted program ending in a backslash then quoted operator",
			check: `"C:\dir\" "a & b"`,
			prog:  `C:\dir\`,
			args:  []string{"a & b"},
		},
		{
			// An unquoted program runs to the first blank; a quote inside it
			// is ordinary, so it opens nothing for the arguments.
			name:  "quote inside an unquoted program opens nothing",
			check: `x"a & b"`,
			op:    "&",
		},
		{
			name:  "operator inside an unquoted program refused",
			check: `x&y`,
			op:    "&",
		},
		{
			name:  "carriage return refused inside quotes",
			check: "x \"a\rb\"",
			op:    "\r",
		},
		{
			name:  "line feed refused inside quotes",
			check: "x \"a\nb\"",
			op:    "\n",
		},
		{
			name:  "leading assignment refused",
			check: "CI=1 go test ./x",
			env:   "CI",
		},
		{
			name:  "single-quoted argument refused",
			check: `go test -run 'TestX' ./x`,
			quote: "'TestX'",
		},
		{
			name:  "single quotes inside double quotes are fine",
			check: `x "'a b'"`,
			prog:  "x",
			args:  []string{"'a b'"},
		},
		{
			name:  "single-quoted value after equals refused",
			check: `go test -run='TestX' ./x`,
			quote: "-run='TestX'",
		},
		{
			name:  "single-quoted value after equals refused at its end too",
			check: `x --grep=a'`,
			quote: "--grep=a'",
		},
		{
			name:  "single-quoted filter with blanks refused",
			check: `pytest -k 'a and b'`,
			quote: "'a",
		},
		{
			name:  "single quote after double-quoted text refused",
			check: `x "a"'b'`,
			quote: `"a"'b'`,
		},
		{
			name:  "single quotes inside a word are fine",
			check: `x a'b it's --k=v'w "x='y'"`,
			prog:  "x",
			args:  []string{"a'b", "it's", "--k=v'w", "x='y'"},
		},
		{
			name:  "empty single-quoted argument refused",
			check: `x ''`,
			quote: "''",
		},
		{
			name:  "single-quoted program refused",
			check: `'x.exe' a`,
			quote: "'x.exe'",
		},
		{
			name:  "a lone single quote refused",
			check: `x ' it's`,
			quote: "'",
		},
		{
			// UCRT reads argv[0] as "ab" and CommandLineToArgvW as "a":
			// the program can't be read one way.
			name:  "quoted program running straight into more characters refused",
			check: `"a"b c`,
			err:   true,
		},
		{
			name:  "quote inside an unquoted program refused",
			check: `a"b c"`,
			err:   true,
		},
		{
			name:  "unterminated quote with trailing blanks refused",
			check: `x "a b  `,
			err:   true,
		},
		{
			name:  "quoted assignment-looking program is the program",
			check: `"CI=1" go`,
			prog:  "CI=1",
			args:  []string{"go"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			prog, args, err := WindowsWords(tt.check)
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
			if prog != tt.prog {
				t.Errorf("program = %q, want %q", prog, tt.prog)
			}
			if !reflect.DeepEqual(args, tt.args) {
				t.Errorf("args = %q, want %q", args, tt.args)
			}
		})
	}
}

// checkResult asserts the words or the error a parser returned.
func checkResult(t *testing.T, got []string, err error, want []string, op, env string, wantErr bool) {
	t.Helper()
	switch {
	case env != "":
		var ae *AssignmentError
		if !errors.As(err, &ae) {
			t.Fatalf("got words %q error %v, want AssignmentError %q", got, err, env)
		}
		if ae.Name != env {
			t.Errorf("assignment = %q, want %q", ae.Name, env)
		}
	case op != "":
		var oe *OperatorError
		if !errors.As(err, &oe) {
			t.Fatalf("got words %q error %v, want OperatorError %q", got, err, op)
		}
		if oe.Operator != op {
			t.Errorf("operator = %q, want %q", oe.Operator, op)
		}
	case wantErr:
		var oe *OperatorError
		var ae *AssignmentError
		var qe *QuoteError
		if err == nil || errors.As(err, &oe) || errors.As(err, &ae) || errors.As(err, &qe) {
			t.Fatalf("got words %q error %v, want a plain error", got, err)
		}
	default:
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("words = %q, want %q", got, want)
		}
	}
}

// checkQuote asserts a QuoteError naming arg.
func checkQuote(t *testing.T, err error, arg string) {
	t.Helper()
	var qe *QuoteError
	if !errors.As(err, &qe) {
		t.Fatalf("got error %v, want QuoteError %q", err, arg)
	}
	if qe.Arg != arg {
		t.Errorf("argument = %q, want %q", qe.Arg, arg)
	}
}

func TestOperatorErrorMessage(t *testing.T) {
	err := &OperatorError{Check: `a | b`, Operator: "|"}
	want := `check "a | b" has the shell operator "|" outside quotes: a check is one program and its arguments, so quote it or split the work into separate checks`
	if got := err.Error(); got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}
