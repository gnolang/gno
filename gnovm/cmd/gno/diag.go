package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Output formats for issues. "text" is the historic one-line form.
const (
	formatText  = "text"
	formatHuman = "human"
	formatJSON  = "json"
)

func validFormat(f string) bool {
	return f == formatText || f == formatHuman || f == formatJSON
}

// Fix safety levels, as in rustc.
const (
	machineApplicable = "machine-applicable" // safe to apply unseen
	maybeIncorrect    = "maybe-incorrect"    // a guess; review it
)

type issueSpan struct {
	File    string `json:"file"`
	Line    int    `json:"line,omitempty"`
	Col     int    `json:"col,omitempty"`
	EndLine int    `json:"end_line,omitempty"`
	EndCol  int    `json:"end_col,omitempty"`
}

type issueEdit struct {
	Span    issueSpan `json:"span"`
	NewText string    `json:"new_text"`
}

type issueFix struct {
	Title         string      `json:"title"`
	Applicability string      `json:"applicability"`
	Edits         []issueEdit `json:"edits"`
}

// issueSink is an io.WriteCloser that also carries the output format.
// printError and emitIssue use it when given one; any other writer gets text.
type issueSink struct {
	io.WriteCloser
	format string
}

var reLoc = regexp.MustCompile(`^(.+?):(\d+)(?::(\d+))?(?:-(?:(\d+):)?(\d+))?'*$`)

// parseSpan splits a "file:line:col[-[endline:]endcol]" location.
func parseSpan(loc string) issueSpan {
	m := reLoc.FindStringSubmatch(loc)
	if m == nil {
		return issueSpan{File: loc}
	}
	atoi := func(s string) int { n, _ := strconv.Atoi(s); return n }
	sp := issueSpan{File: m[1], Line: atoi(m[2]), Col: atoi(m[3])}
	if m[5] != "" {
		sp.EndCol = atoi(m[5])
		sp.EndLine = sp.Line
		if m[4] != "" {
			sp.EndLine = atoi(m[4])
		}
	}
	return sp
}

// enrich fills the fields derived from Msg and Location.
func (i gnoIssue) enrich() gnoIssue {
	if i.Span == (issueSpan{}) {
		i.Span = parseSpan(i.Location)
	}
	ci := classifyMsg(i.Msg)
	if ci == nil {
		return i
	}
	i.Rule = ci.Code
	if i.Help == nil && ci.Help != "" {
		i.Help = []string{ci.Help}
	}
	if i.DocURL == "" {
		i.DocURL = ci.DocURL()
	}
	if i.Fixes == nil {
		switch ci.Code {
		case "GNO1001":
			i.Fixes = unusedImportFix(i.Span)
		case "GNO2007":
			i.Fixes = crossArgFix(i.Span, true)
		case "GNO2009":
			i.Fixes = crossArgFix(i.Span, false)
		}
	}
	return i
}

// crossArgFix finds the call's "(" on the span's line and either inserts
// `cross(cur), ` (missing) or turns a leading `cur` into `cross(cur)`.
// It is a guess about intent (enter the callee's realm), so maybe-incorrect.
func crossArgFix(sp issueSpan, missing bool) []issueFix {
	line, ok := readLine(sp.File, sp.Line)
	if !ok || sp.Col < 1 || sp.Col > len(line)+1 {
		return nil
	}
	var open int
	if sp.EndCol > 0 { // span covers the call: first "(" in it
		open = strings.IndexByte(line[sp.Col-1:], '(')
		if open >= 0 {
			open += sp.Col - 1
		}
	} else { // type checker points at the call's ")": its matching "("
		open = matchingOpen(line, sp.Col-1)
	}
	if open < 0 {
		return nil
	}
	at := open + 2 // 1-based column just after "("
	edit := issueEdit{Span: issueSpan{File: sp.File, Line: sp.Line, Col: at, EndLine: sp.Line, EndCol: at}}
	title := "enter the callee's realm with `cross(cur)`"
	if missing {
		edit.NewText = "cross(cur), "
		if strings.HasPrefix(line[open+1:], ")") {
			edit.NewText = "cross(cur)"
		}
	} else {
		if !strings.HasPrefix(line[open+1:], "cur") {
			return nil
		}
		edit.Span.EndCol = at + len("cur")
		edit.NewText = "cross(cur)"
	}
	return []issueFix{{Title: title, Applicability: maybeIncorrect, Edits: []issueEdit{edit}}}
}

// matchingOpen returns the index of the "(" matching the ")" at line[close],
// skipping string and rune literals, or -1 (not ")", or opened on another line).
func matchingOpen(line string, close int) int {
	if close < 0 || close >= len(line) || line[close] != ')' {
		return -1
	}
	var stack []int
	for i := 0; i < close; i++ {
		switch c := line[i]; c {
		case '"', '\'', '`':
			for i++; i < close && line[i] != c; i++ {
				if line[i] == '\\' && c != '`' {
					i++
				}
			}
			if i >= close {
				return -1 // ")" sits inside a literal
			}
		case '/':
			if i+1 < close && line[i+1] == '/' {
				return -1
			}
		case '(':
			stack = append(stack, i)
		case ')':
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	if len(stack) == 0 {
		return -1
	}
	return stack[len(stack)-1]
}

var reImportLine = regexp.MustCompile(`^(import\s+)?(\w+\s+|\.\s+|_\s+)?"[^"]+"\s*(//.*)?$`)

// unusedImportFix deletes the import line when it holds that import alone.
func unusedImportFix(sp issueSpan) []issueFix {
	line, ok := readLine(sp.File, sp.Line)
	if !ok || !reImportLine.MatchString(strings.TrimSpace(line)) {
		return nil
	}
	return []issueFix{{
		Title:         "remove the import",
		Applicability: machineApplicable,
		Edits: []issueEdit{{
			Span:    issueSpan{File: sp.File, Line: sp.Line, Col: 1, EndLine: sp.Line + 1, EndCol: 1},
			NewText: "",
		}},
	}}
}

func readLine(file string, n int) (string, bool) {
	if n <= 0 {
		return "", false
	}
	f, err := os.Open(file)
	if err != nil {
		return "", false
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for i := 1; sc.Scan(); i++ {
		if i == n {
			return sc.Text(), true
		}
	}
	return "", false
}

// emitIssue writes issue to w in the format w carries (text by default).
func emitIssue(w io.Writer, issue gnoIssue) {
	format := formatText
	if s, ok := w.(*issueSink); ok {
		format = s.format
	}
	switch format {
	case formatJSON:
		b, err := json.Marshal(issue.enrich().jsonForm())
		if err != nil {
			panic(err)
		}
		_, _ = fmt.Fprintln(w, string(b))
	case formatHuman:
		_, _ = fmt.Fprint(w, issue.enrich().human())
	default:
		_, _ = fmt.Fprintln(w, issue.String())
	}
}

type issueJSON struct {
	Kind     gnoCode    `json:"kind"`
	Code     string     `json:"code,omitempty"`
	Severity string     `json:"severity"`
	Message  string     `json:"message"`
	Location string     `json:"location"`
	Span     issueSpan  `json:"span"`
	Title    string     `json:"title,omitempty"`
	Help     []string   `json:"help,omitempty"`
	Fixes    []issueFix `json:"fixes,omitempty"`
	DocURL   string     `json:"doc_url,omitempty"`
}

func (i gnoIssue) jsonForm() issueJSON {
	j := issueJSON{
		Kind: i.Code, Code: i.Rule, Severity: "error", Message: i.Msg,
		Location: i.Location, Span: i.Span, Help: i.Help, Fixes: i.Fixes, DocURL: i.DocURL,
	}
	if ci := codeIndex[i.Rule]; ci != nil {
		j.Title = ci.Title
	}
	return j
}

// human renders a rustc-style block with the source line and carets.
func (i gnoIssue) human() string {
	var b strings.Builder
	tag := string(i.Code)
	if i.Rule != "" {
		tag = i.Rule
	}
	fmt.Fprintf(&b, "error[%s]: %s\n", tag, i.Msg)
	loc := i.Location
	if i.Span.Line > 0 && i.Span.Col > 0 {
		loc = fmt.Sprintf("%s:%d:%d", i.Span.File, i.Span.Line, i.Span.Col)
	}
	fmt.Fprintf(&b, "  --> %s\n", loc)
	if src, ok := readLine(i.Span.File, i.Span.Line); ok {
		num := strconv.Itoa(i.Span.Line)
		pad := strings.Repeat(" ", len(num))
		fmt.Fprintf(&b, "%s |\n%s | %s\n", pad, num, src)
		if i.Span.Col > 0 {
			// Columns are bytes; carets count runes. Keep tabs so they line up.
			start := min(i.Span.Col-1, len(src))
			width := 1
			if i.Span.EndLine == i.Span.Line && i.Span.EndCol > i.Span.Col {
				width = max(1, utf8.RuneCountInString(src[start:min(i.Span.EndCol-1, len(src))]))
			}
			var ind strings.Builder
			for _, r := range src[:start] {
				if r == '\t' {
					ind.WriteRune('\t')
				} else {
					ind.WriteRune(' ')
				}
			}
			fmt.Fprintf(&b, "%s | %s%s\n", pad, ind.String(), strings.Repeat("^", width))
		}
	}
	for _, h := range i.Help {
		fmt.Fprintf(&b, "  = help: %s\n", h)
	}
	for _, f := range i.Fixes {
		fmt.Fprintf(&b, "  = fix (%s): %s\n", f.Applicability, f.Title)
	}
	if i.Rule != "" {
		fmt.Fprintf(&b, "  = note: run `gno explain %s` for details\n", i.Rule)
	}
	if i.DocURL != "" {
		fmt.Fprintf(&b, "  = see: %s\n", i.DocURL)
	}
	return b.String()
}
