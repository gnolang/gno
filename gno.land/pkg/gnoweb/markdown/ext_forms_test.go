package markdown

import (
	"fmt"
	"strings"
	"testing"
)

// TestFormSelectsLinear renders a form holding many selects, each under its
// own name. Rendering one select scanned every element of the form for its
// options, so n names cost n*n (20,000 took 1.5 s).
func TestFormSelectsLinear(t *testing.T) {
	assertLinear(t, newProductionLikeMarkdown(), func(n int) string {
		var b strings.Builder
		b.WriteString("<gno-form>\n")
		for i := range n {
			fmt.Fprintf(&b, "<gno-select name=\"s%d\" value=\"v\" />\n", i)
		}
		b.WriteString("</gno-form>\n")
		return b.String()
	}, 5000)
}

// TestSanitizedFormStaysText passes a form written inside each container
// shape through Block, BlockRich, Blockquote and BlockquoteRich, and checks
// that the render holds no form. BlockRich and BlockquoteRich escape a
// `<gno-…>` tag only where it starts its line and leave one after a `> ` or
// `- ` marker intact, so the renderer must not open a form there: the page
// would offer the user text's form as the realm's own, calling the function
// that text names. Block and Blockquote escape the markers themselves.
func TestSanitizedFormStaysText(t *testing.T) {
	// first comes before the form's opening line, rest before each later line.
	shapes := []struct{ name, first, rest string }{
		{"blockquote", "> ", "> "},
		{"blockquote without space", ">", ">"},
		{"indented blockquote", "   > ", "   > "},
		{"blockquote and tab", ">\t", ">\t"},
		{"dash item", "- ", "  "},
		{"star item", "* ", "  "},
		{"plus item", "+ ", "  "},
		{"ordered item", "1. ", "   "},
		{"ordered item with paren", "1) ", "   "},
		{"dash item and tab", "-\t", "\t"},
		{"dash item and three spaces", "-   ", "    "},
		{"ordered item and two spaces", "1.  ", "    "},
		{"nested blockquote", "> > ", "> > "},
		{"item in blockquote", "> - ", ">   "},
		{"blockquote in item", "- > ", "  > "},
		{"item in ordered item", "1. - ", "     "},
		{"alert", "> [!NOTE]\n> ", "> "},
		{"item continuation", "- item\n\n  ", "  "},
		{"top level", "", ""},
		{"nested item continuation", "- outer\n  - inner\n\n    ", "    "},
		{"nested ordered continuation", "1. outer\n   1. inner\n\n      ", "      "},
		{"nested tab continuation", "-\touter\n\t-\tinner\n\n\t\t", "\t\t"},
		{"nested lazy", "- outer\n  - inner\n    ", "    "},
		{"item continuation and tab", "- item\n\n\t", "\t"},
	}
	for _, fn := range []string{"Block", "BlockRich", "Blockquote", "BlockquoteRich"} {
		for _, s := range shapes {
			t.Run(fn+"/"+s.name, func(t *testing.T) {
				input := s.first + `<gno-form exec="Transfer">` + "\n" +
					s.rest + `<gno-input name="to" value="g1recipient" readonly="true" />` + "\n" +
					s.rest + "</gno-form>"
				html := renderMarkdown(t, callSanitizeGno(t, fn, input, "", ""))
				if strings.Contains(html, "<form") {
					t.Errorf("sanitized input rendered a form:\n%s", html)
				}
			})
		}
	}
}
