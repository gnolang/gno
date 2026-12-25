package gnolang

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSameTypeID(t *testing.T) {
	t.Parallel()

	loc := func(line int) Location {
		return Location{PkgPath: "p/a", File: "a.gno", Span: Span{Pos: Pos{Line: line, Column: 1}, End: Pos{Line: line, Column: 9}}}
	}
	declared := func(path string, loc Location, name Name) Type {
		return &DeclaredType{PkgPath: path, ParentLoc: loc, Name: name, Base: &SliceType{Elt: IntType}}
	}
	// Two of each, so equal types are also met as distinct Go pointers.
	var types []Type
	for range 2 {
		types = append(types,
			IntType,
			&SliceType{Elt: IntType},
			&SliceType{Elt: StringType},
			&PointerType{Elt: declared("p/a", Location{}, "T")},
			RefType{ID: "p/a.T"},
			declared("p/a", Location{}, "T"),
			declared("p/a", Location{}, "U"),
			declared("p/b", Location{}, "T"),
			declared("p/a", loc(1), "T"), // local types of one name
			declared("p/a", loc(2), "T"),
		)
	}
	for _, a := range types {
		for _, b := range types {
			assert.Equal(t, a.TypeID() == b.TypeID(), sameTypeID(a, b), "%s, %s", a.TypeID(), b.TypeID())
		}
	}
}
