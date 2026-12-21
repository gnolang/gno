package markdown

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
)

// ExtTable renders every table goldmark's own extension renders, escaped
// pipes in code spans included.
func TestExtTable_MatchesGoldmarkTable(t *testing.T) {
	inputs := []string{
		"|a|b|\n|-|-|\n|1|2|\n",
		"|h|\n|-|\n|`a\\|b`|\n",
		"|`x\\|y`|h|\n|-|-|\n|`\\|\\|`|*`a\\|b`*|\n",
		"|h|\n|-|\n|a \\| b|\n",
		"|h|\n|-|\n|`a\\\\|b`|\n",
		"|h|\n|-|\n|`a` b \\| `c\\|d`|\n",
		"intro\n|h|h|\n|:-|-:|\n|`\\|`|\n|x|y|z|\n",
		"> |h|\n> |-|\n> |`a\\|b`|\n",
		"- |h|\n  |-|\n  |`a\\|b`|\n",
		"|h|\n|-|\n" + strings.Repeat("|`\\|`|\n", 50),
	}
	render := func(ext goldmark.Extender, src string) string {
		var buf bytes.Buffer
		require.NoError(t, goldmark.New(goldmark.WithExtensions(ext)).Convert([]byte(src), &buf))
		return buf.String()
	}
	for _, src := range inputs {
		require.Equal(t, render(extension.Table, src), render(ExtTable, src), "input %q", src)
	}
}

// delimiterColumns reads every line goldmark could take as a delimiter row
// the way goldmark does: a column more or fewer charges the cell budget for a
// table goldmark does not build. Every line of up to five bytes from the
// characters a delimiter row may hold, and one that it may not, is compared.
func TestDelimiterColumns_MatchesGoldmark(t *testing.T) {
	plain := goldmark.New()
	tables := goldmark.New(goldmark.WithExtensions(extension.Table))
	// goldmarkColumns returns the columns goldmark builds a table with when
	// line follows a header of as many cells, or 0 where no header makes one.
	goldmarkColumns := func(line string) int {
		for m := 1; m <= len(line)+1; m++ {
			src := []byte(strings.Repeat("h|", m-1) + "h\n" + line + "\n")
			doc := tables.Parser().Parse(text.NewReader(src))
			if tbl, ok := doc.FirstChild().(*east.Table); ok {
				return len(tbl.Alignments)
			}
		}
		return 0
	}
	// inParagraph reports whether line stays a paragraph line after a header,
	// as a line must for the table transformer to see it.
	inParagraph := func(line string) bool {
		doc := plain.Parser().Parse(text.NewReader([]byte("h\n" + line + "\n")))
		p, ok := doc.FirstChild().(*ast.Paragraph)
		return ok && p.NextSibling() == nil && p.Lines().Len() == 2
	}
	lines := []string{"|-|-|", " :-: | -- ", "|:-|-:|\r", "   -|-", "    -|-", "\t-|-", "-\v|-"}
	var gen func(prefix string)
	gen = func(prefix string) {
		lines = append(lines, prefix)
		if len(prefix) == 5 {
			return
		}
		for _, c := range "-|: \t\vx" {
			gen(prefix + string(c))
		}
	}
	gen("")
	compared := 0
	for _, line := range lines {
		if !inParagraph(line) {
			continue
		}
		compared++
		require.Equal(t, goldmarkColumns(line), delimiterColumns([]byte(line+"\n")), "line %q", line)
	}
	require.Greater(t, compared, 10_000)
}

// An escaped pipe in a code span on every row renders in linear time. The 4n
// rows stay under MaxTableCellsPerConvert; each paragraph after the table is a
// header wider than its delimiter row, which adds escaped pipes but no table.
func TestExtTable_EscapedPipesLinear(t *testing.T) {
	stale := "|`" + strings.Repeat(`\|`, 20) + "`|x|\n|-|\n\n"
	assertLinear(t, newProductionLikeMarkdown(), func(n int) string {
		return "|h|\n|-|\n" + strings.Repeat("|`\\|`|\n", n) + "\n" + strings.Repeat(stale, n)
	}, 1000)
}
