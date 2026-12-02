package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseSpan(t *testing.T) {
	cases := map[string]issueSpan{
		"a.gno:4:2":         {File: "a.gno", Line: 4, Col: 2},
		"a.gno:4":           {File: "a.gno", Line: 4},
		"x/a.gno:6:2-18":    {File: "x/a.gno", Line: 6, Col: 2, EndLine: 6, EndCol: 18},
		"x/a.gno:6:2-7:3''": {File: "x/a.gno", Line: 6, Col: 2, EndLine: 7, EndCol: 3},
		"some/dir":          {File: "some/dir"},
	}
	for in, want := range cases {
		assert.Equal(t, want, parseSpan(in), in)
	}
}

// The text format must stay byte-identical to the historic String().
func TestEmitIssueTextUnchanged(t *testing.T) {
	issue := gnoIssue{Code: gnoTypeCheckError, Msg: `"strings" imported and not used`, Confidence: 1, Location: "a.gno:4:2"}
	want := "a.gno:4:2: \"strings\" imported and not used (code=gnoTypeCheckError)\n"
	var plain, sink bytes.Buffer
	emitIssue(&plain, issue)
	emitIssue(&issueSink{WriteCloser: nopCloser{&sink}, format: formatText}, issue)
	assert.Equal(t, want, plain.String())
	assert.Equal(t, want, sink.String())
}

func TestEmitIssueJSON(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.gno")
	require.NoError(t, os.WriteFile(f, []byte("package a\n\nfunc F(cur realm) {\n\tb.Set(cur, 1)\n}\n"), 0o644))
	issue := gnoIssue{Code: gnoPreprocessError, Msg: "cannot cur-call to external realm function b.Set from a", Location: f + ":4:2-15"}
	var out bytes.Buffer
	emitIssue(&issueSink{WriteCloser: nopCloser{&out}, format: formatJSON}, issue)
	var j issueJSON
	require.NoError(t, json.Unmarshal(out.Bytes(), &j))
	assert.Equal(t, "GNO2009", j.Code)
	require.Len(t, j.Fixes, 1)
	e := j.Fixes[0].Edits[0]
	assert.Equal(t, issueSpan{File: f, Line: 4, Col: 8, EndLine: 4, EndCol: 11}, e.Span)
	assert.Equal(t, "cross(cur)", e.NewText)
}

func TestUnusedImportFixOnlyAlone(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.gno")
	require.NoError(t, os.WriteFile(f, []byte("package a\n\nimport (\"strings\"; \"fmt\")\n"), 0o644))
	assert.Nil(t, unusedImportFix(issueSpan{File: f, Line: 3, Col: 9}))
}

type nopCloser struct{ *bytes.Buffer }

func (nopCloser) Close() error { return nil }

// The type checker points at the call's ")"; an inner call must not take the fix.
func TestCrossArgFixNestedCall(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.gno")
	line := "\tbeta.Set(len(\"a)b\"))"
	require.NoError(t, os.WriteFile(f, []byte("package a\n\n"+line+"\n"), 0o644))
	fixes := crossArgFix(issueSpan{File: f, Line: 3, Col: len(line)}, true)
	require.Len(t, fixes, 1)
	assert.Equal(t, 11, fixes[0].Edits[0].Span.Col) // just after "beta.Set("
}

// Columns are bytes; carets must line up after non-ASCII text.
func TestHumanCaretNonASCII(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.gno")
	src := "\t_ = \"日本語\"; beta.Set(cur, 1)"
	require.NoError(t, os.WriteFile(f, []byte("package a\n\n"+src+"\n"), 0o644))
	col := len("\t_ = \"日本語\"; ") + 1
	issue := gnoIssue{Code: gnoPreprocessError, Msg: "x", Span: issueSpan{File: f, Line: 3, Col: col, EndLine: 3, EndCol: col + len("beta.Set")}}
	want := "  | \t" + strings.Repeat(" ", len([]rune("_ = \"日本語\"; "))) + "^^^^^^^^\n"
	assert.Contains(t, issue.human(), want)
}
