package state

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// resolveNameFixture is vm/qeval_json for gno.land/r/sys/users.ResolveName("test1"):
// a pointer to a stored UserData, and a bool.
const resolveNameFixture = `{"results":[` +
	`{"T":{"@type":"/gno.PointerType","Elt":{"@type":"/gno.RefType","ID":"gno.land/r/sys/users.UserData"}},` +
	`"V":{"@type":"/gno.PointerValue","TV":null,"Base":{"@type":"/gno.RefValue","ObjectID":"0ed754d80e40da2645666583e74d4ab093970a6a:534","Hash":"65c78d32cc4893fc17f9addab1c7e77e0badc133"},"Index":"0"}},` +
	`{"T":{"@type":"/gno.PrimitiveType","value":"4"},"N":"AQAAAAAAAAA="}]}`

func TestEvalTree(t *testing.T) {
	t.Parallel()

	html, err := EvalTree([]byte(resolveNameFixture), "/r/sys/users", 1000, 10_000)
	require.NoError(t, err)
	assert.Contains(t, html, `<span class="name">0</span>`)
	assert.Contains(t, html, `<span class="type">*users.UserData</span>`)
	assert.Contains(t, html, `hx-get="/r/sys/users$frag=node&amp;idx=0&amp;oid=0ed754d80e40da2645666583e74d4ab093970a6a%3A534&amp;state&amp;tid=gno.land/r/sys/users.UserData&amp;view=tree"`,
		"the stored value expands through the explorer's fragment")
	assert.Contains(t, html, `<span class="name">1</span>`)
	assert.Contains(t, html, `data-value="true"`)

	_, err = EvalTree([]byte(resolveNameFixture), "/r/sys/users", 1000, 1000)
	assert.ErrorIs(t, err, ErrTreeTooLarge)
}

// TestEvalTreeSingleResult covers ResolveAddress on r/sys/users: its only
// result is named result, not 0.
func TestEvalTreeSingleResult(t *testing.T) {
	t.Parallel()

	const raw = `{"results":[` +
		`{"T":{"@type":"/gno.PointerType","Elt":{"@type":"/gno.RefType","ID":"gno.land/r/sys/users.UserData"}},` +
		`"V":{"@type":"/gno.PointerValue","TV":null,"Base":{"@type":"/gno.RefValue","ObjectID":"0ed754d80e40da2645666583e74d4ab093970a6a:530","Hash":"87e68f3ae19cecd4c65ffd9cb86fa88c20b859eb"},"Index":"0"}}]}`

	html, err := EvalTree([]byte(raw), "/r/sys/users", 1000, 10_000)
	require.NoError(t, err)
	assert.Contains(t, html, `<span class="name">result</span>`)
	assert.Contains(t, html, `aria-label="Open result as standalone page"`)
}

// TestEvalTreeUnstored covers a value the expression built, such as
// struct{A int}{1}: its ObjectID has the PkgID but NewTime 0, as it was
// never stored, so it gets no link.
func TestEvalTreeUnstored(t *testing.T) {
	t.Parallel()

	const raw = `{"results":[{"T":{"@type":"/gno.StructType","PkgPath":"gno.land/r/sys/users","Fields":[` +
		`{"Name":"A","Type":{"@type":"/gno.PrimitiveType","value":"32"}}]},` +
		`"V":{"@type":"/gno.StructValue","ObjectInfo":{"ID":"0ed754d80e40da2645666583e74d4ab093970a6a:0"},` +
		`"Fields":[{"T":{"@type":"/gno.PrimitiveType","value":"32"},"N":"AQAAAAAAAAA="}]}}]}`

	html, err := EvalTree([]byte(raw), "/r/sys/users", 1000, 10_000)
	require.NoError(t, err)
	assert.Contains(t, html, `<span class="name">A</span>`)
	assert.NotContains(t, html, "Inspect")
	assert.NotContains(t, html, ":0")
}

// TestEvalTreeDeclaredPrimitive covers dao.ProposalID(5) on r/gov/dao: its
// RefType does not say how to read N, so the result is not shown as a tree.
func TestEvalTreeDeclaredPrimitive(t *testing.T) {
	t.Parallel()

	const raw = `{"results":[{"T":{"@type":"/gno.RefType","ID":"gno.land/r/gov/dao.ProposalID"},"N":"BQAAAAAAAAA="}]}`
	_, err := EvalTree([]byte(raw), "/r/gov/dao", 1000, 10_000)
	assert.ErrorContains(t, err, "declared type gno.land/r/gov/dao.ProposalID")
}

// TestEvalTreeNestedDeclaredPrimitive covers []ProposalID{5} and
// []ProposalID{0} on r/gov/dao: an element's N cannot be read either, but a
// zero one is known to be the zero value.
func TestEvalTreeNestedDeclaredPrimitive(t *testing.T) {
	t.Parallel()

	slice := func(elem string) []byte {
		return []byte(`{"results":[{"T":{"@type":"/gno.SliceType","Elt":{"@type":"/gno.RefType","ID":"gno.land/r/gov/dao.ProposalID"},"Vrd":false},` +
			`"V":{"@type":"/gno.SliceValue","Base":{"@type":"/gno.ArrayValue","ObjectInfo":{"ID":"05205da726e0966d2f77f1ac2207582370bdf007:0","ModTime":"0","RefCount":"0","LastObjectSize":"0"},` +
			`"List":[` + elem + `],"Data":null},"Offset":"0","Length":"1","Maxcap":"1"}}]}`)
	}

	_, err := EvalTree(slice(`{"T":{"@type":"/gno.RefType","ID":"gno.land/r/gov/dao.ProposalID"},"N":"BQAAAAAAAAA="}`), "/r/gov/dao", 1000, 10_000)
	assert.ErrorContains(t, err, "declared type dao.ProposalID")

	html, err := EvalTree(slice(`{"T":{"@type":"/gno.RefType","ID":"gno.land/r/gov/dao.ProposalID"}}`), "/r/gov/dao", 1000, 10_000)
	require.NoError(t, err)
	assert.Contains(t, html, `&lt;zero&gt;`)
}

// TestEvalTreeTypedNil covers ResolveName("nobody") on r/sys/users: a nil
// *UserData, and false.
func TestEvalTreeTypedNil(t *testing.T) {
	t.Parallel()

	const raw = `{"results":[` +
		`{"T":{"@type":"/gno.PointerType","Elt":{"@type":"/gno.RefType","ID":"gno.land/r/sys/users.UserData"}}},` +
		`{"T":{"@type":"/gno.PrimitiveType","value":"4"}}]}`

	html, err := EvalTree([]byte(raw), "/r/sys/users", 1000, 10_000)
	require.NoError(t, err)
	assert.Contains(t, html, `data-type="*users.UserData" data-value="nil">nil<`)
	assert.Contains(t, html, `data-value="false"`)
}

func TestEvalTreeString(t *testing.T) {
	t.Parallel()

	eval := func(typ, s string) string {
		raw := fmt.Sprintf(`{"results":[{"T":%s,"V":{"@type":"/gno.StringValue","value":%q}}]}`, typ, s)
		html, err := EvalTree([]byte(raw), "/r/a", 1000, 10_000)
		require.NoError(t, err)
		return html
	}
	const str = `{"@type":"/gno.PrimitiveType","value":"16"}`

	long := strings.Repeat("a", 1000)
	assert.Contains(t, eval(str, long), `&#34;`+long+`&#34;<`, "a result is not cut like a field")
	assert.Contains(t, eval(`{"@type":"/gno.RefType","ID":".uverse.address"}`, long), `&#34;`+long+`&#34;<`,
		"nor is one of a declared string type")

	// struct{B string}{long}: a string inside a result is not cut either.
	raw := fmt.Sprintf(`{"results":[{"T":{"@type":"/gno.StructType","PkgPath":"gno.land/r/a","Fields":[{"Name":"B","Type":%s}]},`+
		`"V":{"@type":"/gno.StructValue","Fields":[{"T":%s,"V":{"@type":"/gno.StringValue","value":%q}}]}}]}`, str, str, long)
	html, err := EvalTree([]byte(raw), "/r/a", 1000, 10_000)
	require.NoError(t, err)
	assert.Contains(t, html, `<span class="name">B</span>`)
	assert.Contains(t, html, `&#34;`+long+`&#34;<`, "nor is a field of one")

	assert.Contains(t, eval(str, long+"é"), `&#34;`+long+`&#34;… (truncated: first 1000 of 1002 bytes shown)<`)
	assert.Contains(t, eval(str, long[1:]+"é"), `&#34;`+long[1:]+`&#34;… (truncated: first 999 of 1001 bytes shown)<`,
		"the cut does not split a rune")
}

func TestEvalTreeMalformed(t *testing.T) {
	t.Parallel()

	_, err := EvalTree([]byte(`{"results":`), "/r/a", 1000, 10_000)
	assert.Error(t, err)
}
