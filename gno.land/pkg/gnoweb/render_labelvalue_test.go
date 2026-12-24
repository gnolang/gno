package gnoweb

import (
	"runtime"
	"strings"
	"testing"
	"time"

	md "github.com/gnolang/gno/gno.land/pkg/gnoweb/markdown"
	"github.com/stretchr/testify/assert"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// TestRenderer_LinkParseIsNotQuadratic parses n copies of a link, then 4n,
// with the realm and documentation instances. goldmark steps back over a
// paragraph's lines to read each label, and reads an unclosed link's
// destination to the end of its line, so unguarded the larger input takes 16
// times as long; the fastest of 5 runs per size keeps a GC pause out of the
// ratio.
func TestRenderer_LinkParseIsNotQuadratic(t *testing.T) {
	r := newTestRenderer()
	for name, tc := range map[string]struct {
		gm   goldmark.Markdown
		line string
	}{
		"realm shortcut link":    {r.gm, "[a]\n"},
		"realm footnote":         {r.gm, "[^a]\n"},
		"documentation":          {r.documentationGM, "[a]\n"},
		"realm <> destination":   {r.gm, "[b](<y "},
		"realm bare destination": {r.gm, "[b](y"},
	} {
		t.Run(name, func(t *testing.T) {
			measure := func(n int) time.Duration {
				src := []byte(strings.Repeat(tc.line, n))
				best := time.Duration(1<<63 - 1)
				for range 5 {
					runtime.GC()
					start := time.Now()
					tc.gm.Parser().Parse(text.NewReader(src), parser.WithContext(md.NewGnoParserContext(md.GnoContext{})))
					best = min(best, time.Since(start))
				}
				return best
			}
			const n = 16000
			small, large := measure(n), measure(4*n)
			assert.Less(t, large, 10*small, "n=%d took %v, 4n took %v", n, small, large)
		})
	}
}
