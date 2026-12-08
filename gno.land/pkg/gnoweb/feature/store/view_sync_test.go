package store

import (
	"cmp"
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fromTyped reads view/v1's fields by position: each response struct must
// list the exported fields of its view type, by name and in order.
func TestResponsesMatchViewV1(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "../../../../../examples/gno.land/p/gnoland/store/view/v1/view.gno", nil, 0)
	require.NoError(t, err)
	fields := map[string][]string{}
	for _, d := range f.Decls {
		if g, ok := d.(*ast.GenDecl); ok && g.Tok == token.TYPE {
			for _, s := range g.Specs {
				ts := s.(*ast.TypeSpec)
				for _, fl := range ts.Type.(*ast.StructType).Fields.List {
					for _, n := range fl.Names {
						fields[ts.Name.Name] = append(fields[ts.Name.Name], n.Name)
					}
				}
			}
		}
	}
	renamed := map[string]string{"Week": "Stars7d"}
	for view, v := range map[string]any{
		"Home": homeResponse{}, "Build": buildResponse{}, "Page": pageResponse{},
		"Category": category{}, "Shelf": shelf{}, "List": listRef{}, "Pulse": pulse{},
		"Builder": builder{}, "Listing": listing{},
	} {
		var got []string
		rt := reflect.TypeOf(v)
		for i := range rt.NumField() {
			if f := rt.Field(i); f.IsExported() {
				got = append(got, cmp.Or(renamed[f.Name], f.Name))
			}
		}
		assert.Equal(t, fields[view][:len(got)], got, view)
	}
}
