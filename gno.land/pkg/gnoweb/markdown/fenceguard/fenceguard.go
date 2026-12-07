// Package fenceguard keeps goldmark's fenced-code parser from panicking. It
// imports nothing from gnoweb, so the markdown and components packages can
// both build their parsers from it.
package fenceguard

import (
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// fenceGuard refuses a line whose block indent is -1, which goldmark v1.8.2's
// fenced-code parser uses as an index and panics on (yuin/goldmark#568).
type fenceGuard struct{ parser.BlockParser }

func (g fenceGuard) Open(parent ast.Node, reader text.Reader, pc parser.Context) (ast.Node, parser.State) {
	if pc.BlockIndent() < 0 {
		return nil, parser.NoChildren
	}
	return g.BlockParser.Open(parent, reader, pc)
}

// DefaultBlockParsers returns goldmark's default block parsers with the
// fenced-code parser guarded by fenceGuard.
func DefaultBlockParsers() []util.PrioritizedValue {
	fenced := parser.NewFencedCodeBlockParser()
	bps := parser.DefaultBlockParsers()
	for i := range bps {
		if bps[i].Value == fenced {
			bps[i].Value = fenceGuard{fenced}
		}
	}
	return bps
}
