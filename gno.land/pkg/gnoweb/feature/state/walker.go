package state

import (
	"encoding/hex"
	"fmt"
	"html/template"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gnolang/gno/gno.land/pkg/sdk/vm/utils"
	gno "github.com/gnolang/gno/gnovm/pkg/gnolang"
	"github.com/gnolang/gno/tm2/pkg/amino"
)

// Kind constants enumerate the shapes the walker emits. Kept as untyped
// strings so html/template's `eq` comparator works against `.Kind`.
const (
	KindPrimitive = "primitive"
	KindStruct    = "struct"
	KindArray     = "array"
	KindSlice     = "slice"
	KindMap       = "map"
	KindPointer   = "pointer"
	KindRef       = "ref"
	KindFunc      = "func"
	KindClosure   = "closure"
	KindType      = "type"
	KindInterface = "interface"
	KindPackage   = "package"
	KindNil       = "nil"
	KindCycle     = "cycle"
	KindTruncated = "truncated"
)

// Node render-shape constants. Shape() classifies a node into exactly
// one of these so the pretty-card and tree renderers agree on the
// branch/ref/leaf distinction instead of each recomputing it.
const (
	ShapeLeaf   = "leaf"
	ShapeBranch = "branch"
	ShapeRef    = "ref"
)

// StateNode is the UI-friendly decoded representation of a gno value.
// Built by the walker from raw Amino JSON; enriched post-walk with Href,
// SourceHTML, Doc, and Anchor by the orchestrator and sidebar builders.
type StateNode struct {
	Name       string
	Type       string
	Kind       string
	Value      string
	Expandable bool
	Children   []StateNode
	ObjectID   string
	TypeID     string
	Length     *int
	// PointerIndex is set for a pointer whose Base is the stored object ObjectID:
	// the Index of the struct field, array element or block value pointed to,
	// or 0 for a heap item (the common case, e.g. var x = &T{}). It is set even
	// then, since the Base kind is unknown until ObjectID is fetched.
	PointerIndex *int
	// Preview is a one-line summary of Children, rendered in
	// collapsed/ref rows. Re-computed after lazy ref fetches.
	Preview string
	Source  *SourceLocation
	// SourceHTML carries chroma-highlighted code; template.HTML so
	// html/template trusts it as already-safe markup.
	SourceHTML template.HTML
	// Href / OwnerHref are typed template.URL so html/template trusts them.
	Href      template.URL
	OwnerHref template.URL
	// Anchor is the row id stamped by Build{Package,Object}Sidebar for #
	// fragment linking from the TOC.
	Anchor string
	// ObjectInfo metadata captured by the walker from qobject_json/qpkg_json.
	Hash           string
	OwnerID        string
	ModTime        string
	RefCount       string
	LastObjectSize string
	// Doc is the plain-text source comment attached post-walk from the
	// package's JSON doc index, matched by Name. Rendered text-escaped
	// by the template — no Markdown processing.
	Doc string
	// unreadable marks a nonzero value of a declared type whose RefType does
	// not say how to read its N: Value shows <zero> for it all the same.
	unreadable bool
}

// Shape is the single source of truth for a node's render-shape, read by
// both the pretty-card and tree templates. branch = children already
// loaded; ref = expandable stored object fetched lazily on open; leaf =
// everything else.
func (n StateNode) Shape() string {
	switch {
	case len(n.Children) > 0:
		return ShapeBranch
	case n.ObjectID != "" && n.Expandable:
		return ShapeRef
	default:
		return ShapeLeaf
	}
}

// StateObjectInfoView mirrors a stored object's ObjectInfo, formatted for
// display in the sidebar. The orchestrator extracts this from the queried
// object's outermost Value (qobject_json response).
type StateObjectInfoView struct {
	Hash, OwnerID, ModTime, RefCount, LastObjectSize string
	IsEscaped                                        bool
}

// DecodedObject is what handlers receive when calling DecodeObjectFull —
// the children to render plus the metadata to surface in the sidebar.
type DecodedObject struct {
	Nodes []StateNode
	Info  StateObjectInfoView
}

// SourceLocation pinpoints a span in a source file.
type SourceLocation struct {
	// PkgPath is the URL path of the file's package, such as /p/zz/lib,
	// which may not be the page's path. Empty if unknown.
	PkgPath   string
	File      string
	StartLine int
	EndLine   int
}

// ---- Public entry points ----

// decoder turns values into StateNodes, quoting each string up to strLimit
// bytes.
type decoder struct{ strLimit int }

// explorerDecoder decodes the state explorer's pages and fragments.
var explorerDecoder = decoder{strLimit: stringTruncateLimit}

// decodeValueChildrenTyped is decodeValueChildren plus an outer Type
// used to resolve struct field names; originalTid is forwarded into
// nested ref nodes so subsequent fetch rounds still resolve names. cfg
// bounds recursion depth identically to the untyped path.
func (d decoder) decodeValueChildrenTyped(v gno.Value, t gno.Type, originalTid string, cfg RenderConfig) []StateNode {
	startDepth := startDepthFor(cfg)
	childCap := clampRenderConfig(cfg).MaxChildrenPerNode

	// HeapItemValue: the type describes the inner TypedValue. Synthesize
	// {T: t, V: hiv.Value.V, N: hiv.Value.N} so decodeStruct sees the
	// resolved StructType when it walks fields.
	if hiv, ok := v.(*gno.HeapItemValue); ok {
		if _, ok := gno.BaseOf(t).(*gno.InterfaceType); ok {
			// Keep the concrete type hiv.Value.T, not the interface t.
			return d.decodeValueChildren(cfg, v)
		}
		node := d.decodeTypedValueAt(startDepth, "value", gno.TypedValue{
			T: t, V: hiv.Value.V, N: hiv.Value.N,
		})
		// Ref node without a TypeID (anonymous StructType): forward the
		// original tid so the next preview round still resolves names.
		if node.ObjectID != "" && node.TypeID == "" && originalTid != "" {
			node.TypeID = originalTid
		}
		if len(node.Children) > 0 {
			return node.Children
		}
		return []StateNode{node}
	}

	// Direct StructValue under a known StructType: label fields directly.
	if sv, ok := v.(*gno.StructValue); ok {
		bt := gno.BaseOf(t)
		if st, ok := bt.(*gno.StructType); ok {
			total := len(sv.Fields)
			shown := min(total, childCap)
			children := make([]StateNode, shown, shown+1)
			for i := range shown {
				name := strconv.Itoa(i)
				if i < len(st.Fields) && st.Fields[i].Name != "" {
					name = string(st.Fields[i].Name)
				}
				children[i] = d.decodeTypedValueAt(startDepth, name, sv.Fields[i])
			}
			if total > shown {
				children = append(children, truncatedChildrenNode(total-shown))
			}
			return children
		}
	}

	return d.decodeValueChildren(cfg, v)
}

// ---- Core walker ----

// Walker bounds — defenses against pathological / hostile values.
// maxDecodeDepth stops stack-overflow recursion; maxChildrenPerNode
// bounds DOM size for giant collections (surplus collapses to one
// truncated sentinel).
const (
	maxDecodeDepth     = 256
	maxChildrenPerNode = 500
)

// maxTopLevelDecls caps the number of top-level declarations rendered
// per page. Unlike maxChildrenPerNode (which truncates inner collections
// with a sentinel), the surplus here is exposed via pagination so large
// realms stay fully explorable.
const maxTopLevelDecls = 500

// maxSidebarTOC caps the full-sidebar TOC entry count. Above this, the
// rendered list shows the cap and a "+N more — paginate to see them"
// truncation hint, keeping DOM size bounded for pathological realms
// while every on-page decl still gets an in-page anchor target. 1000
// is already well past the comfort threshold for a single-page TOC —
// realms above this only stay usable via the paginated decl list.
const maxSidebarTOC = 1000

// peekTopLevelKind returns the kind+type a full decodeTypedValueAt would
// assign to a top-level decl, without walking the value's children. Used
// by the full sidebar TOC to icon every entry regardless of whether the
// per-page window decoded it.
func peekTopLevelKind(tv gno.TypedValue) (kind, typeLabel string) {
	if tv.T == nil {
		return KindNil, "<nil>"
	}
	bt := gno.BaseOf(tv.T)
	if _, isFunc := bt.(*gno.FuncType); isFunc {
		if _, ok := tv.V.(gno.RefValue); ok {
			return KindFunc, funcSignature(tv.T)
		}
	}
	if rv, ok := tv.V.(gno.RefValue); ok && rv.PkgPath != "" {
		return KindPackage, typeName(tv.T)
	}
	return typeKind(tv.T), typeName(tv.T)
}

// tooDeepNode is the sentinel emitted when a subtree exceeds maxDecodeDepth.
func tooDeepNode(name string) StateNode {
	return StateNode{Name: name, Type: "(too deep)", Kind: KindTruncated, Value: "…"}
}

// truncatedChildrenNode summarises entries dropped past maxChildrenPerNode.
func truncatedChildrenNode(remaining int) StateNode {
	return StateNode{
		Name: "…", Kind: KindTruncated,
		Value: fmt.Sprintf("(%d more entries omitted)", remaining),
	}
}

func (d decoder) decodeTypedValue(name string, tv gno.TypedValue) StateNode {
	return d.decodeTypedValueAt(0, name, tv)
}

func (d decoder) decodeTypedValueAt(depth int, name string, tv gno.TypedValue) StateNode {
	if depth >= maxDecodeDepth {
		// At the depth bound, a stored RefValue still becomes an
		// expandable ref node — the user drills further via a fresh,
		// rate-limited frag=node GET. Only inline values with no OID
		// to fetch fall back to the dead "(too deep)" sentinel.
		if rv, ok := tv.V.(gno.RefValue); ok && rv.PkgPath == "" && !rv.ObjectID.IsZero() {
			t := "(stored)"
			if tv.T != nil {
				t = typeName(tv.T)
			}
			return StateNode{
				Name: name, Type: t, Kind: KindRef,
				Expandable: true, ObjectID: rv.ObjectID.String(), TypeID: utils.ResolveTypeID(tv.T),
			}
		}
		return tooDeepNode(name)
	}
	if tv.T == nil {
		return StateNode{Name: name, Type: "<nil>", Kind: KindNil, Value: "nil"}
	}

	tName := typeName(tv.T)
	kind := typeKind(tv.T)
	bt := gno.BaseOf(tv.T)
	typeID := utils.ResolveTypeID(tv.T)

	// FuncType stored as RefValue → expandable to fetch source on detail page.
	if _, isFunc := bt.(*gno.FuncType); isFunc {
		if rv, ok := tv.V.(gno.RefValue); ok {
			return StateNode{
				Name: name, Type: funcSignature(tv.T), Kind: KindFunc,
				Expandable: true, ObjectID: rv.ObjectID.String(),
			}
		}
	}

	// RefValue: persisted object reference.
	if rv, ok := tv.V.(gno.RefValue); ok {
		if rv.PkgPath != "" {
			return StateNode{Name: name, Type: tName, Kind: KindPackage, Value: rv.PkgPath}
		}
		return StateNode{
			Name: name, Type: tName, Kind: kind,
			Expandable: true, ObjectID: rv.ObjectID.String(), TypeID: typeID,
		}
	}

	// ExportRefValue: cycle-breaking marker. Kind is preserved from the type
	// (pointer, ref, …) — the value carries the cycle marker for styling.
	if erv, ok := tv.V.(gno.ExportRefValue); ok {
		return StateNode{
			Name: name, Type: tName, Kind: kind,
			Value: fmt.Sprintf("<cycle %s>", erv.ObjectID),
		}
	}

	// HeapItemValue: transparent unwrap. Consumes a depth slot so a
	// pathological chain of nested wrappers cannot recurse past the bound.
	if hiv, ok := tv.V.(*gno.HeapItemValue); ok {
		return d.decodeTypedValueAt(depth+1, name, hiv.Value)
	}

	// TypeValue: type definition shown as a value.
	if tv2, ok := tv.V.(gno.TypeValue); ok {
		return StateNode{Name: name, Type: "type", Kind: KindType, Value: typeName(tv2.Type)}
	}

	// Primitives.
	if pt, ok := bt.(gno.PrimitiveType); ok {
		return d.decodePrimitive(name, tName, pt, tv)
	}

	// A declared string type, address among them, comes as a RefType.
	if sv, ok := tv.V.(gno.StringValue); ok {
		return StateNode{Name: name, Type: tName, Kind: KindPrimitive, Value: quoteString(string(sv), d.strLimit)}
	}

	// Struct (inline).
	if sv, ok := tv.V.(*gno.StructValue); ok {
		return d.decodeStruct(depth, name, tName, typeID, bt, sv)
	}

	// Array (inline).
	if av, ok := tv.V.(*gno.ArrayValue); ok {
		return d.decodeArray(depth, name, tName, av)
	}

	// Slice (inline or ref-based).
	if sv, ok := tv.V.(*gno.SliceValue); ok {
		return d.decodeSlice(depth, name, tName, sv)
	}

	// Map (inline).
	if mv, ok := tv.V.(*gno.MapValue); ok {
		return d.decodeMap(depth, name, tName, mv)
	}

	// Pointer (inline or to ref).
	if pv, ok := tv.V.(gno.PointerValue); ok {
		return d.decodePointer(depth, name, tName, typeID, pv)
	}

	// Func / Closure inline.
	if fv, ok := tv.V.(*gno.FuncValue); ok {
		return d.decodeFuncInline(depth, name, fv)
	}

	// Zero value (type but no value).
	if tv.V == nil {
		value := "<zero>"
		switch kind {
		case KindPointer, KindSlice, KindMap, KindFunc:
			value = "nil"
		}
		_, declared := tv.T.(gno.RefType)
		return StateNode{Name: name, Type: tName, Kind: kind, Value: value, unreadable: declared && tv.N != [8]byte{}}
	}

	// Fallback.
	return StateNode{Name: name, Type: tName, Kind: kind, Value: fmt.Sprintf("<%T>", tv.V)}
}

// decodeValueChildren turns a queried Object's Value into the children
// to display. Collection-shaped values yield one StateNode per element;
// scalar shapes yield a single representative node so the page is never
// empty. cfg bounds both recursion depth and visible child count — it is
// the single decoder shared by the full-page and fragment paths.
func (d decoder) decodeValueChildren(cfg RenderConfig, v gno.Value) []StateNode {
	cfg = clampRenderConfig(cfg)
	startDepth := startDepthFor(cfg)
	childCap := cfg.MaxChildrenPerNode

	switch cv := v.(type) {
	case nil:
		return nil

	// ---- Collection-shaped: render fields/elements as direct children ----

	case *gno.StructValue:
		total := len(cv.Fields)
		shown := min(total, childCap)
		nodes := make([]StateNode, shown, shown+1)
		for i := range shown {
			nodes[i] = d.decodeTypedValueAt(startDepth, strconv.Itoa(i), cv.Fields[i])
		}
		if total > shown {
			nodes = append(nodes, truncatedChildrenNode(total-shown))
		}
		return nodes
	case *gno.ArrayValue:
		if cv.Data != nil {
			return []StateNode{{
				Name: "data", Type: "[]byte", Kind: KindPrimitive,
				Value: hexBytes(cv.Data),
			}}
		}
		total := len(cv.List)
		shown := min(total, childCap)
		nodes := make([]StateNode, shown, shown+1)
		for i := range shown {
			nodes[i] = d.decodeTypedValueAt(startDepth, strconv.Itoa(i), cv.List[i])
		}
		if total > shown {
			nodes = append(nodes, truncatedChildrenNode(total-shown))
		}
		return nodes
	case *gno.SliceValue:
		// Slices live in their backing array; if the array is inline, expose
		// the visible window as elements. If the array is itself a stored
		// ref, expose a single ref node so the user can navigate.
		if av, ok := cv.Base.(*gno.ArrayValue); ok && av.Data == nil {
			offset, end := utils.ClampSliceWindow(cv.Offset, cv.Length, len(av.List))
			window := av.List[offset:end]
			total := len(window)
			shown := min(total, childCap)
			nodes := make([]StateNode, shown, shown+1)
			for i := range shown {
				nodes[i] = d.decodeTypedValueAt(startDepth, strconv.Itoa(i), window[i])
			}
			if total > shown {
				nodes = append(nodes, truncatedChildrenNode(total-shown))
			}
			return nodes
		}
		if rv, ok := cv.Base.(gno.RefValue); ok {
			n := cv.Length
			return []StateNode{{
				Name: "(slice)", Type: "[]…", Kind: KindSlice,
				Expandable: n > 0, ObjectID: rv.ObjectID.String(), Length: intPtr(n),
			}}
		}
		return nil
	case *gno.MapValue:
		var (
			nodes []StateNode
			total int
		)
		if cv.List != nil {
			for cur := cv.List.Head; cur != nil; cur = cur.Next {
				total++
				if len(nodes) >= childCap {
					continue
				}
				keyStr := previewTypedValue(cur.Key)
				nodes = append(nodes, d.decodeTypedValueAt(startDepth, keyStr, cur.Value))
			}
		}
		if total > len(nodes) {
			nodes = append(nodes, truncatedChildrenNode(total-len(nodes)))
		}
		return nodes
	case *gno.HeapItemValue:
		// Unwrap: when the inner is a collection, return its children
		// directly (no redundant "value :" row); scalars stay labelled.
		// Consumes one depth slot so a wrapper chain cannot recurse past
		// the configured bound.
		inner := d.decodeTypedValueAt(startDepth, "value", cv.Value)
		if len(inner.Children) > 0 {
			return inner.Children
		}
		return []StateNode{inner}
	case *gno.Block:
		total := len(cv.Values)
		shown := min(total, childCap)
		nodes := make([]StateNode, shown, shown+1)
		for i := range shown {
			nodes[i] = d.decodeTypedValueAt(startDepth, strconv.Itoa(i), cv.Values[i])
		}
		if total > shown {
			nodes = append(nodes, truncatedChildrenNode(total-shown))
		}
		return nodes

	// ---- Scalar-shaped: wrap into a single representative node ----

	case *gno.FuncValue:
		name := string(cv.Name)
		if name == "" {
			name = "(function)"
		}
		return []StateNode{d.decodeFuncInline(startDepth, name, cv)}
	case *gno.BoundMethodValue:
		if cv.IsLazy() {
			// Interface-dispatched bind: only the selector name and the saved
			// operand exist until the call resolves it — show those instead of
			// faking a signature. Type = operand type, Value = selector + note.
			return []StateNode{{
				Name:  "(method)",
				Type:  typeName(cv.Receiver.T),
				Kind:  KindFunc,
				Value: fmt.Sprintf("%s (resolved at call)", cv.Method),
			}}
		}
		return []StateNode{d.decodeFuncInline(startDepth, "(method)", cv.Func)}
	case gno.PointerValue:
		if cv.TV != nil {
			return []StateNode{d.decodeTypedValueAt(startDepth, "*", *cv.TV)}
		}
		if rv, ok := cv.Base.(gno.RefValue); ok {
			return []StateNode{{
				Name: "*", Type: "(stored)", Kind: KindPointer,
				Expandable: true, ObjectID: rv.ObjectID.String(),
				PointerIndex: intPtr(cv.Index),
			}}
		}
		return []StateNode{{Name: "*", Type: "*", Kind: KindPointer, Value: "nil"}}
	case gno.TypeValue:
		return []StateNode{{
			Name: "(type)", Type: "type", Kind: KindType,
			Value: typeName(cv.Type),
		}}
	case gno.RefValue:
		return []StateNode{{
			Name: "(ref)", Type: "(stored)", Kind: KindRef,
			Expandable: true, ObjectID: cv.ObjectID.String(),
		}}
	case gno.ExportRefValue:
		return []StateNode{{
			Name: "(cycle)", Type: "(cycle)", Kind: KindCycle,
			Value: fmt.Sprintf("<cycle %s>", cv.ObjectID),
		}}
	case gno.StringValue:
		return []StateNode{{
			Name: "(string)", Type: "string", Kind: KindPrimitive,
			Value: quoteString(string(cv), d.strLimit),
		}}
	}
	return nil
}

// ---- Per-kind decoders ----

func (d decoder) decodePrimitive(name, tName string, pt gno.PrimitiveType, tv gno.TypedValue) StateNode {
	// Strings live in V (StringValue); all other primitives in N.
	if pt == gno.StringType || pt == gno.UntypedStringType {
		s := tv.GetString()
		return StateNode{Name: name, Type: tName, Kind: KindPrimitive, Value: quoteString(s, d.strLimit)}
	}
	if tv.V == nil && tv.N == [8]byte{} {
		return StateNode{Name: name, Type: tName, Kind: KindPrimitive, Value: zeroValueFor(pt)}
	}
	return StateNode{Name: name, Type: tName, Kind: KindPrimitive, Value: utils.PrimitiveString(pt, tv)}
}

func (d decoder) decodeStruct(depth int, name, tName, typeID string, bt gno.Type, sv *gno.StructValue) StateNode {
	fieldNames := structFieldNames(bt)
	total := len(sv.Fields)
	shown := min(total, maxChildrenPerNode)
	children := make([]StateNode, shown, shown+1)
	for i := range shown {
		var fname string
		if i < len(fieldNames) && fieldNames[i] != "" {
			fname = fieldNames[i]
		} else {
			fname = strconv.Itoa(i)
		}
		children[i] = d.decodeTypedValueAt(depth+1, fname, sv.Fields[i])
	}
	if total > shown {
		children = append(children, truncatedChildrenNode(total-shown))
	}
	node := StateNode{
		Name: name, Type: tName, Kind: KindStruct,
		Expandable: total > 0, Children: children,
		TypeID:  typeID,
		Length:  intPtr(total),
		Preview: buildChildrenPreview(children),
	}
	applyObjectInfo(&node, sv.ObjectInfo)
	return node
}

func (d decoder) decodeArray(depth int, name, tName string, av *gno.ArrayValue) StateNode {
	if av.Data != nil {
		n := len(av.Data)
		node := StateNode{
			Name: name, Type: tName, Kind: KindArray,
			Value:  hexBytes(av.Data),
			Length: intPtr(n),
		}
		applyObjectInfo(&node, av.ObjectInfo)
		return node
	}
	total := len(av.List)
	visible := min(total, maxChildrenPerNode)
	children := make([]StateNode, visible, visible+1)
	for i := range visible {
		children[i] = d.decodeTypedValueAt(depth+1, strconv.Itoa(i), av.List[i])
	}
	if total > visible {
		children = append(children, truncatedChildrenNode(total-visible))
	}
	node := StateNode{
		Name: name, Type: tName, Kind: KindArray,
		Expandable: len(children) > 0, Children: children,
		Length: intPtr(total),
	}
	applyObjectInfo(&node, av.ObjectInfo)
	return node
}

func (d decoder) decodeSlice(depth int, name, tName string, sv *gno.SliceValue) StateNode {
	length := sv.Length
	if rv, ok := sv.Base.(gno.RefValue); ok {
		return StateNode{
			Name: name, Type: tName, Kind: KindSlice,
			Expandable: length > 0, ObjectID: rv.ObjectID.String(), Length: intPtr(length),
		}
	}
	if av, ok := sv.Base.(*gno.ArrayValue); ok {
		if av.Data != nil {
			offset, end := utils.ClampSliceWindow(sv.Offset, length, len(av.Data))
			return StateNode{
				Name: name, Type: tName, Kind: KindSlice,
				Value:  hexBytes(av.Data[offset:end]),
				Length: intPtr(length),
			}
		}
		offset, end := utils.ClampSliceWindow(sv.Offset, length, len(av.List))
		window := av.List[offset:end]
		total := len(window)
		shown := min(total, maxChildrenPerNode)
		children := make([]StateNode, shown, shown+1)
		for i := range shown {
			children[i] = d.decodeTypedValueAt(depth+1, strconv.Itoa(i), window[i])
		}
		if total > shown {
			children = append(children, truncatedChildrenNode(total-shown))
		}
		return StateNode{
			Name: name, Type: tName, Kind: KindSlice,
			Expandable: len(children) > 0, Children: children,
			Length: intPtr(length),
		}
	}
	return StateNode{
		Name: name, Type: tName, Kind: KindSlice,
		Expandable: length > 0, Length: intPtr(length),
	}
}

func (d decoder) decodeMap(depth int, name, tName string, mv *gno.MapValue) StateNode {
	var (
		children []StateNode
		total    int
	)
	if mv.List != nil {
		for cur := mv.List.Head; cur != nil; cur = cur.Next {
			total++
			if len(children) >= maxChildrenPerNode {
				continue
			}
			keyStr := previewTypedValue(cur.Key)
			children = append(children, d.decodeTypedValueAt(depth+1, keyStr, cur.Value))
		}
	}
	if total > len(children) {
		children = append(children, truncatedChildrenNode(total-len(children)))
	}
	node := StateNode{
		Name: name, Type: tName, Kind: KindMap,
		Expandable: len(children) > 0, Children: children,
		Length:  intPtr(total),
		Preview: buildChildrenPreview(children),
	}
	applyObjectInfo(&node, mv.ObjectInfo)
	return node
}

func (d decoder) decodePointer(depth int, name, tName, typeID string, pv gno.PointerValue) StateNode {
	if rv, ok := pv.Base.(gno.RefValue); ok {
		return StateNode{
			Name: name, Type: tName, Kind: KindPointer,
			Expandable: true, ObjectID: rv.ObjectID.String(),
			// Carry pointee TypeID so qtype_json can resolve struct field names.
			TypeID: typeID,
			// Carry the Index so the expansion decodes the pointee, not the
			// whole Base (e.g. &s.Field points into the stored struct s).
			PointerIndex: intPtr(pv.Index),
		}
	}
	if erv, ok := pv.Base.(gno.ExportRefValue); ok {
		return StateNode{
			Name: name, Type: tName, Kind: KindPointer,
			Value: fmt.Sprintf("<cycle %s>", erv.ObjectID),
		}
	}
	tv := pv.TV
	if tv == nil {
		// An inline Base holds the value at Index, as a stored one does.
		if v, err := pointedTo(pv.Base, intPtr(pv.Index)); err == nil {
			tv = &v.(*gno.HeapItemValue).Value
		}
	}
	if tv != nil {
		child := d.decodeTypedValueAt(depth+1, "*", *tv)
		return StateNode{
			Name: name, Type: tName, Kind: KindPointer,
			Expandable: true, Children: []StateNode{child},
		}
	}
	return StateNode{Name: name, Type: tName, Kind: KindPointer, Value: "nil"}
}

// funcKind classifies a *FuncValue: KindClosure when it captures
// variables, KindFunc otherwise.
func funcKind(fv *gno.FuncValue) string {
	if len(fv.Captures) > 0 {
		return KindClosure
	}
	return KindFunc
}

func (d decoder) decodeFuncInline(depth int, name string, fv *gno.FuncValue) StateNode {
	sig := "func()"
	if fv.Type != nil {
		sig = funcSignature(fv.Type)
	} else if fv.Name != "" {
		sig = fmt.Sprintf("func %s()", fv.Name)
	}
	src := extractFuncSource(fv)
	kind := funcKind(fv)
	if total := len(fv.Captures); total > 0 {
		// Same cap as struct/array/map/slice: chain-supplied captures
		// are attacker-controlled, surplus collapses to one sentinel.
		shown := min(total, maxChildrenPerNode)
		children := make([]StateNode, shown, shown+1)
		for i := range shown {
			children[i] = d.decodeTypedValueAt(depth+1, "value", fv.Captures[i])
		}
		if total > shown {
			children = append(children, truncatedChildrenNode(total-shown))
		}
		return StateNode{
			Name: name, Type: sig, Kind: kind,
			Expandable: true, Source: src, Children: children,
		}
	}
	// Expandable only when Source is available to disclose the body.
	return StateNode{
		Name: name, Type: sig, Kind: kind,
		Expandable: src != nil, Source: src,
	}
}

// ---- Type helpers ----

func typeName(t gno.Type) string {
	if t == nil {
		return "<nil>"
	}
	switch tt := t.(type) {
	case gno.PrimitiveType:
		return utils.PrimitiveTypeName(tt)
	case *gno.PointerType:
		return "*" + typeName(tt.Elt)
	case *gno.ArrayType:
		return fmt.Sprintf("[%d]%s", tt.Len, typeName(tt.Elt))
	case *gno.SliceType:
		return "[]" + typeName(tt.Elt)
	case *gno.MapType:
		return fmt.Sprintf("map[%s]%s", typeName(tt.Key), typeName(tt.Value))
	case *gno.StructType:
		return "struct{...}"
	case *gno.FuncType:
		return "func(...)"
	case *gno.InterfaceType:
		return "interface{...}"
	case gno.RefType:
		id := tt.ID.String()
		// A built-in type such as address has no package in source.
		if name, ok := strings.CutPrefix(id, uversePkgPath+"."); ok {
			return name
		}
		dot := strings.LastIndex(id, ".")
		if dot >= 0 {
			pkgPath := id[:dot]
			parts := strings.Split(pkgPath, "/")
			return parts[len(parts)-1] + id[dot:]
		}
		return id
	case *gno.DeclaredType:
		if tt.PkgPath == uversePkgPath {
			return string(tt.Name)
		}
		parts := strings.Split(tt.PkgPath, "/")
		return parts[len(parts)-1] + "." + string(tt.Name)
	case *gno.TypeType:
		return "type"
	case *gno.PackageType:
		return "package"
	case *gno.ChanType:
		return "chan " + typeName(tt.Elt)
	}
	return fmt.Sprintf("<%T>", t)
}

func typeKind(t gno.Type) string {
	if t == nil {
		return KindNil
	}
	switch tt := t.(type) {
	case gno.PrimitiveType:
		return KindPrimitive
	case *gno.PointerType:
		return KindPointer
	case *gno.ArrayType:
		return KindArray
	case *gno.SliceType:
		return KindSlice
	case *gno.StructType:
		return KindStruct
	case *gno.MapType:
		return KindMap
	case *gno.FuncType:
		return KindFunc
	case *gno.InterfaceType:
		return KindInterface
	case gno.RefType:
		return KindRef
	case *gno.DeclaredType:
		return typeKind(tt.Base)
	case *gno.TypeType:
		return KindType
	case *gno.PackageType:
		return KindPackage
	case *gno.ChanType:
		return "chan"
	}
	return "unknown"
}

// structFieldNames returns field names for a StructType (unwrapping DeclaredType).
func structFieldNames(t gno.Type) []string {
	switch tt := t.(type) {
	case *gno.StructType:
		names := make([]string, len(tt.Fields))
		for i, f := range tt.Fields {
			names[i] = string(f.Name)
		}
		return names
	case *gno.DeclaredType:
		return structFieldNames(tt.Base)
	}
	return nil
}

// uversePkgPath is the package of the built-in types, such as address.
const uversePkgPath = ".uverse"

// realmTypeID is the uverse realm type's TypeID, carried by the implicit
// `cur realm` crossing parameter as a RefType across the RPC boundary.
const realmTypeID = uversePkgPath + ".realm"

// isCrossingParam reports whether the param at index i is the implicit
// `cur realm` crossing parameter: first param with the uverse realm type.
// Mirrors gnovm's FuncType.IsCrossing.
func isCrossingParam(i int, t gno.Type) bool {
	if i != 0 {
		return false
	}
	rt, ok := t.(gno.RefType)
	return ok && string(rt.ID) == realmTypeID
}

// funcSignature builds a human-readable signature, hiding the implicit
// `cur realm` crossing parameter.
func funcSignature(t gno.Type) string {
	ft, ok := t.(*gno.FuncType)
	if !ok {
		return "func()"
	}
	params := make([]string, 0, len(ft.Params))
	for i, p := range ft.Params {
		if isCrossingParam(i, p.Type) {
			continue
		}
		tn := typeName(p.Type)
		name := string(p.Name)
		if name != "" && !strings.HasPrefix(name, ".") {
			params = append(params, name+" "+tn)
		} else {
			params = append(params, tn)
		}
	}
	results := make([]string, 0, len(ft.Results))
	for _, r := range ft.Results {
		tn := typeName(r.Type)
		name := string(r.Name)
		if name != "" && !strings.HasPrefix(name, ".") {
			results = append(results, name+" "+tn)
		} else {
			results = append(results, tn)
		}
	}
	var ret string
	switch len(results) {
	case 0:
		ret = ""
	case 1:
		ret = " " + results[0]
	default:
		ret = " (" + strings.Join(results, ", ") + ")"
	}
	return "func(" + strings.Join(params, ", ") + ")" + ret
}

func extractFuncSource(fv *gno.FuncValue) *SourceLocation {
	if fv == nil || fv.Source == nil {
		return nil
	}
	rn, ok := fv.Source.(gno.RefNode)
	if !ok {
		return nil
	}
	if rn.Location.File == "" {
		return nil
	}
	loc := &SourceLocation{
		File:      rn.Location.File,
		StartLine: rn.Location.Span.Pos.Line,
		EndLine:   rn.Location.Span.End.Line,
	}
	// gno.land/p/zz/lib is served at /p/zz/lib. TrimLeft keeps the link on
	// this host.
	_, rest, _ := strings.Cut(rn.Location.PkgPath, "/")
	if rest = strings.TrimLeft(rest, "/"); rest != "" {
		loc.PkgPath = "/" + rest
	}
	return loc
}

// ---- Primitive display ----

func zeroValueFor(pt gno.PrimitiveType) string {
	switch pt {
	case gno.BoolType, gno.UntypedBoolType:
		return "false"
	case gno.StringType, gno.UntypedStringType:
		return `""`
	}
	return "0"
}

// ---- String formatting ----

const stringTruncateLimit = 256

// cutString returns the first limit bytes of s, fewer if needed not to split
// a rune.
func cutString(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

// quoteString quotes s, cut to its first limit bytes with how much was cut.
func quoteString(s string, limit int) string {
	cut := cutString(s, limit)
	if len(cut) == len(s) {
		return strconv.Quote(s)
	}
	return strconv.Quote(cut) + fmt.Sprintf(CutMarker, len(cut), len(s))
}

// maxHexBytes caps the bytes hexBytes shows.
const maxHexBytes = 128

// hexBytes shows b in hex like the text form, such as 0x616263, cut to its
// first maxHexBytes bytes with how much was cut.
func hexBytes(b []byte) string {
	if len(b) <= maxHexBytes {
		return fmt.Sprintf("0x%X", b)
	}
	return fmt.Sprintf("0x%X"+CutMarker, b[:maxHexBytes], maxHexBytes, len(b))
}

const inlinePreviewMaxFields = 3

// buildChildrenPreview formats children as `{name: "alice", age: 30, …}`
// for the collapsed row preview. Returns "" when empty.
func buildChildrenPreview(children []StateNode) string {
	if len(children) == 0 {
		return ""
	}
	parts := make([]string, 0, inlinePreviewMaxFields)
	limit := min(len(children), inlinePreviewMaxFields)
	for i := range limit {
		parts = append(parts, children[i].Name+": "+previewChildValue(children[i]))
	}
	if len(children) > inlinePreviewMaxFields {
		parts = append(parts, "…")
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

// previewChildValue returns a compact string for the inline preview:
// leaf value if present, else type (with length when known).
func previewChildValue(c StateNode) string {
	if c.Value != "" {
		v := c.Value
		if len(v) > previewLimit {
			v = cutString(v, previewLimit) + "…"
		}
		return v
	}
	if c.Length != nil {
		return fmt.Sprintf("%s(%d)", c.Type, *c.Length)
	}
	return c.Type
}

const previewLimit = 64

func previewTypedValue(tv gno.TypedValue) string {
	if tv.T == nil {
		return "nil"
	}
	pt, prim := gno.BaseOf(tv.T).(gno.PrimitiveType)
	// A string's V is nil for "", and a declared string type, address among
	// them, comes as a RefType.
	if sv, ok := tv.V.(gno.StringValue); ok || (prim && (pt == gno.StringType || pt == gno.UntypedStringType)) {
		s := string(sv)
		if len(s) > previewLimit {
			return strconv.Quote(cutString(s, previewLimit)) + "..."
		}
		return strconv.Quote(s)
	}
	if prim {
		return utils.PrimitiveString(pt, tv)
	}
	return typeName(tv.T)
}

// applyObjectInfo copies audit-relevant ObjectInfo fields onto the node,
// skipping zero values so the template can branch on emptiness.
func applyObjectInfo(n *StateNode, info gno.ObjectInfo) {
	// An object gets its PkgID when allocated but its NewTime only when
	// stored, so an object built by an eval expression has an ID like
	// <pkgid>:0 that no object page answers to.
	if info.ID.NewTime != 0 {
		n.ObjectID = info.ID.String()
	}
	if !info.Hash.IsZero() {
		n.Hash = hex.EncodeToString(info.Hash.Hashlet[:])
	}
	if info.OwnerID != (gno.ObjectID{}) {
		n.OwnerID = info.OwnerID.String()
	}
	if info.ModTime != 0 {
		n.ModTime = strconv.FormatUint(info.ModTime, 10)
	}
	if info.RefCount != 0 {
		n.RefCount = strconv.Itoa(info.RefCount)
	}
	if info.LastObjectSize != 0 {
		n.LastObjectSize = strconv.FormatInt(info.LastObjectSize, 10)
	}
}

// objectInfoOf extracts ObjectInfo from a Value into the sidebar view shape.
func objectInfoOf(v gno.Value) StateObjectInfoView {
	var info gno.ObjectInfo
	switch cv := v.(type) {
	case *gno.StructValue:
		info = cv.ObjectInfo
	case *gno.ArrayValue:
		info = cv.ObjectInfo
	case *gno.MapValue:
		info = cv.ObjectInfo
	case *gno.FuncValue:
		info = cv.ObjectInfo
	case *gno.HeapItemValue:
		info = cv.ObjectInfo
	case *gno.Block:
		info = cv.ObjectInfo
	default:
		return StateObjectInfoView{}
	}
	view := StateObjectInfoView{IsEscaped: info.IsEscaped}
	if !info.Hash.IsZero() {
		view.Hash = hex.EncodeToString(info.Hash.Hashlet[:])
	}
	if info.OwnerID != (gno.ObjectID{}) {
		view.OwnerID = info.OwnerID.String()
	}
	if info.ModTime != 0 {
		view.ModTime = strconv.FormatUint(info.ModTime, 10)
	}
	if info.RefCount != 0 {
		view.RefCount = strconv.Itoa(info.RefCount)
	}
	if info.LastObjectSize != 0 {
		view.LastObjectSize = strconv.FormatInt(info.LastObjectSize, 10)
	}
	return view
}

// pointedTo returns the value which a pointer with the given Index points
// to in its stored Base object v: a struct field, an array element or a
// block value. It is wrapped in a HeapItemValue so both decode paths show
// it like the value of a pointer to a heap item, which is returned as is
// (its one value is at Index 0). A nil ptrIndex returns v as is.
func pointedTo(v gno.Value, ptrIndex *int) (gno.Value, error) {
	if ptrIndex == nil {
		return v, nil
	}
	index := *ptrIndex
	if index < 0 {
		return nil, fmt.Errorf("%w: %d", ErrInvalidPointerIndex, index)
	}
	var list []gno.TypedValue
	switch cv := v.(type) {
	case *gno.HeapItemValue:
		if index != 0 {
			return nil, fmt.Errorf("%w: %d out of range", ErrInvalidPointerIndex, index)
		}
		return cv, nil
	case *gno.StructValue:
		list = cv.Fields
	case *gno.ArrayValue:
		if cv.Data != nil {
			if index >= len(cv.Data) {
				return nil, fmt.Errorf("%w: %d out of range", ErrInvalidPointerIndex, index)
			}
			// An element of a byte array is a uint8.
			tv := gno.TypedValue{T: gno.Uint8Type}
			tv.SetUint8(cv.Data[index])
			return &gno.HeapItemValue{Value: tv}, nil
		}
		list = cv.List
	case *gno.Block:
		list = cv.Values
	default:
		return nil, fmt.Errorf("pointer base %T is not a struct, array, block or heap item", v)
	}
	if index >= len(list) {
		return nil, fmt.Errorf("%w: %d out of range", ErrInvalidPointerIndex, index)
	}
	return &gno.HeapItemValue{Value: list[index]}, nil
}

// DecodeObjectFull parses qobject_json (and optional qtype_json) into
// children to render plus the queried object's ObjectInfo in one pass.
// cfg bounds recursion depth on both the typed and untyped paths so a
// &tid= request honours the same per-fragment budget as the untyped one.
// A non-nil ptrIndex (from a pointer node's PointerIndex) decodes only the
// value the pointer points to in the object; Info still describes the
// whole object.
// recoverToErr keeps amino + walker panics on hostile chain bytes inside
// the function — the page/fragment handler surfaces a clean error instead
// of unwinding to net/http's top-level recover.
func DecodeObjectFull(rawObject, rawType []byte, ptrIndex *int, cfg RenderConfig) (decoded *DecodedObject, err error) {
	defer recoverToErr(nil, "decode object JSON", &err)

	var resp utils.ObjectResponse
	if cerr := amino.UnmarshalJSON(rawObject, &resp); cerr != nil {
		return nil, fmt.Errorf("decode object JSON: %w", cerr)
	}

	info := objectInfoOf(resp.Value)

	v, perr := pointedTo(resp.Value, ptrIndex)
	if perr != nil {
		return nil, fmt.Errorf("decode object JSON: %w", perr)
	}
	resp.Value = v

	var nodes []StateNode
	if len(rawType) == 0 {
		nodes = explorerDecoder.decodeValueChildren(cfg, resp.Value)
	} else {
		var typeResp utils.TypeResponse
		if cerr := amino.UnmarshalJSON(rawType, &typeResp); cerr != nil || typeResp.Type == nil {
			nodes = explorerDecoder.decodeValueChildren(cfg, resp.Value)
		} else {
			nodes = explorerDecoder.decodeValueChildrenTyped(resp.Value, typeResp.Type, typeResp.TypeID, cfg)
		}
	}
	return &DecodedObject{Nodes: nodes, Info: info}, nil
}

// ---- Tiny helpers ----

func intPtr(n int) *int { return &n }
