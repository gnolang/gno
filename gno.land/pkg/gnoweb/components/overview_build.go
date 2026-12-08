package components

import (
	"errors"
	"go/token"
	"io"
	"path"
	"strings"
	"time"

	"github.com/gnolang/gno/gno.land/pkg/gnoweb/weburl"
	"github.com/gnolang/gno/gnovm/pkg/doc"
	"github.com/gnolang/gno/gnovm/pkg/gnomod"
)

// bugsNotInDoc returns the BUG notes not already visible in the rendered package
// doc. go/doc leaves a note's body in Doc when the note lives inside the package
// comment, so without this the same text would render both inline and in the
// dedicated Bugs section. Floating BUG notes (absent from PackageDoc) are kept.
//
// PackageDoc is Markdown while each note is raw comment text, so both are
// first reduced to the text a reader sees (see plainMarkdown and plainNote).
func bugsNotInDoc(bugs []string, packageDoc string) []string {
	if len(bugs) == 0 {
		return nil
	}
	plainDoc := plainMarkdown(packageDoc)
	var out []string
	scanned := 0
	for _, b := range bugs {
		note := plainNote(b)
		// A search can compare the whole note at each byte of the doc: Go's
		// Rabin-Karp fallback hashes with a fixed prime, so a note can match
		// the hash of every window. A shorter note costs an IndexByte call
		// every few bytes of the doc instead, so it is charged as 64 bytes. A
		// note longer than the doc returns at once. A note past what is left
		// of the budget is kept unchecked, shown twice at worst, and charges
		// nothing.
		cost := 0
		if len(note) <= len(plainDoc) {
			cost = len(plainDoc) * max(len(note), 64)
		}
		if scanned+cost <= maxBugScanBytes {
			scanned += cost
			if strings.Contains(plainDoc, note) {
				continue
			}
		}
		out = append(out, b)
	}
	return out
}

// plainMarkdown reduces Markdown written by go/doc/comment's printer, which
// qdoc uses for PackageDoc, to the form plainNote gives a raw note: escapes
// undone, links reduced to their text, brackets dropped and every run of white
// space made one space. That printer turns a paragraph's line breaks into
// spaces, escapes every literal backslash, and writes code blocks as lines
// starting with a tab, unescaped, so outside those lines a backslash always
// escapes the byte after it. It runs in one pass over the doc.
func plainMarkdown(md string) string {
	var b strings.Builder
	b.Grow(len(md))
	space, code, links := false, false, 0
	for i := 0; i < len(md); i++ {
		c := md[i]
		if i == 0 || md[i-1] == '\n' {
			code = c == '\t'
		}
		switch {
		case isDocSpace(c):
			space = true
			continue
		case code:
		case c == '\\' && i+1 < len(md):
			i++
			c = md[i]
		case c == '[':
			links++
		case c == ']' && links > 0 && i+1 < len(md) && md[i+1] == '(':
			// Skip the link's "(url)": the reader sees only its text.
			links--
			depth := 0
			for i++; i < len(md) && md[i] != '\n'; i++ {
				if md[i] == '(' {
					depth++
				} else if md[i] == ')' {
					if depth--; depth == 0 {
						break
					}
				}
			}
		}
		if c == '[' || c == ']' {
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteByte(c)
	}
	return b.String()
}

// plainNote reduces a raw BUG note to the form plainMarkdown gives the package
// doc: brackets dropped, since a doc link such as [Foo] renders as its text
// alone, and every run of white space made one space.
func plainNote(note string) string {
	var b strings.Builder
	b.Grow(len(note))
	space := false
	for i := 0; i < len(note); i++ {
		c := note[i]
		switch {
		case isDocSpace(c):
			space = true
			continue
		case c == '[' || c == ']':
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteByte(c)
	}
	return b.String()
}

func isDocSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

// maxBugScanBytes bounds the work bugsNotInDoc does in all, counted in byte
// comparisons: each note searches the whole doc, a cost growing with the square
// of a package.
const maxBugScanBytes = 256 << 20 // 256 MiB

// computeStats derives numeric counters from the file list and qdoc payload.
func computeStats(files []string, jdoc *doc.JSONDocumentation, imports []ImportLink) PackageStats {
	s := PackageStats{
		FileCount:   len(files),
		ImportCount: len(imports),
	}
	for _, f := range files {
		c := ClassifyFile(f)
		switch {
		case c.IsTest:
			s.TestCount++
			s.GnoFileCount++
		case c.IsGno:
			s.GnoFileCount++
		}
	}
	if jdoc == nil {
		return s
	}
	for _, fn := range jdoc.Funcs {
		s.FuncCount++
		if fn.Type == "" && token.IsExported(fn.Name) {
			s.ExportedFunc++
		}
		if fn.Crossing {
			s.CrossingCount++
		}
	}
	// Types/consts/vars count only exported declarations, matching the render
	// path (buildSymbols/buildValues drop unexported), so the sidebar totals
	// agree with the sections actually shown on the page.
	for _, t := range jdoc.Types {
		if token.IsExported(t.Name) {
			s.TypeCount++
		}
	}
	for _, v := range jdoc.Values {
		if !isExportedValueDecl(v) {
			continue
		}
		if v.Const {
			s.ConstCount++
		} else {
			s.VarCount++
		}
	}
	return s
}

// deriveQuality flags presence indicators used by the quality UI section.
func deriveQuality(files []string, jdoc *doc.JSONDocumentation) PackageQuality {
	var q PackageQuality
	for _, f := range files {
		c := ClassifyFile(f)
		if c.IsReadme {
			q.HasReadme = true
		}
		if c.IsLicense {
			q.HasLicense = true
		}
		if c.IsTest {
			q.HasTests = true
		}
	}
	if jdoc != nil && strings.TrimSpace(jdoc.PackageDoc) != "" {
		q.HasPkgDoc = true
	}
	return q
}

// extractSynopsis returns the first line of packageDoc, capped at 120 runes.
func extractSynopsis(packageDoc string) string {
	trimmed := strings.TrimSpace(packageDoc)
	if trimmed == "" {
		return ""
	}
	first := strings.SplitN(trimmed, "\n", 2)[0]
	runes := []rune(first)
	if len(runes) > 120 {
		return string(runes[:117]) + "..."
	}
	return first
}

// ChildPackages keeps the paths one level below self, without self, each once
// and in the order given. Paths are domain-relative (e.g. "/r/demo/foo/bar").
func ChildPackages(self string, paths []string) []string {
	out := make([]string, 0)
	seen := map[string]bool{self: true}
	selfPrefix := self + "/"
	for _, p := range paths {
		p = strings.TrimSuffix(p, "/")
		if seen[p] {
			continue
		}
		seen[p] = true
		rel := strings.TrimPrefix(p, selfPrefix)
		if rel == p || rel == "" || strings.Contains(rel, "/") {
			continue
		}
		out = append(out, p)
	}
	return out
}

// buildOverviewTOC builds the hierarchical table-of-contents items used by the sidebar.
// hasReadmeSection tells whether the README section was actually rendered. The
// file being listed is not enough: its fetch may have failed, and the #readme
// entry must not point at a section the template never emitted.
func buildOverviewTOC(quality PackageQuality, hasReadmeSection bool, funcs []FuncEntry, types []TypeEntry, values []ValueGroup, graph DepGraph, files []FileLink, subpacks []PackageCard) []*TocItem {
	var toc []*TocItem
	if quality.HasPkgDoc {
		toc = append(toc, &TocItem{Title: "Overview", ID: "overview"})
	}
	if hasReadmeSection {
		toc = append(toc, &TocItem{Title: "README", ID: "readme"})
	}
	hasConst, hasVar := false, false
	for _, v := range values {
		if v.Kind == "const" {
			hasConst = true
		}
		if v.Kind == "var" {
			hasVar = true
		}
	}
	if hasConst {
		toc = append(toc, &TocItem{Title: "Constants", ID: "constants"})
	}
	if hasVar {
		toc = append(toc, &TocItem{Title: "Variables", ID: "variables"})
	}
	if len(funcs) > 0 {
		item := &TocItem{Title: "Functions", ID: "functions"}
		for _, fn := range funcs {
			item.Items = append(item.Items, &TocItem{Title: fn.Name, ID: fn.AnchorID, Icon: "kind-func"})
		}
		toc = append(toc, item)
	}
	if len(types) > 0 {
		item := &TocItem{Title: "Types", ID: "types"}
		for _, t := range types {
			ti := &TocItem{Title: t.Name, ID: t.AnchorID, Icon: typeKindIcon(t.Kind)}
			for _, m := range t.Methods {
				ti.Items = append(ti.Items, &TocItem{Title: m.Name, ID: m.AnchorID, Icon: "kind-func"})
			}
			item.Items = append(item.Items, ti)
		}
		toc = append(toc, item)
	}
	if graph.Shown() {
		toc = append(toc, &TocItem{Title: "Dependencies", ID: "imports"})
	}
	// The file entries link straight into the source view, so a reader reaches a
	// file from the sidebar instead of scrolling down to the Files section.
	filesItem := &TocItem{Title: "Files", ID: "files"}
	for _, f := range files {
		filesItem.Items = append(filesItem.Items, &TocItem{Title: f.Name, Link: f.Link, Icon: "file"})
	}
	toc = append(toc, filesItem)
	if len(subpacks) > 0 {
		toc = append(toc, &TocItem{Title: "Directories", ID: "subpackages"})
	}
	return toc
}

// typeKindIcon maps a doc type Kind (struct, interface, map, func, ...) to a
// kind-glyph sprite id. Unknown or empty kinds fall back to the generic type box.
func typeKindIcon(kind string) string {
	switch kind {
	case "struct":
		return "kind-struct"
	case "interface":
		return "kind-interface"
	case "slice", "array":
		return "kind-slice"
	case "map":
		return "kind-map"
	case "pointer":
		return "kind-pointer"
	case "func":
		return "kind-func"
	default:
		return "kind-type"
	}
}

// deriveInfo builds the sidebar metadata for a package.
func deriveInfo(gnourl *weburl.GnoURL, gnomodData []byte) PackageInfo {
	info := PackageInfo{
		Namespace:   gnourl.Namespace(),
		PackagePath: gnourl.Path,
		PackageType: packageTypeOf(gnourl),
	}
	if len(gnomodData) > 0 {
		if mod, err := gnomod.ParseBytes("gnomod.toml", gnomodData); err == nil {
			info.GnoVersion = mod.Gno
			info.Draft = mod.Draft
			info.Private = mod.Private
			info.Creator = mod.AddPkg.Creator
			info.Height = mod.AddPkg.Height
		}
	}
	return info
}

func packageTypeOf(gnourl *weburl.GnoURL) string {
	switch {
	case gnourl.IsRealm():
		return "realm"
	case gnourl.IsPure():
		return "pure"
	}
	return ""
}

// maxOverviewSymbols caps how many top-level funcs, types, value groups, or
// methods across all types the overview renders. SymbolsTruncated is set when
// the cap is hit so the template can signal truncation to the reader.
const maxOverviewSymbols = 500

// overviewRenderBudget bounds the time one overview page spends rendering
// symbol signatures and doc strings, checked before each call, so the page
// runs at most one call past it, and that call's RenderSource stops at it too
// when the renderer takes a deadline. RenderSource budgets each call on its
// own, and go/doc copies a promoted method's doc onto every embedding type, so
// a small package would otherwise cost one budget per symbol. The package doc,
// one call per page, is never refused, but it renders after the deadline is
// taken, so its time comes out of the symbols' budget.
const overviewRenderBudget = time.Second

var errOverviewRenderBudget = errors.New("overview render budget spent")

// budgetedRenderer refuses every call once the page's deadline has passed, so
// renderSignature and renderDocString serve the remaining symbols as escaped
// plain text.
type budgetedRenderer struct {
	DocRenderer
	deadline time.Time
}

func (r budgetedRenderer) spent() bool { return time.Now().After(r.deadline) }

// deadlineSourceRenderer is a DocRenderer whose RenderSource can stop at a
// deadline earlier than its own.
type deadlineSourceRenderer interface {
	RenderSourceBefore(w io.Writer, name string, src []byte, deadline time.Time) error
}

func (r budgetedRenderer) RenderSource(w io.Writer, name string, src []byte) error {
	if r.spent() {
		return errOverviewRenderBudget
	}
	if d, ok := r.DocRenderer.(deadlineSourceRenderer); ok {
		return d.RenderSourceBefore(w, name, src, r.deadline)
	}
	return r.DocRenderer.RenderSource(w, name, src)
}

func (r budgetedRenderer) RenderDocumentation(w io.Writer, src []byte) error {
	if r.spent() {
		return errOverviewRenderBudget
	}
	return r.DocRenderer.RenderDocumentation(w, src)
}

// capSymbols truncates s to at most limit items, reporting whether it was truncated.
func capSymbols[S ~[]E, E any](s S, limit int) (S, bool) {
	if len(s) > limit {
		return s[:limit], true
	}
	return s, false
}

// capMethods keeps at most limit methods across types, in order, reporting
// whether any was dropped.
func capMethods(types []TypeEntry, limit int) bool {
	truncated := false
	for i := range types {
		var cut bool
		types[i].Methods, cut = capSymbols(types[i].Methods, limit)
		truncated = truncated || cut
		limit -= len(types[i].Methods)
	}
	return truncated
}

// BuildOverview is pure: given fetched inputs, it returns the OverviewData,
// whose symbols render when the template writes them.
func BuildOverview(in OverviewInput) OverviewData {
	info := deriveInfo(in.URL, in.Sources["gnomod.toml"])
	info.License = deriveLicense(in.Files, func(name string) ([]byte, bool) {
		v, ok := in.Sources[name]
		return v, ok
	})
	quality := deriveQuality(in.Files, in.Doc)
	var importPaths []string
	if in.Doc != nil {
		importPaths = in.Doc.Imports
	}
	imports := ImportLinks(importPaths, in.Domain)
	render := budgetedRenderer{in.DocRenderer, time.Now().Add(overviewRenderBudget)}
	funcs, types := buildSymbols(in.Doc, render, in.URL.Path)
	values := buildValues(in.Doc, render, in.URL.Path)
	funcs, fTrunc := capSymbols(funcs, maxOverviewSymbols)
	types, tTrunc := capSymbols(types, maxOverviewSymbols)
	values, vTrunc := capSymbols(values, maxOverviewSymbols)
	mTrunc := capMethods(types, maxOverviewSymbols)
	symbolsTruncated := fTrunc || tTrunc || vTrunc || mTrunc

	// Split value groups by kind so the template renders pre-shaped data
	// (Constants/Variables sections + filter-tab counts) without filtering.
	var consts, vars []ValueGroup
	for _, v := range values {
		if v.Kind == "const" {
			consts = append(consts, v)
		} else {
			vars = append(vars, v)
		}
	}

	stats := computeStats(in.Files, in.Doc, imports)
	listed, _ := listedFiles(in.Files, codeFirst)
	files := buildFileLinks(in.URL.Path, listed, in.Doc, in.URL.IsRealm())
	graph := DepGraph{Name: in.URL.Path, Imports: imports, LookupURL: in.DepsURL}
	toc := buildOverviewTOC(quality, in.Readme != nil, funcs, types, values, graph, files, in.Subpackages)

	pkgDocSynopsis := ""
	var pkgDocComp Component
	if in.Doc != nil {
		pkgDocSynopsis = extractSynopsis(in.Doc.PackageDoc)
		pkgDocComp = renderNow(renderDocString(in.Doc.PackageDoc, in.DocRenderer))
	}

	var bugs []string
	if in.Doc != nil {
		bugs = bugsNotInDoc(in.Doc.Bugs, in.Doc.PackageDoc)
	}

	return OverviewData{
		PkgPath:          in.URL.Path,
		Title:            path.Base(in.URL.Path),
		Synopsis:         pkgDocSynopsis,
		PackageDoc:       pkgDocComp,
		Readme:           in.Readme,
		Info:             info,
		Stats:            stats,
		Quality:          quality,
		Funcs:            funcs,
		Types:            types,
		Consts:           consts,
		Vars:             vars,
		Graph:            graph,
		Files:            files,
		Subpackages:      in.Subpackages,
		Bugs:             bugs,
		SymbolsTruncated: symbolsTruncated,
		DocUnavailable:   in.Doc == nil,
		ComponentTOC:     NewTemplateComponent("ui/toc_realm", &RealmTOCData{Items: toc}),
	}
}
