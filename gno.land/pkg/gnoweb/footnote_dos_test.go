package gnoweb

import (
	"bytes"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	md "github.com/gnolang/gno/gno.land/pkg/gnoweb/markdown"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// footnotePage writes n footnote definitions, then a reference to each in
// order, a hundred to a paragraph.
func footnotePage(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "[^%d]: x\n", i)
	}
	for i := range n {
		if i%100 == 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "[^%d]", i)
	}
	return b.String()
}

// nestedFootnotePage writes lines of footnote definitions nested past the
// container-depth cap, about n definitions in all, after one referenced
// definition. Each definition the cap refuses stays on its line as text that
// reads like a reference.
func nestedFootnotePage(n int) string {
	var b strings.Builder
	b.WriteString("[^z]\n\n[^z]: z\n\n")
	depth := md.MaxContainerDepth + 8
	label := 0
	for range n / depth {
		for range depth {
			fmt.Fprintf(&b, "[^%d]: ", label)
			label++
		}
		b.WriteString("a\n\n")
	}
	return b.String()
}

// TestFootnotesLinearProductionRender requires four times the footnotes, the
// `!x^` runs, the lines of one paragraph each holding a reference or the
// definitions nested past the depth cap, to take less than ten times as long,
// on a page and in a
// <gno-foreign> block: 4 times is linear, 16 quadratic. Each size keeps its
// fastest of 5 runs, and the runs alternate so a burst of load on the machine
// slows both sizes.
func TestFootnotesLinearProductionRender(t *testing.T) {
	gm := makeProductionRenderer()
	render := func(src string) time.Duration {
		var buf bytes.Buffer
		runtime.GC()
		start := time.Now()
		require.NoError(t, gm.Convert([]byte(src), &buf))
		return time.Since(start)
	}
	pages := map[string]func(int) string{
		"definitions": footnotePage,
		"bang":        func(n int) string { return strings.Repeat("!a^", n) },
		"lines":       func(n int) string { return "[^1]: x\n\n" + strings.Repeat("a[^1]\n", n) },
		"nested":      nestedFootnotePage,
	}
	wraps := map[string]func(string) string{
		"page":    func(s string) string { return s },
		"foreign": func(s string) string { return "<gno-foreign>\n" + s + "\n</gno-foreign>\n" },
	}
	for pname, page := range pages {
		for wname, wrap := range wraps {
			const n = 6000
			smallSrc, largeSrc := wrap(page(n)), wrap(page(4*n))
			small, large := time.Duration(1<<63-1), time.Duration(1<<63-1)
			for range 5 {
				small = min(small, render(smallSrc))
				large = min(large, render(largeSrc))
			}
			if large < 20*time.Millisecond {
				continue // below this the ratio is noise; nothing quadratic stays there
			}
			assert.Less(t, large, 10*small, "%s, %s: n=%d took %v, 4n took %v", pname, wname, n, small, large)
		}
	}
}
