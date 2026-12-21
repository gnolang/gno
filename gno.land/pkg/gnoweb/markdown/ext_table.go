package markdown

import (
	"bytes"
	"regexp"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// MaxTableCellsPerConvert caps the table cells one Convert builds, the empty
// cells goldmark pads short rows with included, well under what gnoweb's 8 MiB
// render output cap holds: each cell writes at least `<td></td>`. A table past
// it stays a plain paragraph.
const MaxTableCellsPerConvert = 1 << 14

type tableBudget struct {
	cells int
}

// tableBudgetKey holds the *tableBudget shared by every parser context of one
// Convert call.
var tableBudgetKey = parser.NewContextKey()

// getTableBudget returns the table budget of pc, creating it on first use.
func getTableBudget(pc parser.Context) *tableBudget {
	b, _ := pc.Get(tableBudgetKey).(*tableBudget)
	if b == nil {
		b = &tableBudget{cells: MaxTableCellsPerConvert}
		pc.Set(tableBudgetKey, b)
	}
	return b
}

// budgetedTableTransformer runs goldmark's table transformer on a paragraph
// only while the table it could build fits the budget left.
type budgetedTableTransformer struct {
	table parser.ParagraphTransformer
}

func (t budgetedTableTransformer) Transform(node *ast.Paragraph, reader text.Reader, pc parser.Context) {
	// goldmark builds a table from the first delimiter row only: the line above
	// it is the header, and every line below it a row padded or cut to the
	// delimiter row's columns.
	lines := node.Lines()
	for i := 1; i < lines.Len(); i++ {
		seg := lines.At(i)
		cols := delimiterColumns(seg.Value(reader.Source()))
		if cols == 0 {
			continue
		}
		rows := lines.Len() - i
		b := getTableBudget(pc)
		if cols*rows > b.cells {
			return
		}
		n := lines.Len()
		t.table.Transform(node, reader, pc)
		// goldmark slices the table's lines off the paragraph when it builds one.
		if lines.Len() != n {
			b.cells -= cols * rows
		}
		return
	}
}

// tableDelimCell matches one cell of a delimiter row, the four alignment
// patterns of goldmark's table extension in one.
var tableDelimCell = regexp.MustCompile(`^\s*:?-+:?\s*$`)

// delimiterColumns returns the columns of line as goldmark's table extension
// parses a delimiter row, or 0 where it would not take line as one. It follows
// isTableDelim and parseDelimiter in goldmark's extension/table.go, so outer
// pipes and an escaped pipe in a cell add no column.
func delimiterColumns(line []byte) int {
	if w, _ := util.IndentWidth(line, 0); w > 3 {
		return 0
	}
	allDashes := true
	for _, c := range line {
		if c != '-' {
			allDashes = false
		}
		if !(util.IsSpace(c) || c == '-' || c == '|' || c == ':') {
			return 0
		}
	}
	if allDashes {
		return 0
	}
	cells := bytes.Split(line, []byte{'|'})
	if util.IsBlank(cells[0]) {
		cells = cells[1:]
	}
	if len(cells) > 0 && util.IsBlank(cells[len(cells)-1]) {
		cells = cells[:len(cells)-1]
	}
	for _, c := range cells {
		if !tableDelimCell.Match(c) {
			return 0
		}
	}
	return len(cells)
}

// escapedPipeTransformer drops the backslash of each `\|` in a code span of a
// table cell, as goldmark's table AST transformer does, in one pass. goldmark's
// transformer checks every escaped pipe of the document against every code
// span text of a cell holding one, so its time grows with the product of the
// two.
type escapedPipeTransformer struct{}

func (escapedPipeTransformer) Transform(doc *ast.Document, reader text.Reader, _ parser.Context) {
	source := reader.Source()
	codeSpans := func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering || n.Kind() != ast.KindCodeSpan {
			return ast.WalkContinue, nil
		}
		for c := n.FirstChild(); c != nil; {
			next := c.NextSibling()
			if t, ok := c.(*ast.Text); ok {
				splitEscapedPipes(n, t, source)
			}
			c = next
		}
		return ast.WalkSkipChildren, nil
	}
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering || n.Kind() != east.KindTableCell {
			return ast.WalkContinue, nil
		}
		_ = ast.Walk(n, codeSpans)
		return ast.WalkSkipChildren, nil
	})
}

// splitEscapedPipes replaces t with raw text segments that leave out the
// backslash of every `\|` it holds.
func splitEscapedPipes(parent ast.Node, t *ast.Text, source []byte) {
	var cur ast.Node = t
	seg := t.Segment
	for {
		i := bytes.Index(source[seg.Start:seg.Stop], []byte(`\|`))
		if i < 0 {
			return
		}
		pos := seg.Start + i
		n1 := ast.NewRawTextSegment(seg.WithStop(pos))
		n2 := ast.NewRawTextSegment(seg.WithStart(pos + 1))
		parent.InsertAfter(parent, cur, n1)
		parent.InsertAfter(parent, n1, n2)
		parent.RemoveChild(parent, cur)
		cur, seg = n2, n2.Segment
	}
}

type tableExtension struct{}

// ExtTable is goldmark's table extension with its paragraph transformer held
// to MaxTableCellsPerConvert and its escaped-pipe pass done in linear time.
var ExtTable = &tableExtension{}

func (e *tableExtension) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(
		parser.WithParagraphTransformers(
			util.Prioritized(budgetedTableTransformer{extension.NewTableParagraphTransformer()}, 200),
		),
		parser.WithASTTransformers(
			util.Prioritized(escapedPipeTransformer{}, 0),
		),
	)
	m.Renderer().AddOptions(renderer.WithNodeRenderers(
		util.Prioritized(extension.NewTableHTMLRenderer(), 500),
	))
}
