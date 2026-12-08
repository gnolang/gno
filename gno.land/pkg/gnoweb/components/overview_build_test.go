package components

import (
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/gnolang/gno/gno.land/pkg/gnoweb/weburl"
	"github.com/gnolang/gno/gnovm/pkg/doc"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/stretchr/testify/require"
)

func TestComputeStats(t *testing.T) {
	t.Parallel()
	files := []string{"main.gno", "util.gno", "main_test.gno", "README.md", "gnomod.toml"}
	jdoc := &doc.JSONDocumentation{
		Funcs: []*doc.JSONFunc{
			{Name: "Hello"}, {Name: "internal"}, {Name: "WithCross", Crossing: true},
		},
		// "hidden" is unexported: it must not be counted (the page only lists
		// exported types), matching the render path's filter.
		Types: []*doc.JSONType{{Name: "Config"}, {Name: "State"}, {Name: "hidden"}},
		// Const/var counts follow the exported inner names, so the unexported
		// "secret" var group is excluded — sidebar totals match the sections shown.
		Values: []*doc.JSONValueDecl{
			{Const: true, Values: []*doc.JSONValue{{Name: "MaxN"}}},
			{Const: true, Values: []*doc.JSONValue{{Name: "MinN"}}},
			{Const: false, Values: []*doc.JSONValue{{Name: "Cache"}}},
			{Const: false, Values: []*doc.JSONValue{{Name: "secret"}}},
		},
	}
	imports := []ImportLink{{Path: "strings"}, {Path: "gno.land/p/demo/avl"}}
	got := computeStats(files, jdoc, imports)
	require.Equal(t, PackageStats{
		FileCount:     5,
		GnoFileCount:  3,
		TestCount:     1,
		FuncCount:     3,
		ExportedFunc:  2,
		TypeCount:     2,
		ConstCount:    2,
		VarCount:      1,
		ImportCount:   2,
		CrossingCount: 1,
	}, got)
}

func TestBugsNotInDoc(t *testing.T) {
	t.Parallel()
	// A BUG note whose text is already in the package doc (go/doc keeps it there
	// when the note lives in the package comment) is dropped to avoid a double
	// render; a floating note absent from the doc is kept.
	got := bugsNotInDoc(
		[]string{"thing A is broken", "thing B is broken"},
		"Package foo does things.\n\nBUG(alice): thing A is broken\n",
	)
	require.Equal(t, []string{"thing B is broken"}, got)

	require.Nil(t, bugsNotInDoc(nil, "anything"))
}

func TestBugsNotInDoc_ScanBudget(t *testing.T) {
	t.Parallel()
	// Each note is charged the doc's length times its own: two 128-byte notes
	// against a 1 MiB doc fill the budget, so the third is kept without a
	// search, though its text is in the doc.
	note := strings.Repeat("x", 128)
	got := bugsNotInDoc([]string{note, note, note}, strings.Repeat("x", 1<<20))
	require.Equal(t, []string{note}, got)
}

func TestBugsNotInDoc_LongNoteCharged(t *testing.T) {
	t.Parallel()
	// A 16 KiB note against a 1 MiB doc is charged 16 GiB of comparisons, past
	// the budget, so it is kept without a search, though its text is in the doc.
	note := strings.Repeat("x", 16<<10)
	got := bugsNotInDoc([]string{note}, strings.Repeat("x", 1<<20))
	require.Equal(t, []string{note}, got)
}

func TestBugsNotInDoc_ShortNoteChargedAs64(t *testing.T) {
	t.Parallel()
	// A two-byte note is charged as 64 bytes per doc byte: four fill the
	// budget against a 1 MiB doc, so the fifth is kept without a search,
	// though its text is in the doc.
	got := bugsNotInDoc([]string{"xx", "xx", "xx", "xx", "xx"}, strings.Repeat("x", 1<<20))
	require.Equal(t, []string{"xx"}, got)
}

func TestBugsNotInDoc_SkippedNoteChargesNothing(t *testing.T) {
	t.Parallel()
	// A note past what is left of the budget is kept unchecked and charges
	// nothing, so the next note still fits and is searched.
	long := strings.Repeat("x", 16<<10)
	got := bugsNotInDoc([]string{long, "x"}, strings.Repeat("x", 1<<20))
	require.Equal(t, []string{long}, got)
}

func TestBugsNotInDoc_NoteLongerThanDocFree(t *testing.T) {
	t.Parallel()
	// A note longer than the doc needs no search and charges nothing, so the
	// four doc-length notes after it still fill the budget exactly. Charged,
	// the long note would leave room for two of them.
	doc := strings.Repeat("x", 8<<10)
	long := strings.Repeat("y", 8<<10+1)
	got := bugsNotInDoc([]string{long, doc, doc, doc, doc}, doc)
	require.Equal(t, []string{long}, got)
}

func TestBugsNotInDoc_QdocMarkdown(t *testing.T) {
	t.Parallel()
	// The package doc comes from qdoc as Markdown while each note keeps its raw
	// text: a note in the package comment must still be found there when the
	// Markdown escapes it, links it or joins its lines (#6492).
	tests := []struct {
		name string
		src  string // comments before "package foo"
		kept []string
	}{
		{
			name: "plain",
			src:  "// Package foo.\n//\n// BUG(a): plain note is broken.",
		},
		{
			name: "escaped characters",
			src:  "// Package foo.\n//\n// BUG(a): *emphasis* _under_ `tick` <tag> back\\slash [br] x.",
		},
		{
			name: "line breaks",
			src:  "// Package foo.\n//\n// BUG(a): note spanning\n// two lines\n// is broken.",
		},
		{
			name: "line start escapes",
			src:  "// Package foo.\n//\n// BUG(a): first\n//\n// - not a list\n// 1. not a list\n// # not a heading",
		},
		{
			name: "doc links and urls",
			src:  "// Package foo.\n//\n// BUG(a): see [Hello], [strings.Split], [Nope] and https://example.com/x_(y).",
		},
		{
			name: "code block",
			src:  "// Package foo.\n//\n// BUG(a): first\n//\n//\tcode \\* [here](x)",
		},
		{
			name: "note followed by package prose",
			src:  "// Package foo.\n//\n// BUG(a): in the package comment.\n//\n// More *package* prose.",
		},
		{
			name: "floating note",
			src:  "// BUG(a): floating *note* is broken.\n\n// Package foo.",
			kept: []string{"floating *note* is broken.\n"},
		},
		{
			name: "near miss is kept",
			src:  "// BUG(a): note *one* is broken.\n\n// Package foo: note one is broken.",
			kept: []string{"note *one* is broken.\n"},
		},
		{
			name: "mixed",
			src:  "// BUG(b): floating note.\n\n// Package foo.\n//\n// BUG(a): inline *note*\n// is broken.",
			kept: []string{"floating note.\n"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d, err := doc.NewDocumentableFromMemPkg(&std.MemPackage{
				Name: "foo", Path: "gno.land/r/demo/foo",
				Files: []*std.MemFile{{Name: "foo.gno", Body: tc.src + "\npackage foo\n\nfunc Hello() {}\n"}},
			}, true, "", "")
			require.NoError(t, err)
			jdoc, err := d.WriteJSONDocumentation(nil)
			require.NoError(t, err)
			require.NotEmpty(t, jdoc.Bugs)
			require.Equal(t, tc.kept, bugsNotInDoc(jdoc.Bugs, jdoc.PackageDoc),
				"PackageDoc %q, Bugs %q", jdoc.PackageDoc, jdoc.Bugs)
		})
	}
}

func TestBugsNotInDoc_BudgetOnPlainText(t *testing.T) {
	t.Parallel()
	// The budget is charged on the text searched: a 1 MiB doc of "\\*" escapes
	// is 512 KiB once unescaped, so four 128-byte notes fit and the fifth is
	// kept without a search, though its text is in the doc.
	note := strings.Repeat("*", 128)
	got := bugsNotInDoc([]string{note, note, note, note, note}, strings.Repeat(`\*`, 1<<19))
	require.Equal(t, []string{note}, got)
}

func TestPlainMarkdown(t *testing.T) {
	t.Parallel()
	tests := []struct{ md, want string }{
		{"", ""},
		{"a  b\n\nc\t d\n", "a b c d"},
		{`\*a\* \_b\_ \` + "`" + `c\` + "`" + ` \<d> e\\f`, "*a* _b_ `c` <d> e\\f"},
		{`\- item`, "- item"},
		{`1\. num`, "1. num"},
		{`\[x] y]`, "x y"},
		{"see [Hello](#Hello) now", "see Hello now"},
		{"[https://e.com/x\\_(y)](https://e.com/x_(y)) z", "https://e.com/x_(y) z"},
		{"[a](b) ](c)", "a (c)"},
		{"p\n\n\tcode \\* [x](y)\n", `p code \* x(y)`},
		{"[unterminated](url", "unterminated"},
	}
	for _, tc := range tests {
		require.Equal(t, tc.want, plainMarkdown(tc.md), "plainMarkdown(%q)", tc.md)
	}
	require.Equal(t, "a b x", plainNote(" a\n\tb [x]\n"))
}

func TestDeriveQuality(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		files  []string
		pkgDoc string
		want   PackageQuality
	}{
		{
			name:   "nothing",
			files:  []string{"main.gno"},
			pkgDoc: "",
			want:   PackageQuality{},
		},
		{
			name:   "full package",
			files:  []string{"main.gno", "main_test.gno", "README.md", "LICENSE"},
			pkgDoc: "Package foo does things.",
			want:   PackageQuality{HasReadme: true, HasTests: true, HasLicense: true, HasPkgDoc: true},
		},
		{
			name:   "filetest counts as tests",
			files:  []string{"foo_filetest.gno"},
			pkgDoc: "",
			want:   PackageQuality{HasTests: true},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := deriveQuality(tc.files, &doc.JSONDocumentation{PackageDoc: tc.pkgDoc})
			require.Equal(t, tc.want, got)
		})
	}
}

func TestExtractSynopsis(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in, want string
	}{
		{"", ""},
		{"single line no newline", "single line no newline"},
		{"first line\nsecond line", "first line"},
		{strings.Repeat("x", 130), strings.Repeat("x", 117) + "..."},
		{strings.Repeat("x", 120), strings.Repeat("x", 120)},
	}
	for _, tc := range tests {
		require.Equal(t, tc.want, extractSynopsis(tc.in))
	}
}

var (
	renderParams  = []*doc.JSONField{{Name: "path", Type: "string"}}
	renderResults = []*doc.JSONField{{Type: "string"}}
)

func TestBuildFileLinks(t *testing.T) {
	t.Parallel()
	link := func(f string) string { return "/r/demo/foo$source&file=" + f }
	jdoc := &doc.JSONDocumentation{
		Types: []*doc.JSONType{{Name: "Post", File: "foo.gno"}, {Name: "store", File: "foo.gno"}},
		Funcs: []*doc.JSONFunc{
			{Name: "Render", File: "render.gno", Params: renderParams, Results: renderResults},
			{Name: "AddPost", File: "foo.gno", Crossing: true},
			{Name: "Delete", File: "foo.gno", Crossing: true},
			{Name: "Title", Type: "Post", File: "foo.gno", Crossing: true}, // a method: neither a name nor an action
			{Name: "helper", File: "foo.gno", Crossing: true},              // unexported: neither
		},
		Values: []*doc.JSONValueDecl{
			{File: "foo.gno", Values: []*doc.JSONValue{{Name: "posts"}}},
			{File: "render.gno", Const: true, Values: []*doc.JSONValue{{Name: "Title"}}},
		},
	}
	files := []string{"foo.gno", "render.gno", "empty.gno", "foo_test.gno", "README.md", "LICENSE", "gnomod.toml"}
	got := buildFileLinks("/r/demo/foo", files, jdoc, true)
	require.Equal(t, []FileLink{
		{
			Name: "foo.gno", Link: link("foo.gno"), FileClass: FileClass{IsGno: true},
			Summary: "Post, AddPost() +1", Detail: "Post, AddPost(), Delete()", Actions: 2, State: true,
		},
		{
			Name: "render.gno", Link: link("render.gno"), FileClass: FileClass{IsGno: true},
			Summary: "Render(), Title", Render: true, // a const is no state
		},
		{
			Name: "empty.gno", Link: link("empty.gno"), FileClass: FileClass{IsGno: true},
			Summary: "no exports", Detail: "Nothing exported",
		},
		{Name: "foo_test.gno", Link: link("foo_test.gno"), FileClass: FileClass{IsGno: true, IsTest: true}},
		{Name: "README.md", Link: link("README.md"), FileClass: FileClass{IsReadme: true}, Summary: "Documentation"},
		{Name: "LICENSE", Link: link("LICENSE"), FileClass: FileClass{IsLicense: true}},
		{Name: "gnomod.toml", Link: link("gnomod.toml"), FileClass: FileClass{IsConfig: true, IsToml: true}, Summary: "Module path and Gno version"},
	}, got)

	// A pure package has no state and no rendered page, whatever it declares.
	pure := buildFileLinks("/p/demo/foo", []string{"foo.gno", "render.gno"}, jdoc, false)
	require.False(t, pure[0].State)
	require.False(t, pure[1].Render)

	// Without the doc, a row claims nothing about what the file declares.
	unknown := buildFileLinks("/r/demo/foo", []string{"foo.gno", "gnomod.toml"}, nil, true)
	require.Empty(t, unknown[0].Summary)
	require.Zero(t, unknown[0].Actions)
	require.Equal(t, "Module path and Gno version", unknown[1].Summary)
}

// A file of methods only is described by them, not as exporting nothing.
func TestBuildFileLinks_MethodsOnly(t *testing.T) {
	t.Parallel()
	jdoc := &doc.JSONDocumentation{
		Types: []*doc.JSONType{{Name: "Uint", File: "uint256.gno"}},
		Funcs: []*doc.JSONFunc{
			{Name: "Cmp", Type: "Uint", File: "cmp.gno"},
			{Name: "IsZero", Type: "Uint", File: "cmp.gno"},
			{Name: "Eq", Type: "Uint", File: "cmp.gno"},
			{Name: "lt", Type: "Uint", File: "cmp.gno"},      // unexported: not named
			{Name: "Add", Type: "Uint", File: "uint256.gno"}, // the file has a type: named by it
			{Name: "Get", Type: "inner", File: "inner.gno"},  // a method of an unexported type
		},
	}
	got := buildFileLinks("/p/demo/uint256", []string{"cmp.gno", "uint256.gno", "inner.gno"}, jdoc, false)
	require.Equal(t, "Uint.Cmp(), Uint.IsZero() +1", got[0].Summary)
	require.Equal(t, "Uint.Cmp(), Uint.IsZero(), Uint.Eq()", got[0].Detail)
	require.Equal(t, "Uint", got[1].Summary)
	require.Equal(t, "no exports", got[2].Summary)
}

// TestBuildFileLinks_CapsDetail pins the tooltip's bound: a file declaring
// hundreds of names spells out maxDetailNames of them and counts the rest.
func TestBuildFileLinks_CapsDetail(t *testing.T) {
	t.Parallel()
	jdoc := &doc.JSONDocumentation{}
	for i := range 30 {
		jdoc.Types = append(jdoc.Types, &doc.JSONType{Name: fmt.Sprintf("T%02d", i), File: "big.gno"})
	}
	got := buildFileLinks("/p/demo/big", []string{"big.gno"}, jdoc, false)[0]
	require.Equal(t, "T00, T01 +28", got.Summary)
	require.True(t, strings.HasSuffix(got.Detail, ", T11 and 18 more"), got.Detail)
}

func TestRenderShape(t *testing.T) {
	t.Parallel()
	str := func(name string) *doc.JSONField { return &doc.JSONField{Name: name, Type: "string"} }
	tests := []struct {
		name         string
		fn           doc.JSONFunc
		ok, crossing bool
	}{
		{"plain", doc.JSONFunc{Name: "Render", Params: renderParams, Results: renderResults}, true, false},
		{"crossing", doc.JSONFunc{Name: "Render", Params: []*doc.JSONField{{Name: "cur", Type: "realm"}, str("path")}, Results: renderResults}, true, true},
		{"method", doc.JSONFunc{Name: "Render", Type: "Page", Params: renderParams, Results: renderResults}, false, false},
		{"no path", doc.JSONFunc{Name: "Render", Results: renderResults}, false, false},
		{"no page", doc.JSONFunc{Name: "Render", Params: renderParams}, false, false},
		{"other name", doc.JSONFunc{Name: "Draw", Params: renderParams, Results: renderResults}, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ok, crossing := RenderShape(&tc.fn)
			require.Equal(t, tc.ok, ok)
			require.Equal(t, tc.crossing, crossing)
		})
	}
	require.False(t, DeclaresRender(nil))
	require.True(t, DeclaresRender(&doc.JSONDocumentation{Funcs: []*doc.JSONFunc{{Name: "Render", Params: renderParams, Results: renderResults}}}))
}

func TestChildPackages(t *testing.T) {
	t.Parallel()
	got := ChildPackages("/r/demo/foo", []string{
		"/r/demo/foo",
		"/r/demo/foo/bar",
		"/r/demo/foo/bar/baz",
		"/r/demo/foo/qux/",
		"/r/demo/foo/bar",
		"/r/demo/other",
	})
	require.Equal(t, []string{"/r/demo/foo/bar", "/r/demo/foo/qux"}, got)
}

func TestBuildOverviewTOC(t *testing.T) {
	t.Parallel()
	funcs := []FuncEntry{{Name: "Hello", AnchorID: "func-Hello"}}
	types := []TypeEntry{{Name: "Config", AnchorID: "type-Config", Methods: []FuncEntry{{Name: "Load", AnchorID: "method-Config-Load"}}}}
	values := []ValueGroup{{Kind: "const"}, {Kind: "var"}}
	graph := DepGraph{Imports: []ImportLink{{Path: "strings"}}}
	files := []FileLink{{Name: "foo.gno", Link: "/r/demo/foo$source&file=foo.gno"}}
	subpacks := []PackageCard{{Path: "/r/demo/foo/sub", Realm: true}}
	quality := PackageQuality{HasPkgDoc: true, HasReadme: true}

	toc := buildOverviewTOC(quality, true, funcs, types, values, graph, files, subpacks)
	got := make([]string, 0, len(toc))
	for _, item := range toc {
		got = append(got, item.Title)
	}
	require.Equal(t, []string{"Overview", "README", "Constants", "Variables", "Functions", "Types", "Dependencies", "Files", "Directories"}, got)

	// Files hang under their section and link straight into the source view.
	filesTOC := toc[7]
	require.Len(t, filesTOC.Items, 1)
	require.Equal(t, "foo.gno", filesTOC.Items[0].Title)
	require.Equal(t, "/r/demo/foo$source&file=foo.gno", filesTOC.Items[0].Anchor())
	require.Equal(t, "#files", filesTOC.Anchor(), "the section header still anchors on the page")

	// A README that never rendered must not get a table-of-contents entry.
	unrendered := buildOverviewTOC(quality, false, funcs, types, values, graph, files, subpacks)
	titles := make([]string, 0, len(unrendered))
	for _, item := range unrendered {
		titles = append(titles, item.Title)
	}
	require.NotContains(t, titles, "README")

	// Each symbol leaf carries its kind glyph; section/group lines stay bare.
	funcsTOC := toc[4]
	require.Empty(t, funcsTOC.Icon, "group header carries no glyph")
	require.Equal(t, "kind-func", funcsTOC.Items[0].Icon)
	typesTOC := toc[5]
	require.Equal(t, "kind-type", typesTOC.Items[0].Icon, "type with unset Kind falls back to generic box")
	require.Equal(t, "kind-func", typesTOC.Items[0].Items[0].Icon, "method")
}

func TestTypeKindIcon(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"struct":    "kind-struct",
		"interface": "kind-interface",
		"slice":     "kind-slice",
		"array":     "kind-slice",
		"map":       "kind-map",
		"pointer":   "kind-pointer",
		"func":      "kind-func",
		"ident":     "kind-type",
		"channel":   "kind-type",
		"":          "kind-type",
	}
	for kind, want := range cases {
		require.Equal(t, want, typeKindIcon(kind), "kind=%q", kind)
	}
}

func TestDeriveInfo_RealmVsPure(t *testing.T) {
	t.Parallel()
	u, err := weburlParseForTest("/r/demo/foo")
	require.NoError(t, err)
	info := deriveInfo(u, nil)
	require.Equal(t, "realm", info.PackageType)
	require.Equal(t, "demo", info.Namespace)

	u, err = weburlParseForTest("/p/demo/foo")
	require.NoError(t, err)
	info = deriveInfo(u, nil)
	require.Equal(t, "pure", info.PackageType)
}

func TestDeriveInfo_GnoVersionFromGnomod(t *testing.T) {
	t.Parallel()
	u, err := weburlParseForTest("/r/demo/foo")
	require.NoError(t, err)
	gnomod := []byte(`module = "gno.land/r/demo/foo"` + "\n" + `gno = "0.1"`)
	info := deriveInfo(u, gnomod)
	require.Equal(t, "0.1", info.GnoVersion)
}

func TestDeriveInfo_DraftPrivateFromGnomod(t *testing.T) {
	t.Parallel()
	u, err := weburlParseForTest("/r/demo/foo")
	require.NoError(t, err)
	mod := []byte("module = \"gno.land/r/demo/foo\"\ngno = \"0.9\"\ndraft = true\nprivate = true")
	info := deriveInfo(u, mod)
	require.True(t, info.Draft)
	require.True(t, info.Private)
	require.Equal(t, "0.9", info.GnoVersion)
}

func TestDeriveInfo_CreatorHeightFromGnomod(t *testing.T) {
	t.Parallel()
	u, err := weburlParseForTest("/r/demo/foo")
	require.NoError(t, err)
	mod := []byte("module = \"gno.land/r/demo/foo\"\ngno = \"0.9\"\n\n[addpkg]\ncreator = \"g1abc\"\nheight = 42")
	info := deriveInfo(u, mod)
	require.Equal(t, "g1abc", info.Creator)
	require.Equal(t, 42, info.Height)
}

func TestPackageTypeOf(t *testing.T) {
	t.Parallel()
	cases := []struct {
		path string
		want string
	}{
		{"/r/demo/foo", "realm"},
		{"/p/demo/foo", "pure"},
		{"/u/someone", ""}, // neither realm nor pure → empty
	}
	for _, tc := range cases {
		u, err := weburl.Parse(tc.path)
		require.NoError(t, err)
		require.Equal(t, tc.want, packageTypeOf(u))
	}
}

func TestClassifyFile(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		in   string
		want FileClass
	}{
		{"source", "foo.gno", FileClass{IsGno: true}},
		{"unit test", "foo_test.gno", FileClass{IsGno: true, IsTest: true}},
		{"filetest", "foo_filetest.gno", FileClass{IsGno: true, IsTest: true}},
		{"readme", "README.md", FileClass{IsReadme: true}},
		{"license", "LICENSE", FileClass{IsLicense: true}},
		{"license md", "LICENSE.md", FileClass{IsLicense: true}},
		{"config", "gnomod.toml", FileClass{IsConfig: true, IsToml: true}},
		{"toml", "other.toml", FileClass{IsToml: true}},
		{"plain", "notes.txt", FileClass{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, ClassifyFile(tc.in))
		})
	}
}

func TestBuildOverview_BoundsSymbols(t *testing.T) {
	t.Parallel()
	u, err := weburl.Parse("/r/demo/foo")
	require.NoError(t, err)

	funcs := make([]*doc.JSONFunc, maxOverviewSymbols+10)
	for i := range funcs {
		funcs[i] = &doc.JSONFunc{Name: "Hello"} // exported; top-level
	}

	data := BuildOverview(OverviewInput{
		URL:         u,
		DocRenderer: noopRenderer{},
		Domain:      "gno.land",
		Doc:         &doc.JSONDocumentation{Funcs: funcs},
	})

	require.Len(t, data.Funcs, maxOverviewSymbols)
	require.True(t, data.SymbolsTruncated)
}

// slowRenderer stands in for a symbol the renderer takes a whole per-call
// budget on.
type slowRenderer struct {
	noopRenderer
	calls int
}

func (r *slowRenderer) tick() {
	r.calls++
	time.Sleep(overviewRenderBudget / 4)
}

func (r *slowRenderer) RenderSource(w io.Writer, name string, src []byte) error {
	r.tick()
	return r.noopRenderer.RenderSource(w, name, src)
}

func (r *slowRenderer) RenderDocumentation(w io.Writer, src []byte) error {
	r.tick()
	return r.noopRenderer.RenderDocumentation(w, src)
}

func TestBuildOverview_RenderBudgetCoversThePage(t *testing.T) {
	t.Parallel()
	u, err := weburl.Parse("/r/demo/foo")
	require.NoError(t, err)

	const n = 20
	jdocs := map[string]*doc.JSONDocumentation{
		"func signatures": {}, "func docs": {}, "types": {}, "values": {},
	}
	for range n {
		jdocs["func signatures"].Funcs = append(jdocs["func signatures"].Funcs, &doc.JSONFunc{Name: "Hello", Signature: "func Hello()"})
		jdocs["func docs"].Funcs = append(jdocs["func docs"].Funcs, &doc.JSONFunc{Name: "Hello", Doc: "Hello greets."})
		jdocs["types"].Types = append(jdocs["types"].Types, &doc.JSONType{Name: "T", Type: "int"})
		jdocs["values"].Values = append(jdocs["values"].Values, &doc.JSONValueDecl{Signature: "var X int", Values: []*doc.JSONValue{{Name: "X"}}})
	}

	for name, jdoc := range jdocs {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := &slowRenderer{}
			start := time.Now()
			data := BuildOverview(OverviewInput{
				URL:         u,
				DocRenderer: r,
				Domain:      "gno.land",
				Doc:         jdoc,
			})
			// The template renders each symbol as it writes it.
			require.NoError(t, OverviewView(data).Render(io.Discard))

			require.Less(t, time.Since(start), 2*overviewRenderBudget)
			require.Less(t, r.calls, n, "symbols past the budget must not reach the renderer")
		})
	}
}

// deadlineRenderer records the deadline RenderSourceBefore receives.
type deadlineRenderer struct {
	noopRenderer
	got time.Time
}

func (r *deadlineRenderer) RenderSourceBefore(w io.Writer, name string, src []byte, deadline time.Time) error {
	r.got = deadline
	return r.noopRenderer.RenderSource(w, name, src)
}

// The call running when the page's budget passes stops with it, rather than
// lexing for the renderer's own limit.
func TestBudgetedRenderer_HandsItsDeadlineToRenderSource(t *testing.T) {
	t.Parallel()
	r := &deadlineRenderer{}
	deadline := time.Now().Add(time.Hour)
	require.NoError(t, budgetedRenderer{r, deadline}.RenderSource(io.Discard, "sig.gno", []byte("func F()")))
	require.Equal(t, deadline, r.got)
}

// Methods count against the cap across types, the first types keeping theirs.
func TestBuildOverview_BoundsMethodsAcrossTypes(t *testing.T) {
	t.Parallel()
	u, err := weburl.Parse("/r/demo/foo")
	require.NoError(t, err)

	build := func(perType ...int) OverviewData {
		var jdoc doc.JSONDocumentation
		for i, n := range perType {
			name := fmt.Sprintf("T%d", i)
			jdoc.Types = append(jdoc.Types, &doc.JSONType{Name: name, Kind: "struct"})
			for j := range n {
				jdoc.Funcs = append(jdoc.Funcs, &doc.JSONFunc{Name: fmt.Sprintf("M%d", j), Type: name})
			}
		}
		return BuildOverview(OverviewInput{URL: u, DocRenderer: noopRenderer{}, Domain: "gno.land", Doc: &jdoc})
	}

	data := build(maxOverviewSymbols-100, 200)
	require.Len(t, data.Types, 2)
	require.Len(t, data.Types[0].Methods, maxOverviewSymbols-100)
	require.Len(t, data.Types[1].Methods, 100)
	require.True(t, data.SymbolsTruncated)

	data = build(maxOverviewSymbols-100, 100)
	require.Len(t, data.Types[1].Methods, 100)
	require.False(t, data.SymbolsTruncated)

	// A cut on the first type still shows the notice when a later one has none.
	data = build(maxOverviewSymbols+100, 0)
	require.Len(t, data.Types[0].Methods, maxOverviewSymbols)
	require.True(t, data.SymbolsTruncated)
}
