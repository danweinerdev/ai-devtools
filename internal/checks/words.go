package checks

import (
	"fmt"
	"strings"
)

// OperatorError reports a character in a check that a shell would act on. A
// check is one program and its arguments and is started with no shell in
// between, so an operator would either do nothing or silently run only part of
// the line. The parsers work on bytes; every operator is ASCII.
type OperatorError struct {
	Check    string
	Operator string
	// Note, when set, ends the message with a hint for this check.
	Note string
}

func (e *OperatorError) Error() string {
	var msg string
	switch e.Operator {
	case "\n", "\r":
		msg = fmt.Sprintf("check %q has a line break (%q): a check is one line, one program and its arguments", e.Check, e.Operator)
	case "%":
		msg = fmt.Sprintf(`check %q has "%%", which cmd.exe expands even inside quotes: a check that cmd.exe reads can't use "%%" at all`, e.Check)
	case "^":
		msg = fmt.Sprintf(`check %q has "^" outside quotes, which cmd.exe reads as an escape: quote the argument it is in`, e.Check)
	default:
		msg = fmt.Sprintf("check %q has the shell operator %q outside quotes: a check is one program and its arguments, so quote it or split the work into separate checks", e.Check, e.Operator)
	}
	if e.Note != "" {
		msg += "; " + e.Note
	}
	return msg
}

// singleQuoteNote ends a Windows operator refusal for a check with a single
// quote in it, which was likely meant to quote the operator.
const singleQuoteNote = "single quotes are ordinary characters on Windows, so use double quotes"

// QuoteError reports a Windows word with a single quote outside double quotes
// at its start or end, or at the start of the value after = in it. Single
// quotes are ordinary characters there, so the quotes would reach the program:
// a test filter written that way matches nothing.
type QuoteError struct {
	Check string
	Arg   string // the word as written
}

func (e *QuoteError) Error() string {
	return fmt.Sprintf("check %q has a single quote at the edge of the word %q: single quotes are ordinary characters on Windows, so they would reach the program; use double quotes", e.Check, e.Arg)
}

// edgeQuote reports a single quote outside double quotes at the start or end
// of a word, or right after an = outside double quotes. chars is the word as
// the program receives it and quoted says which of its characters were inside
// double quotes.
func edgeQuote(chars []byte, quoted []bool) bool {
	n := len(chars)
	if n == 0 {
		return false
	}
	if chars[0] == '\'' && !quoted[0] || chars[n-1] == '\'' && !quoted[n-1] {
		return true
	}
	for i := 1; i < n; i++ {
		if chars[i] == '\'' && !quoted[i] && chars[i-1] == '=' && !quoted[i-1] {
			return true
		}
	}
	return false
}

// programShape refuses a Windows program that the two argv[0] readings
// disagree on: CommandLineToArgvW ends a quoted program at its closing quote,
// while the UCRT startup code toggles quoting and runs on to the next blank, so
// a quoted program must be followed by a blank or the end of the line, and an
// unquoted one can't hold a quote. Either way the check is one program.
func programShape(check, program, rest string, quoted bool) error {
	switch {
	case quoted && rest != "" && rest[0] != ' ' && rest[0] != '\t':
		return fmt.Errorf("check %q has its quoted program run straight into more characters: put a space after the closing quote", check)
	case !quoted && strings.ContainsRune(program, '"'):
		return fmt.Errorf("check %q has a double quote inside its program name: quote the whole program or none of it", check)
	}
	return nil
}

// AssignmentError reports a check that starts with NAME=value. Only a shell
// applies such an assignment, and a check is started with none.
type AssignmentError struct {
	Check string
	Name  string
}

func (e *AssignmentError) Error() string {
	return fmt.Sprintf("check %q starts with the environment assignment %s=, and no shell runs a check to apply it: set %s in the environment aid runs in, or on Unix start the check with env (env %s=value program ...)", e.Check, e.Name, e.Name, e.Name)
}

// lineProblem refuses what no platform's rule accepts in a check: an empty
// one, a line break or carriage return anywhere, quoted or not, and a leading
// environment assignment.
func lineProblem(check string) error {
	if strings.TrimSpace(check) == "" {
		return fmt.Errorf("check %q is empty", check)
	}
	if i := strings.IndexAny(check, "\r\n"); i >= 0 {
		return &OperatorError{Check: check, Operator: check[i : i+1]}
	}
	if name := assignmentName(check); name != "" {
		return &AssignmentError{Check: check, Name: name}
	}
	return nil
}

// assignmentName returns NAME when the check's first word starts, unquoted,
// with NAME= for a shell variable name: a letter or underscore, then letters,
// digits and underscores. A quoted or escaped first word is no assignment.
func assignmentName(check string) string {
	line := strings.TrimLeft(check, " \t")
	i := 0
	for ; i < len(line); i++ {
		c := line[i]
		if !(c == '_' || 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || i > 0 && '0' <= c && c <= '9') {
			break
		}
	}
	if i > 0 && i < len(line) && line[i] == '=' {
		return line[:i]
	}
	return ""
}

// POSIXWords splits a check into words using the POSIX shell's quoting rules:
// space and tab separate words; single quotes are literal; double quotes group
// and let a backslash escape $, `, " and \; outside quotes a backslash makes the
// next character literal. Adjacent pieces join into one word. Bytes that aren't
// quoting characters, invalid UTF-8 included, pass through unchanged. It returns
// an *OperatorError for a shell operator outside quotes, a backquote or $( other
// than inside single quotes, and a line break anywhere, and an *AssignmentError
// for a leading NAME=value, since a check must be one program and its arguments.
func POSIXWords(check string) ([]string, error) {
	if err := lineProblem(check); err != nil {
		return nil, err
	}

	const (
		outside = iota
		single
		double
	)

	var words []string
	var word []byte
	started := false
	flush := func() {
		if started {
			words = append(words, string(word))
			word, started = nil, false
		}
	}
	state := outside

	for i := 0; i < len(check); i++ {
		c := check[i]
		switch state {
		case outside:
			switch c {
			case ' ', '\t':
				flush()
			case '\'':
				state, started = single, true
			case '"':
				state, started = double, true
			case '\\':
				if i+1 < len(check) {
					word = append(word, check[i+1])
					i++
				} else {
					word = append(word, '\\')
				}
				started = true
			case '|', '&', ';', '<', '>':
				return nil, &OperatorError{Check: check, Operator: operatorAt(check, i)}
			case '#':
				if !started {
					return nil, &OperatorError{Check: check, Operator: "#"}
				}
				word = append(word, c)
			case '`':
				return nil, &OperatorError{Check: check, Operator: "`"}
			case '$':
				if i+1 < len(check) && check[i+1] == '(' {
					return nil, &OperatorError{Check: check, Operator: "$("}
				}
				word = append(word, c)
				started = true
			default:
				word = append(word, c)
				started = true
			}
		case single:
			if c == '\'' {
				state = outside
			} else {
				word = append(word, c)
			}
		case double:
			switch c {
			case '"':
				state = outside
			case '\\':
				if i+1 < len(check) {
					switch next := check[i+1]; next {
					case '$', '`', '"', '\\':
						word = append(word, next)
						i++
						continue
					}
				}
				// The backslash stays literal; the next character is
				// processed as an ordinary one.
				word = append(word, '\\')
			case '`':
				return nil, &OperatorError{Check: check, Operator: "`"}
			case '$':
				if i+1 < len(check) && check[i+1] == '(' {
					return nil, &OperatorError{Check: check, Operator: "$("}
				}
				word = append(word, c)
			default:
				word = append(word, c)
			}
		}
	}
	if state != outside {
		return nil, fmt.Errorf("check %q has an unterminated quote", check)
	}
	flush()
	if len(words) == 0 || words[0] == "" {
		return nil, fmt.Errorf("check %q has no program", check)
	}
	return words, nil
}

// splitProgram splits a Windows command line, with no leading blanks, into the
// program by the rule for argv[0] and the rest of the line: a leading double
// quote runs to the next one, with no backslash escapes, else the program runs
// to the first space or tab. quoted reports the leading quote.
func splitProgram(line string) (program, rest string, quoted bool) {
	if line != "" && line[0] == '"' {
		if end := strings.IndexByte(line[1:], '"'); end >= 0 {
			return line[1 : 1+end], line[2+end:], true
		}
		// CommandLineToArgvW accepts a quote that never closes.
		return line[1:], "", true
	}
	if end := strings.IndexAny(line, " \t"); end >= 0 {
		return line[:end], line[end:], false
	}
	return line, "", false
}

// WindowsWords returns the program (argv[0]) and the arguments as a program
// using the MSVC/CommandLineToArgvW rule would read them, for display. The
// caller passes the line, without its leading blanks, as the process command
// line. It refuses &, |, < and > outside quotes, with quotes tracked by the
// argv[0] rule across the program and by the MSVC rule across the arguments, a
// line break anywhere, a leading NAME=value, an unterminated double quote, a
// program the argv[0] readings disagree on, and a single quote outside double
// quotes at the edge of a word or of the value after = (QuoteError).
func WindowsWords(check string) (program string, args []string, err error) {
	if err := lineProblem(check); err != nil {
		return "", nil, err
	}
	line := strings.TrimLeft(check, " \t")
	program, rest, quoted := splitProgram(line)
	if !quoted {
		if i := strings.IndexAny(program, "|&<>"); i >= 0 {
			return "", nil, windowsOperator(check, program, i)
		}
	}
	if err := scanWindowsOperators(check, rest); err != nil {
		return "", nil, err
	}
	if quoted && !strings.Contains(line[1:], `"`) {
		return "", nil, unterminated(check)
	}
	if program == "" {
		return "", nil, fmt.Errorf("check %q has no program", check)
	}
	if err := programShape(check, program, rest, quoted); err != nil {
		return "", nil, err
	}
	if !quoted && edgeQuote([]byte(program), make([]bool, len(program))) {
		return "", nil, &QuoteError{Check: check, Arg: program}
	}
	words, open := windowsArgs(rest)
	if open {
		return "", nil, unterminated(check)
	}
	for _, w := range words {
		if edgeQuote(w.chars, w.quoted) {
			return "", nil, &QuoteError{Check: check, Arg: w.raw}
		}
		args = append(args, string(w.chars))
	}
	return program, args, nil
}

func unterminated(check string) error {
	return fmt.Errorf("check %q has an unterminated quote", check)
}

// windowsOperator is the refusal of the operator at s[i], a part of check,
// with the single-quote hint when check has a single quote.
func windowsOperator(check, s string, i int) error {
	e := &OperatorError{Check: check, Operator: operatorAt(s, i)}
	if strings.ContainsRune(check, '\'') {
		e.Note = singleQuoteNote
	}
	return e
}

// scanWindowsOperators refuses the shell operators Windows would act on in
// the arguments part of a check, tracking double-quote state with the rule
// windowsArgs uses.
func scanWindowsOperators(check, rest string) error {
	inQuotes := false
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case '\\':
			n := 0
			for i < len(rest) && rest[i] == '\\' {
				n++
				i++
			}
			if i < len(rest) && rest[i] == '"' {
				if n%2 == 0 {
					inQuotes = !inQuotes
				}
			} else {
				i-- // the loop's i++ lands after the last backslash
			}
		case '"':
			if inQuotes && i+1 < len(rest) && rest[i+1] == '"' {
				i++
			} else {
				inQuotes = !inQuotes
			}
		case '|', '&', '<', '>':
			if !inQuotes {
				return windowsOperator(check, rest, i)
			}
		}
	}
	return nil
}

// windowsWord is one argument as an MSVC-rule program receives it, with which
// of its characters were inside double quotes, and as written.
type windowsWord struct {
	chars  []byte
	quoted []bool
	raw    string
}

// windowsArgs splits the arguments of a command line with the MSVC rule:
// 2n backslashes followed by a quote give n backslashes and toggle quoting,
// 2n+1 give n backslashes and a literal quote, and other backslashes are
// literal. Inside quotes, "" is a literal quote and spaces don't separate.
// open reports a double quote left open at the end of the line.
func windowsArgs(s string) (words []windowsWord, open bool) {
	for i := 0; i < len(s); {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i == len(s) {
			break
		}
		start := i
		var w windowsWord
		add := func(c byte, inQuotes bool) {
			w.chars = append(w.chars, c)
			w.quoted = append(w.quoted, inQuotes)
		}
		inQuotes := false
		for i < len(s) {
			c := s[i]
			if !inQuotes && (c == ' ' || c == '\t') {
				break
			}
			switch c {
			case '\\':
				n := 0
				for i < len(s) && s[i] == '\\' {
					n++
					i++
				}
				if i < len(s) && s[i] == '"' {
					for k := 0; k < n/2; k++ {
						add('\\', inQuotes)
					}
					if n%2 == 1 {
						add('"', inQuotes)
					} else {
						inQuotes = !inQuotes
					}
					i++
				} else {
					for k := 0; k < n; k++ {
						add('\\', inQuotes)
					}
				}
			case '"':
				if inQuotes && i+1 < len(s) && s[i+1] == '"' {
					add('"', true)
					i += 2
					continue
				}
				inQuotes = !inQuotes
				i++
			default:
				add(c, inQuotes)
				i++
			}
		}
		if w.chars == nil {
			w.chars = []byte{}
		}
		w.raw = s[start:i]
		words = append(words, w)
		if inQuotes {
			return words, true
		}
	}
	return words, false
}

// isScript reports whether a Windows program names a .bat or .cmd script,
// which CreateProcess runs through cmd.exe. Windows drops trailing dots and
// spaces from a file name, so they don't hide the extension.
func isScript(program string) bool {
	p := strings.TrimRight(program, ". ")
	dot := strings.LastIndexByte(p, '.')
	if dot < 0 || strings.ContainsAny(p[dot:], `\/:`) {
		return false
	}
	ext := strings.ToLower(p[dot:])
	return ext == ".bat" || ext == ".cmd"
}

// programPathProblem refuses a Windows program, as written or as resolved,
// that names a file in a way the script and cmd.exe checks can't see through.
// A ':' other than a drive letter's (C: at the start) names an NTFS stream:
// x.bat::$DATA is x.bat's content, and Windows can still run it as a script
// while isScript sees no .bat. The \\?\ and \\.\ prefixes skip the
// normalisation (trailing dots and spaces dropped, / read as \) that isScript
// and isCmd rely on, so they are refused too; a plain UNC path is fine.
func programPathProblem(check, program string) error {
	slash := func(c byte) bool { return c == '\\' || c == '/' }
	if len(program) >= 4 && slash(program[0]) && slash(program[1]) && (program[2] == '?' || program[2] == '.') && slash(program[3]) {
		return fmt.Errorf(`check %q names the program %q with a \\?\ or \\.\ prefix, which skips the path normalisation Windows applies otherwise: write the path without it`, check, program)
	}
	rest := program
	if len(rest) >= 2 && rest[1] == ':' && ('A' <= rest[0] && rest[0] <= 'Z' || 'a' <= rest[0] && rest[0] <= 'z') {
		rest = rest[2:]
	}
	if strings.ContainsRune(rest, ':') {
		return fmt.Errorf("check %q names the program %q, which has a ':' other than a drive letter's: on Windows that names an NTFS stream, which Windows can still run as a script past cmd.exe's rules, so a check's program can't have one", check, program)
	}
	return nil
}

// isCmd reports whether a Windows program names cmd.exe itself: cmd or
// cmd.exe in any directory, in any case, trailing dots and spaces ignored.
func isCmd(program string) bool {
	p := strings.TrimRight(program, ". ")
	if i := strings.LastIndexAny(p, `\/:`); i >= 0 {
		p = p[i+1:]
	}
	p = strings.ToLower(p)
	return p == "cmd" || p == "cmd.exe"
}

// windowsCheckWords is the Windows reading of a check for validation: a
// program written as a .bat or .cmd script, or as cmd.exe itself, is read by
// cmd.exe's rules, as cmd.exe runs it, and any other program by the MSVC rule.
func windowsCheckWords(check string) ([]string, error) {
	if err := lineProblem(check); err == nil {
		program, _, _ := splitProgram(strings.TrimLeft(check, " \t"))
		if err := programPathProblem(check, program); err != nil {
			return nil, err
		}
		if isScript(program) || isCmd(program) {
			program, _, args, err := readCmd(check, isCmd(program))
			if err != nil {
				return nil, err
			}
			return append([]string{program}, args...), nil
		}
	}
	program, args, err := WindowsWords(check)
	if err != nil {
		return nil, err
	}
	return append([]string{program}, args...), nil
}

// readCmd reads a check by cmd.exe's rules (cmdSplit) and returns the
// program, the rest of the line and the arguments. A single quote at the edge
// of an argument, as cmd.exe splits them (cmdArgs), is refused. For a script
// the arguments are what the script reads in %1, %2 and on. When the program is
// cmd.exe itself, its switches are held to cmdSwitch and the arguments are
// what cmd.exe gets: each switch, then the command after /c, /k or /r as one
// string, as written.
func readCmd(check string, cmdProgram bool) (program, rest string, args []string, err error) {
	program, rest, err = cmdSplit(check)
	if err != nil {
		return "", "", nil, err
	}
	args = cmdArgs(rest)
	for _, a := range args {
		if a[0] == '\'' || a[len(a)-1] == '\'' {
			// An argument starts and ends outside quotes, or with a quote.
			return "", "", nil, &QuoteError{Check: check, Arg: a}
		}
	}
	if cmdProgram {
		if args, err = cmdSwitch(check, rest); err != nil {
			return "", "", nil, err
		}
	}
	return program, rest, args, nil
}

// cmdSwitch checks cmd.exe's switches and the command after /c, /k or /r,
// and returns what cmd.exe gets: the switches, each a word, then the command
// as one string, or every word when there is no command switch.
//
// Every switch must be a word of its own: exactly /c, /k or /r, which ends the
// switches, a single letter (/d, /s, /?) or a letter with a value (/e:on); any
// other word starting with / is refused, since cmd.exe would find a /c inside
// /config or /d/c. When the command starts with a double quote, cmd.exe strips
// it and the line's last quote, unless narrow conditions keep them all, and
// reads the command again, so it must be wholly one pair of quotes with no
// quote inside, which reads the same stripped or not, and no ^, which is an
// escape once the quotes are gone. A command that doesn't start with a quote is
// never stripped.
func cmdSwitch(check, rest string) ([]string, error) {
	var words []string
	inQuotes := false
	for i := 0; i < len(rest); {
		for i < len(rest) && (rest[i] == ' ' || rest[i] == '\t') {
			i++
		}
		if i == len(rest) {
			break
		}
		start := i
		for i < len(rest) && (inQuotes || rest[i] != ' ' && rest[i] != '\t') {
			if rest[i] == '"' {
				inQuotes = !inQuotes
			}
			i++
		}
		word := rest[start:i]
		words = append(words, word)
		if word[0] != '/' {
			continue
		}
		lower := strings.ToLower(word)
		switch {
		case lower == "/c" || lower == "/k" || lower == "/r":
			command := strings.TrimLeft(rest[i:], " \t")
			if command != "" && command[0] == '"' &&
				(strings.Count(command, `"`) != 2 || command[len(command)-1] != '"' || strings.ContainsRune(command, '^')) {
				return nil, fmt.Errorf("check %q gives cmd.exe a command after %s that starts with a quote but isn't one quoted span with no quote or ^ inside: cmd.exe strips the first and last quote of such a command and reads it again, which would move every quote between them and make ^ an escape, so put the whole command in one pair of quotes with no quotes inside and no ^", check, word)
			}
			if command != "" {
				words = append(words, command)
			}
			return words, nil
		case strings.Count(word, "/") == 1 && (len(word) == 2 || len(word) > 3 && word[2] == ':'):
			// A switch of its own, like /d or /e:on.
		default:
			return nil, fmt.Errorf("check %q gives cmd.exe %s: write every switch as a word of its own, and /c, /k or /r with the command after it", check, word)
		}
	}
	return words, nil
}

// CmdWords reads a check whose program is a .bat or .cmd script by cmd.exe's
// rules: every double quote toggles quoting, with no escapes; &, |, <, >, (, )
// and ^ are refused outside quotes, % anywhere, and so are a line break, a
// leading NAME=value, an unterminated quote and a single quote at the edge of
// an argument. It returns the program as
// written, by the argv[0] rule, and the arguments as the script reads them in
// %1, %2 and on: separated by blanks, commas, semicolons and equals signs
// outside quotes, quotes kept.
func CmdWords(check string) (program string, args []string, err error) {
	program, _, args, err = readCmd(check, false)
	if err != nil {
		return "", nil, err
	}
	return program, args, nil
}

// cmdSplit checks a script's check by cmd.exe's rules and splits it into the
// program and the rest of the line, exactly as written, for the command line.
func cmdSplit(check string) (program, rest string, err error) {
	if err := lineProblem(check); err != nil {
		return "", "", err
	}
	if err := cmdProblem(check); err != nil {
		return "", "", err
	}
	if strings.Count(check, `"`)%2 == 1 {
		return "", "", unterminated(check) // every quote toggles
	}
	program, rest, quoted := splitProgram(strings.Trim(check, " \t"))
	if !quoted && program != "" && (program[0] == '\'' || program[len(program)-1] == '\'') {
		return "", "", &QuoteError{Check: check, Arg: program}
	}
	switch {
	case program == "":
		return "", "", fmt.Errorf("check %q has no program", check)
	case strings.ContainsRune(program, '"'):
		return "", "", fmt.Errorf("check %q has a double quote inside its program name", check)
	case rest != "" && rest[0] != ' ' && rest[0] != '\t':
		return "", "", fmt.Errorf("check %q has its quoted program run straight into its arguments: put a space after the closing quote", check)
	}
	return program, rest, nil
}

// cmdProblem refuses what cmd.exe would act on in a line it runs.
func cmdProblem(line string) error {
	inQuotes := false
	for i := 0; i < len(line); i++ {
		switch c := line[i]; c {
		case '"':
			inQuotes = !inQuotes
		case '%', '\r', '\n':
			return &OperatorError{Check: line, Operator: string(c)}
		case '&', '|', '<', '>', '(', ')', '^':
			if !inQuotes {
				return windowsOperator(line, line, i)
			}
		}
	}
	return nil
}

// cmdArgs splits the arguments of a script's line as cmd.exe hands them to the
// script's %1, %2 and on.
func cmdArgs(s string) []string {
	var args []string
	var arg []byte
	started, inQuotes := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !inQuotes && strings.IndexByte(" \t,;=", c) >= 0 {
			if started {
				args = append(args, string(arg))
				arg, started = nil, false
			}
			continue
		}
		if c == '"' {
			inQuotes = !inQuotes
		}
		arg, started = append(arg, c), true
	}
	if started {
		args = append(args, string(arg))
	}
	return args
}

// driveRelative reports a Windows path that depends on a drive's current
// directory: C:foo, which is relative to the current directory of drive C:,
// and \foo or /foo, which is relative to the current drive's root. UNC paths
// (\\server\share) are absolute.
func driveRelative(p string) bool {
	slash := func(c byte) bool { return c == '\\' || c == '/' }
	if len(p) >= 2 && p[1] == ':' && ('A' <= p[0] && p[0] <= 'Z' || 'a' <= p[0] && p[0] <= 'z') {
		return len(p) == 2 || !slash(p[2])
	}
	return len(p) >= 1 && slash(p[0]) && !(len(p) >= 2 && slash(p[1]))
}

// operatorAt returns the operator written at s[i]: the doubled form for &&,
// ||, >> and <<, else the single character.
func operatorAt(s string, i int) string {
	c := s[i]
	if i+1 < len(s) && s[i+1] == c {
		switch c {
		case '|', '&', '>', '<':
			return s[i : i+2]
		}
	}
	return s[i : i+1]
}
