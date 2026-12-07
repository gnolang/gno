package markdown

import (
	"bytes"
	"math/rand"
	"strings"
	"testing"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/text"
	"golang.org/x/net/html"
)

// tokenizerForeignLineTag is parseForeignLineTag read straight off
// ParseHTMLTokens, the reference scanForeignLineTag must match.
func tokenizerForeignLineTag(line []byte) (foreignTagKind, string) {
	toks, err := ParseHTMLTokens(bytes.NewReader(line))
	if err != nil || len(toks) != 1 || toks[0].Data != "gno-foreign" {
		return foreignTagNone, ""
	}
	tok := toks[0]
	var label string
	if len(tok.Attr) != 0 {
		if len(tok.Attr) != 1 || tok.Attr[0].Key != "label" {
			return foreignTagNone, ""
		}
		label = tok.Attr[0].Val
	}
	switch tok.Type {
	case html.StartTagToken:
		return foreignTagOpen, label
	case html.EndTagToken:
		return foreignTagClose, ""
	}
	return foreignTagNone, ""
}

// randomTagLine builds a line from the pieces that decide how the tokenizer
// reads a tag: names, quotes, `=`, `/`, the bytes it counts as space, and a
// second tag after the first.
func randomTagLine(r *rand.Rand) []byte {
	starts := []string{"<gno-foreign", "</gno-foreign", "<GNO-Foreign", "<gno-columns", "</gno-columns", "<gno-columns-sep", "<gno-form", "</gno-form", "<gno-input", "<gno-textarea", "<gno-select", ""}
	pieces := []string{
		"<", "</", ">", "/", "/>", "=", `"`, "'", " ", "\t", "\f", "\v", "\r", "\x00", "x", "-->", "<!--", "<?", "<a", "</a", "&amp;", "&#x3e;",
		"label", "LABEL", "label=", `label="a"`, "label='>'", "label=b", "=label", `name="n"`, "gno-textarea", "\u212a", "\u017f",
	}
	var b bytes.Buffer
	b.WriteString(starts[r.Intn(len(starts))])
	for n := r.Intn(12); n > 0; n-- {
		b.WriteString(pieces[r.Intn(len(pieces))])
	}
	if r.Intn(3) > 0 {
		b.WriteByte('>')
	}
	return b.Bytes()
}

// TestTagLinesMatchTokenizer compares the checks that skip the tokenizer
// with it on random lines: the foreign and columns checks return what reading
// the line with ParseHTMLTokens returns, and parseFormTag skips only lines a
// form renders as an invalid-tag error. Such a line records the error as a
// FormInput whatever tag it names, and every invalid-tag error renders the
// same comment.
func TestTagLinesMatchTokenizer(t *testing.T) {
	// Lines a random draw rarely builds: a duplicate label whose second
	// value ends in `/`, a dropped trailing tag, an end tag's attributes.
	fixed := []string{
		"<gno-foreign label=x/ label=a/>", "<gno-foreign label=a/>", "<gno-foreign label/>",
		"<gno-foreign><x", "<gno-foreign></x y=\"", "<gno-foreign><", "</gno-foreign label=\"x\">",
	}
	r := rand.New(rand.NewSource(1))
	for i := 0; i < 200000+len(fixed); i++ {
		var line []byte
		if i < len(fixed) {
			line = []byte(fixed[i])
		} else {
			line = randomTagLine(r)
		}

		kind, label := parseForeignLineTag(line)
		wantKind, wantLabel := tokenizerForeignLineTag(line)
		if kind != wantKind || label != wantLabel {
			t.Fatalf("parseForeignLineTag(%q) = %v, %q; the tokenizer reads %v, %q", line, kind, label, wantKind, wantLabel)
		}
		if scanned, _ := scanForeignLineTag(line); scanned != wantKind {
			t.Fatalf("scanForeignLineTag(%q) = %v; the tokenizer reads %v", line, scanned, wantKind)
		}

		toks, err := ParseHTMLTokens(bytes.NewReader(line))
		one := err == nil && len(toks) == 1
		var colWant GnoColumnTag
		if one {
			colWant = columnTagOf(toks[0])
		}
		if got := parseLineTag(line); got != colWant {
			t.Fatalf("parseLineTag(%q) = %v; the tokenizer reads %v", line, got, colWant)
		}

		// A form line the guard skips must be one Open ignores and
		// Continue turns into an invalid-tag error.
		if _, ok := parseFormTag(line); !ok {
			trimmed := bytes.TrimSpace(line)
			toks, err = ParseHTMLTokens(bytes.NewReader(trimmed))
			if len(trimmed) != 0 && err == nil && len(toks) == 1 && formLineIsTag(toks[0]) {
				t.Fatalf("parseFormTag(%q) skipped %v", line, toks[0])
			}
		}
	}
}

func columnTagOf(tok html.Token) GnoColumnTag {
	switch {
	case tok.Data == "gno-columns" && tok.Type == html.StartTagToken:
		return GnoColumnTagOpen
	case tok.Data == "gno-columns" && tok.Type == html.EndTagToken:
		return GnoColumnTagClose
	case tok.Data == "gno-columns-sep" && (tok.Type == html.StartTagToken || tok.Type == html.SelfClosingTagToken):
		return GnoColumnTagSep
	}
	return GnoColumnTagUndefined
}

func formLineIsTag(tok html.Token) bool {
	switch tok.Data {
	case formTagName:
		return tok.Type == html.StartTagToken || tok.Type == html.EndTagToken
	case formInputTag, formTextareaTag, formSelectTag:
		return tok.Type == html.SelfClosingTagToken
	}
	return false
}

// parseAllocsPerLine returns the allocations m's parser makes for each line
// added between head and tail.
func parseAllocsPerLine(m goldmark.Markdown, head, line, tail string) float64 {
	allocs := func(n int) float64 {
		src := []byte(head + strings.Repeat(line+"\n", n) + tail)
		return testing.AllocsPerRun(5, func() { m.Parser().Parse(text.NewReader(src)) })
	}
	return (allocs(2000) - allocs(1000)) / 1000
}

// TestForeignBodyLinesDoNotAllocate: a body line is appended to the body
// and costs no allocation of its own, tag or not.
func TestForeignBodyLinesDoNotAllocate(t *testing.T) {
	m := goldmark.New()
	ExtForeign.Extend(m, nil)
	for _, line := range []string{"x", "<x>", "<gno-foreign>\n</gno-foreign>", "<gno-foreign label=\"a\">\n</gno-foreign>"} {
		if n := parseAllocsPerLine(m, "<gno-foreign>\n", line, "</gno-foreign>\n"); n > 0.5 {
			t.Errorf("each %q body line allocates %.2f times", line, n)
		}
	}
}

// TestColumnsAndFormsSkipOtherLines: a line holding no columns or form tag
// costs those parsers no allocation.
func TestColumnsAndFormsSkipOtherLines(t *testing.T) {
	plain := parseAllocsPerLine(goldmark.New(), "a\n", "<x>", "")
	for name, extend := range map[string]func(goldmark.Markdown){
		"columns": ExtColumns.Extend,
		"forms":   ExtForms.Extend,
	} {
		m := goldmark.New()
		extend(m)
		if n := parseAllocsPerLine(m, "a\n", "<x>", "") - plain; n > 0.5 {
			t.Errorf("%s: each paragraph line starting with `<` allocates %.2f more times", name, n)
		}
	}

	m := goldmark.New()
	ExtForms.Extend(m)
	if n := parseAllocsPerLine(m, "<gno-form>\n", "x", "</gno-form>\n"); n > 1.5 {
		t.Errorf("each form line holding no tag allocates %.2f times, more than the error it adds", n)
	}
}
