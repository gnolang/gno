package gnolang

import (
	"fmt"
	"maps"
	"math"
	"math/big"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/gnolang/gno/gnovm/pkg/gnolang/internal/softfloat"
	"github.com/gnolang/gno/tm2/pkg/errors"
)

const (
	blankIdentifier           = "_"
	iotaIdentifier            = "iota"
	debugFind                 = false // toggle when debugging.
	AttrPreprocessFuncLitExpr = "FuncLitExpr"
	TestingBasePkgPath        = "testing"
)

// Predefine (initStaticBlocks) and partially evaluates all names
// not inside function bodies.
//
// This function must be called on *FileSets because declarations
// in file sets may be unordered.
func PredefineFileSet(store Store, pn *PackageNode, fset *FileSet) {
	// First, initialize all file nodes and connect to package node.
	// This will also reserve names on BlockNode.StaticBlock by
	// calling StaticBlock.Reserve().
	//
	// NOTE: The calls to .Reserve() in initStaticBlock() below only
	// reserve the name for determining the value path index. What comes
	// later after this for-loop is a partial definition for *FuncDecl
	// function declarations which will get filled out later during
	// preprocessing.
	for _, fn := range fset.Files {
		setNodeLines(fn)
		setNodeLocations(pn.PkgPath, fn.FileName, fn)
		initStaticBlocks(store, pn, fn)
	}
	index := newPredefineDeclIndex(pn.FileSet)
	// NOTE: much of what follows is duplicated for a single *FileNode
	// in the main Preprocess translation function.  Keep synced.

	// Predefine all import decls first.
	// This must be done before TypeDecls, as it may recursively
	// depend on names (even in other files) that depend on imports.
	for _, fn := range fset.Files {
		for i := range fn.Decls {
			d := fn.Decls[i]
			switch d.(type) {
			case *ImportDecl:
				if d.GetAttribute(ATTR_PREDEFINED) == true {
					// skip declarations already predefined
					// (e.g. through recursion for a
					// dependent)
					continue
				}

				// recursively predefine dependencies.
				predefineRecursivelyIndexed(store, fn, d, index)
				fn.Decls[i] = d
			}
		}
	}
	// Predefine all type decls decls.
	for _, fn := range fset.Files {
		for i := range fn.Decls {
			d := fn.Decls[i]
			switch d.(type) {
			case *TypeDecl:
				if d.GetAttribute(ATTR_PREDEFINED) == true {
					// skip declarations already predefined
					// (e.g. through recursion for a
					// dependent)
					continue
				}

				// recursively predefine dependencies.
				predefineRecursivelyIndexed(store, fn, d, index)
				fn.Decls[i] = d
			}
		}
	}
	// Then, predefine all func/method decls.
	for _, fn := range fset.Files {
		for i := range fn.Decls {
			d := fn.Decls[i]
			switch d.(type) {
			case *FuncDecl:
				if d.GetAttribute(ATTR_PREDEFINED) == true {
					// skip declarations already predefined
					// (e.g. through recursion for a
					// dependent)
					continue
				}

				// recursively predefine dependencies.
				predefineRecursivelyIndexed(store, fn, d, index)
				fn.Decls[i] = d
			}
		}
	}
	// Then, predefine other decls and
	// preprocess ValueDecls..
	for _, fn := range fset.Files {
		for i := 0; i < len(fn.Decls); i++ {
			d := fn.Decls[i]
			if d.GetAttribute(ATTR_PREDEFINED) == true {
				// skip declarations already predefined (e.g.
				// through recursion for a dependent)
				continue
			}

			// Split multiple value decls into separate ones.
			// NOTE: As a strange quirk of Go, intra-dependent
			// value declarations like `var a, b, c = 1, a, b` is
			// only allowed at the package level, but not within a
			// function. Gno2 may allow this type of declaration,
			// and when it does the following splitting logic will
			// need to be duplicated in the Preprocessor.
			if vd, ok := d.(*ValueDecl); ok && len(vd.NameExprs) > 1 && len(vd.Values) == len(vd.NameExprs) {
				var iota_ any
				if len(vd.Attributes.data) > 0 {
					// TODO: use a uint64 bitflag and faster operations.
					keys := vd.GetAttributeKeys()
					for _, key := range keys {
						switch key {
						case ATTR_IOTA:
							iota_ = vd.GetAttribute(key)
						default:
							// defensive.
							panic("unexpected attribute")
						}
					}
				}
				parts := make([]Decl, 0, len(vd.NameExprs))
				for j := range vd.NameExprs {
					part := &ValueDecl{
						NameExprs: NameExprs{{
							Attributes: vd.NameExprs[j].Attributes,
							Path:       vd.NameExprs[j].Path,
							Name:       vd.NameExprs[j].Name,
							Type:       NameExprTypeDefine,
						}},
						Type:   vd.Type,
						Values: Exprs{vd.Values[j].Copy().(Expr)},
						Const:  vd.Const,
					}
					if iota_ != nil {
						part.SetAttribute(ATTR_IOTA, iota_)
					}
					parts = append(parts, part)
				}
				// Apply the split to fn.Decls BEFORE calling predefineRecursively,
				// so that GetDeclFor resolves each split name to its own individual
				// decl rather than the original multi-value decl, avoiding false
				// cycle detection.
				fn.Decls = append(fn.Decls[:i], append(parts, fn.Decls[i+1:]...)...)
				index.rebindSplitParts(fn, vd, parts)
				for j := range parts {
					if parts[j].GetAttribute(ATTR_PREDEFINED) == true {
						continue
					}
					predefineRecursivelyIndexed(store, fn, parts[j], index)
				}
				i += len(vd.NameExprs) - 1
				continue
			} else {
				// recursively predefine dependencies.
				predefineRecursivelyIndexed(store, fn, d, index)
				continue
			}
		}
	}
}

// predefineDecl identifies a package declaration and its containing file.
type predefineDecl struct {
	file *FileNode
	decl Decl
}

// lookupPredefineDecl finds the declaration binding selected by a FileSet.
func lookupPredefineDecl(fset *FileSet, name Name) predefineDecl {
	file, slot := fset.GetDeclFor(name)
	return predefineDecl{file: file, decl: *slot}
}

// predefineDeclIndex binds a FileSet to its selected package declarations.
type predefineDeclIndex struct {
	fileSet *FileSet
	entries map[Name]predefineDecl
}

// newPredefineDeclIndex captures the package declarations visible to PredefineFileSet.
func newPredefineDeclIndex(fset *FileSet) *predefineDeclIndex {
	index := &predefineDeclIndex{
		fileSet: fset,
		entries: make(map[Name]predefineDecl),
	}
	for i := len(fset.Files) - 1; i >= 0; i-- {
		file := fset.Files[i]
		for _, decl := range file.Decls {
			if _, isImport := decl.(*ImportDecl); isImport {
				continue
			}
			for _, name := range decl.GetDeclNames() {
				if _, exists := index.entries[name]; !exists {
					index.entries[name] = predefineDecl{file: file, decl: decl}
				}
			}
		}
	}
	return index
}

// lookup resolves a name within the FileSet captured by the index.
func (index *predefineDeclIndex) lookup(name Name) predefineDecl {
	if indexed, ok := index.entries[name]; ok {
		if debugAssert {
			file, slot, found := index.fileSet.GetDeclForSafe(name)
			if !found || indexed.file != file || indexed.decl != *slot {
				panic(fmt.Sprintf("stale predefine declaration index for %q", name))
			}
		}
		return indexed
	}
	// The index covers the whole FileSet, so a miss can never resolve a decl.
	panic(fmt.Sprintf("name %s not defined in fileset with files %v", name, index.fileSet.FileNames()))
}

// rebindSplitParts redirects indexed names from an original declaration in file
// to whichever part now declares them, leaving entries won elsewhere untouched.
func (index *predefineDeclIndex) rebindSplitParts(file *FileNode, original Decl, parts []Decl) {
	for _, part := range parts {
		for _, name := range part.GetDeclNames() {
			current := index.entries[name]
			if current.file == file && current.decl == original {
				index.entries[name] = predefineDecl{file: file, decl: part}
			}
		}
	}
}

func initStaticBlocks(store Store, ctx BlockNode, nn Node) {
	initStaticBlocks1(store, ctx, nn)
	initStaticBlocks2(store, ctx, nn)
}

// initStaticBlocks1 renames ForStmt-init declared names with a ".loopvar"
// suffix so they don't collide with same-named decls inside the body of the
// same block.
//
// Algorithm: a single TranscribeB walk maintains a stack of "active loopvar"
// frames (map[Name]bool). The top frame is the set of names currently in
// scope as renameable. Frames are pushed at block-introducing nodes and
// popped at TRANS_LEAVE, so in-place mutations (deleting a shadowed name
// from the top frame on encountering an inner DEFINE/var/type decl) are
// scoped to the enclosing block. A NameExpr is renamed (Name += ".loopvar")
// iff its name is in the top frame and its position is not a declaration
// site (composite-literal key, var-name, range key/value, or assign-LHS in
// a DEFINE).
//
// O(N) total, replacing the previous O(N + Σ K_i × M_i) per-loopvar walk.
func initStaticBlocks1(store Store, ctx BlockNode, nn Node) {
	// Fast path for the common case (no for-loop with multi-name DEFINE
	// init in scope): if the parent frame is empty and `modify` doesn't
	// add anything, skip the push entirely. `didPush` records whether each
	// scope actually pushed a frame so pop can match.
	var stack []map[Name]bool
	var didPush []bool
	top := func() map[Name]bool {
		if len(stack) == 0 {
			return nil
		}
		return stack[len(stack)-1]
	}
	pushClone := func(modify func(map[Name]bool)) {
		parent := top()
		// Fast path: no parent state and no contribution -> skip alloc.
		// We must NOT skip when parent is non-empty even if modify trims
		// the result to empty: the empty frame still shadows parent.
		if modify == nil && len(parent) == 0 {
			didPush = append(didPush, false)
			return
		}
		f := map[Name]bool{}
		maps.Copy(f, parent)
		if modify != nil {
			modify(f)
		}
		stack = append(stack, f)
		didPush = append(didPush, true)
	}
	pop := func() {
		if didPush[len(didPush)-1] {
			stack = stack[:len(stack)-1]
		}
		didPush = didPush[:len(didPush)-1]
	}

	_ = TranscribeB(ctx, nn, func(
		ns []Node,
		bstack []BlockNode,
		last BlockNode,
		ftype TransField,
		index int,
		n Node,
		stage TransStage,
	) (Node, TransCtrl) {
		defer doRecover(bstack, n)
		if debug {
			debug.Printf("initStaticBlocks1 %s (%v) stage:%v\n", n.String(), reflect.TypeOf(n), stage)
		}

		switch stage {
		case TRANS_ENTER:
			// FuncLit/FuncDecl push at ENTER (not BLOCK) so param/result/recv
			// masking takes effect before the FuncTypeExpr children are walked.
			switch n := n.(type) {
			case *FuncLitExpr:
				pushClone(func(f map[Name]bool) {
					for i := range n.Type.Params {
						delete(f, n.Type.Params[i].NameExpr.Name)
					}
					for i := range n.Type.Results {
						delete(f, n.Type.Results[i].NameExpr.Name)
					}
				})
			case *FuncDecl:
				pushClone(func(f map[Name]bool) {
					if n.IsMethod {
						delete(f, n.Recv.NameExpr.Name)
					}
					for i := range n.Type.Params {
						delete(f, n.Type.Params[i].NameExpr.Name)
					}
					for i := range n.Type.Results {
						delete(f, n.Type.Results[i].NameExpr.Name)
					}
				})
			}

		case TRANS_BLOCK:
			// Other block-introducing nodes push here. Pairs naturally with
			// TranscribeB's BLOCK→LEAVE flow.
			switch n := n.(type) {
			case *ForStmt:
				pushClone(func(f map[Name]bool) {
					fsinit, ok := n.Init.(*AssignStmt)
					if !ok || fsinit.Op != DEFINE {
						return
					}
					for _, lx := range fsinit.Lhs {
						nx := lx.(*NameExpr)
						ln := nx.Name
						if ln == blankIdentifier {
							continue
						}
						if strings.HasSuffix(string(ln), ".loopvar") {
							continue
						}
						nx.Name += ".loopvar"
						f[ln] = true
					}
				})
			case *RangeStmt:
				pushClone(func(f map[Name]bool) {
					if n.Op != DEFINE {
						return
					}
					if kx, ok := n.Key.(*NameExpr); ok {
						delete(f, kx.Name)
					}
					if vx, ok := n.Value.(*NameExpr); ok {
						delete(f, vx.Name)
					}
				})
			case *SwitchStmt:
				pushClone(func(f map[Name]bool) {
					if n.IsTypeSwitch && n.VarName != "" {
						delete(f, n.VarName)
					}
				})
			case *BlockStmt, *IfStmt, *IfCaseStmt,
				*SwitchClauseStmt, *SelectCaseStmt:
				pushClone(nil)
			}

		case TRANS_LEAVE:
			switch n := n.(type) {
			case *ForStmt, *FuncLitExpr, *FuncDecl, *RangeStmt,
				*BlockStmt, *IfStmt, *IfCaseStmt, *SwitchClauseStmt,
				*SwitchStmt, *SelectCaseStmt:
				pop()
			case *AssignStmt:
				// An inner DEFINE shadows matching loopvar names from this
				// point onward in the enclosing block (until pop).
				if n.Op == DEFINE {
					f := top()
					for _, lx := range n.Lhs {
						if nx, ok := lx.(*NameExpr); ok {
							delete(f, nx.Name)
						}
					}
				}
			case *ValueDecl:
				f := top()
				for i := range n.NameExprs {
					delete(f, n.NameExprs[i].Name)
				}
			case *TypeDecl:
				delete(top(), n.NameExpr.Name)
			case *NameExpr:
				f := top()
				if f == nil || !f[n.Name] {
					return n, TRANS_CONTINUE
				}
				switch ftype {
				case TRANS_VAR_NAME,
					TRANS_RANGE_KEY,
					TRANS_RANGE_VALUE:
					return n, TRANS_CONTINUE
				case TRANS_ASSIGN_LHS:
					if as, ok := ns[len(ns)-1].(*AssignStmt); ok && as.Op == DEFINE {
						return n, TRANS_CONTINUE
					}
				}
				n.Name += ".loopvar"
			}
		}
		return n, TRANS_CONTINUE
	})
}

// Initialize static blocks, and also reserves all names.
// TODO: ensure and keep idempotent.
// PrpedefineFileSet may precede Preprocess.
func initStaticBlocks2(store Store, ctx BlockNode, nn Node) {
	// iterate over all nodes recursively.
	_ = TranscribeB(ctx, nn, func(
		ns []Node,
		stack []BlockNode,
		last BlockNode,
		ftype TransField,
		index int,
		n Node,
		stage TransStage,
	) (Node, TransCtrl) {
		defer doRecover(stack, n)
		if debug {
			debug.Printf("initStaticBlocks2 %s (%v) stage:%v\n", n.String(), reflect.TypeOf(n), stage)
		}

		switch stage {
		// ----------------------------------------
		case TRANS_ENTER:
			switch n := n.(type) {
			case *AssignStmt:
				if n.Op == DEFINE {
					for i, lx := range n.Lhs {
						nx := lx.(*NameExpr)
						ln := nx.Name
						if ln == blankIdentifier {
							continue
						}
						// if loopvar, will promote to
						// NameExprTypeHeapDefine later.
						nx.Type = NameExprTypeDefine
						// Reserve() no-ops if ln is already reserved here,
						// except when the existing slot is a faux copy that
						// this declaration shadows.
						last.Reserve(false, nx, n, NSDefine, i)
					}
				}
			case *ImportDecl:
				nx := &n.NameExpr
				nn := nx.Name
				if nn == "." {
					// Dot imports inject a dependency's full exported surface
					// into file scope. Deployed importers are immutable while
					// dependencies can gain exports, so a later export could
					// shadow or collide with a name in an already-deployed
					// package. See #6076.
					panic("dot imports not allowed in gno")
				}
				if nn == "" { // use default
					pv := store.GetPackage(n.PkgPath, true)
					if pv == nil {
						panic(fmt.Sprintf(
							"unknown import path %s",
							n.PkgPath))
					}
					exp, ok := expectedPkgName(pv.PkgPath)
					if !ok {
						panic(fmt.Sprintf("invalid pkg path: %q", pv.PkgPath))
					}
					if exp != string(pv.PkgName) {
						panic(fmt.Sprintf(
							"package name for %q (%q) doesn't match its expected identifier %q; "+
								"the import declaration must specify an identifier", pv.PkgPath, pv.PkgName, exp))
					}
					nn = pv.PkgName
					nx.Name = nn
				}
				if nn != blankIdentifier {
					nx.Type = NameExprTypeDefine
					last.Reserve(false, nx, n, NSImportDecl, -1)
				}
			case *ValueDecl:
				last2 := skipFile(last)
				for i := range n.NameExprs {
					nx := &n.NameExprs[i]
					nn := nx.Name
					if nn == blankIdentifier {
						continue
					}
					nx.Type = NameExprTypeDefine
					last2.Reserve(n.Const, nx, n, NSValueDecl, i)
				}
			case *TypeDecl:
				last2 := skipFile(last)
				nx := &n.NameExpr
				nx.Type = NameExprTypeDefine
				last2.Reserve(true, nx, n, NSTypeDecl, -1)
			case *FuncDecl:
				if n.IsMethod {
					if n.Recv.Name == "" || n.Recv.Name == blankIdentifier {
						// create a hidden var with leading dot.
						// NOTE: document somewhere.
						n.Recv.Name = ".recv"
					}
				} else {
					pkg := skipFile(last).(*PackageNode)
					// special case: if n.Name == "init", assign unique suffix.
					switch n.Name {
					case "init":
						idx := pkg.GetNumNames()
						// NOTE: use a dot for init func suffixing.
						// this also makes them unreferenceable.
						dname := Name(fmt.Sprintf("init.%d", idx))
						n.Name = dname
					case blankIdentifier:
						idx := pkg.GetNumNames()
						dname := Name(fmt.Sprintf("._%d", idx))
						n.Name = dname
					}
					nx := &n.NameExpr
					nx.Type = NameExprTypeDefine
					pkg.Reserve(false, nx, n, NSFuncDecl, -1)
				}
			case *FuncTypeExpr:
				for i := range n.Params {
					p := &n.Params[i]
					if p.Name == "" || p.Name == blankIdentifier {
						// create a hidden var with leading dot.
						// NOTE: document somewhere.
						pn := fmt.Sprintf(".arg_%d", i)
						p.Name = Name(pn)
					}
				}
				for i := range n.Results {
					r := &n.Results[i]
					if r.Name == "" {
						// create an unnamed name with leading dot.
						r.Name = Name(fmt.Sprintf("%s%d", missingResultNamePrefix, i))
					}
					if r.Name == blankIdentifier {
						// create an underscore name with leading dot.
						r.Name = Name(fmt.Sprintf("%s%d", underscoreResultNamePrefix, i))
					}
				}
			}
			return n, TRANS_CONTINUE

		// ----------------------------------------
		case TRANS_BLOCK:
			pushInitBlock(n.(BlockNode), &last, &stack)
			switch n := n.(type) {
			case *IfCaseStmt:
				// parent if statement.
				ifs := ns[len(ns)-1].(*IfStmt)
				// anything declared in ifs are copied.
				for _, ns := range ifs.GetNameSources() {
					last.Reserve(false, ns.NameExpr, ns.Origin, ns.Type, ns.Index)
				}
			case *RangeStmt:
				if n.Op == DEFINE {
					if n.Key != nil {
						nx := n.Key.(*NameExpr)
						if nx.Name != blankIdentifier {
							nx.Type = NameExprTypeDefine
							last.Reserve(false, nx, n, NSRangeKey, -1)
						}
					}
					if n.Value != nil {
						nx := n.Value.(*NameExpr)
						if nx.Name != blankIdentifier {
							nx.Type = NameExprTypeDefine
							last.Reserve(false, nx, n, NSRangeValue, -1)
						}
					}
				}
			case *FuncLitExpr:
				for i := range n.Type.Params {
					px := &n.Type.Params[i].NameExpr
					px.Type = NameExprTypeDefine
					last.Reserve(false, px, &n.Type, NSFuncParam, i)
				}
				for i := range n.Type.Results {
					rx := &n.Type.Results[i].NameExpr
					if rx.Name == "" {
						rn := fmt.Sprintf("%s%d", missingResultNamePrefix, i)
						rx.Name = Name(rn)
					}
					rx.Type = NameExprTypeDefine
					last.Reserve(false, rx, &n.Type, NSFuncResult, i)
				}
			case *SwitchStmt:
				// n.Varname is declared in each clause.
			case *SwitchClauseStmt:
				blen := len(n.Body)
				if blen > 0 {
					n.Body[blen-1].SetAttribute(ATTR_LAST_BLOCK_STMT, true)
				}

				// parent switch statement.
				ss := ns[len(ns)-1].(*SwitchStmt)
				// anything declared in ss.init are copied.
				for _, ns := range ss.GetNameSources() {
					last.Reserve(false, ns.NameExpr, ns.Origin, ns.Type, ns.Index)
				}
				if ss.IsTypeSwitch {
					if ss.VarName != "" {
						last.Reserve(false, &NameExpr{Name: ss.VarName}, ss, NSTypeSwitch, -1)
					}
				} else {
					if ss.VarName != "" {
						panic("should not happen")
					}
				}
			case *FuncDecl:
				if n.IsMethod {
					n.Recv.NameExpr.Type = NameExprTypeDefine
					n.Reserve(false, &n.Recv.NameExpr, n, NSFuncReceiver, -1)
				}
				for i := range n.Type.Params {
					px := &n.Type.Params[i].NameExpr
					if px.Name == "" {
						panic("should not happen")
					}
					px.Type = NameExprTypeDefine
					n.Reserve(false, px, &n.Type, NSFuncParam, i)
				}
				for i := range n.Type.Results {
					rx := &n.Type.Results[i].NameExpr
					if rx.Name == "" {
						rn := fmt.Sprintf("%s%d", missingResultNamePrefix, i)
						rx.Name = Name(rn)
					}
					rx.Type = NameExprTypeDefine
					n.Reserve(false, rx, &n.Type, NSFuncResult, i)
				}
			}
			return n, TRANS_CONTINUE

		// ----------------------------------------
		case TRANS_LEAVE:
			// Pop block from stack.
			// NOTE: DO NOT USE TRANS_SKIP WITHIN BLOCK
			// NODES, AS TRANS_LEAVE WILL BE SKIPPED; OR
			// POP BLOCK YOURSELF.
			switch n.(type) {
			case BlockNode:
				stack = stack[:len(stack)-1]
				last = stack[len(stack)-1]
			}
			return n, TRANS_CONTINUE
		}
		return n, TRANS_CONTINUE
	})
}

func doRecover(stack []BlockNode, n Node) {
	if r := recover(); r != nil {
		if _, ok := r.(*PreprocessError); ok {
			// re-panic directly if this is a PreprocessError already.
			panic(r)
		}
		// before re-throwing the error, append location information to message.
		last := stack[len(stack)-1]
		loc := last.GetLocation()
		if !n.GetSpan().IsZero() {
			loc.SetSpanOverride(n.GetSpan())
		}

		var err error
		rerr, ok := r.(error)
		if ok {
			err = errors.Wrap(rerr, loc.String())
		} else {
			err = fmt.Errorf("%s: %v", loc.String(), r)
		}

		// Re-throw the error after wrapping it with the preprocessing stack information.
		panic(&PreprocessError{
			err:   err,
			stack: stack,
		})
	}
}

// This counter ensures (during testing) that certain functions
// (like ConvertUntypedTo() for bigints and strings)
// are only called during the preprocessing stage.
// It is a counter because Preprocess() is recursive.
// As a global counter, use lockless atomic to support concurrency.
var preprocessing atomic.Int32

// Preprocess n whose parent block node is ctx. If any names
// are defined in another file, generally you must call
// PredefineFileSet() on the whole fileset first before calling
// Preprocess.
//
// The ctx passed in may be mutated if there are any statements
// or declarations. The file or package which contains ctx may
// be mutated if there are any file-level declarations.
//
// Store is used to load external package values, but otherwise
// the package and newly created blocks/values are expected
// to be non-RefValues -- in some cases, nil is passed for store
// to enforce this.
//
// List of what Preprocess() does:
//   - Assigns BlockValuePath to NameExprs.
//   - TODO document what it does.
//
// preprocessNested runs the core preprocessing steps for recursive internal
// sub-expressions created inside preprocess1 without running wrapFuncHandles
// or codaPackageSelectors early (so top-level checkInterrealmV3File sees the
// canonical AST before coda rewrites run once on the enclosing node).
func preprocessNested(store Store, ctx BlockNode, n Node) Node {
	initStaticBlocks(store, ctx, n)
	defer func() {
		Transcribe(n,
			func(ns []Node, ftype TransField, index int, n Node, stage TransStage) (Node, TransCtrl) {
				if stage != TRANS_ENTER {
					return n, TRANS_CONTINUE
				}
				if n.HasAttribute(ATTR_PREPROCESS_SKIPPED) {
					n.DelAttribute(ATTR_PREPROCESS_SKIPPED)
				}
				if n.HasAttribute(ATTR_PREPROCESS_INCOMPLETE) {
					n.DelAttribute(ATTR_PREPROCESS_INCOMPLETE)
				}
				return n, TRANS_CONTINUE
			})
	}()
	n = preprocess1(store, ctx, n)
	checkNodeLinesLocations("XXXpkgPath", "XXXfileName", n)
	return n
}

func Preprocess(store Store, ctx BlockNode, n Node) Node {
	// First init static blocks of blocknodes.
	// This may have already happened.
	// Keep this function idemponent.
	// NOTE: need to use Transcribe() here instead of `bn, ok := n.(BlockNode)`
	// because say n may be a *CallExpr containing an anonymous function.
	initStaticBlocks(store, ctx, n)
	defer func() {
		Transcribe(n,
			func(ns []Node, ftype TransField, index int, n Node, stage TransStage) (Node, TransCtrl) {
				if stage != TRANS_ENTER {
					return n, TRANS_CONTINUE
				}
				if n.HasAttribute(ATTR_PREPROCESS_SKIPPED) {
					n.DelAttribute(ATTR_PREPROCESS_SKIPPED)
				}
				if n.HasAttribute(ATTR_PREPROCESS_INCOMPLETE) {
					n.DelAttribute(ATTR_PREPROCESS_INCOMPLETE)
				}
				return n, TRANS_CONTINUE
			})
	}()

	// Bulk of the preprocessor function
	n = preprocess1(store, ctx, n)
	if fn, ok := n.(*FileNode); ok {
		pn := packageOf(ctx)
		if shouldCheckInterrealmV3(pn, fn) {
			checkInterrealmV3File(store, pn, fn)
		}
		markLocalHelpers(fn) // on resolved paths
		markNonEscParams(fn)
	}

	// XXX check node lines and locations
	checkNodeLinesLocations("XXXpkgPath", "XXXfileName", n)

	// Record package-level initialization order dependencies.
	// Must run before codaPackageSelectors replaces NameExprs.
	if fn, ok := n.(*FileNode); ok {
		codaInitOrderDeps(packageOf(ctx), fn)
	}

	n = wrapFuncHandles(n)

	// "coda" means "conclusion".
	// NOTE: need to use Transcribe() here instead of `bn, ok := n.(BlockNode)`
	// because say n may be a *CallExpr containing an anonymous function.
	Transcribe(n,
		func(ns []Node, ftype TransField, index int, n Node, stage TransStage) (Node, TransCtrl) {
			if stage != TRANS_ENTER {
				return n, TRANS_CONTINUE
			}
			if _, ok := n.(*FuncLitExpr); ok {
				if n.GetAttribute(ATTR_PREPROCESS_SKIPPED) == AttrPreprocessFuncLitExpr {
					return n, TRANS_SKIP
				}
			}
			if bn, ok := n.(BlockNode); ok {
				// codaGotoLoopDefines(ctx, bn)
				codaHeapDefinesByUse(store, ctx, bn)
				codaHeapUsesDemoteDefines(ctx, bn)
				codaPackageSelectors(bn)
				return n, TRANS_SKIP
			}
			return n, TRANS_CONTINUE
		})

	return n
}

func preprocess1(store Store, ctx BlockNode, n Node) Node {
	// Increment preprocessing counter while preprocessing.
	preprocessing.Add(1)
	defer preprocessing.Add(-1)

	// if n is file node, set node locations recursively.
	if fn, ok := n.(*FileNode); ok {
		pkgPath := ctx.(*PackageNode).PkgPath
		fileName := fn.FileName
		setNodeLines(fn)
		setNodeLocations(pkgPath, fileName, fn)
	}

	// create stack of BlockNodes.
	last := ctx
	stack := append(make([]BlockNode, 0, 32), last)
	ctxpn := packageOf(ctx)

	// iterate over all nodes recursively
	nn := Transcribe(n, func(ns []Node, ftype TransField, index int, n Node, stage TransStage) (Node, TransCtrl) {
		// if already preprocessed, skip it.
		if n.GetAttribute(ATTR_PREPROCESSED) == true {
			return n, TRANS_SKIP
		}

		defer doRecover(stack, n)
		if debug {
			debug.Printf("Preprocess %s (%v) stage:%v\n", n.String(), reflect.TypeOf(n), stage)
		}

		switch stage {
		// ----------------------------------------
		case TRANS_ENTER:
			switch n := n.(type) {
			// TRANS_ENTER -----------------------
			case *AssignStmt:
				checkValDefineMismatch(n)
			// TRANS_ENTER -----------------------
			case *ImportDecl, *ValueDecl, *TypeDecl, *FuncDecl:
				// NOTE func decl usually must happen with a
				// file, and so last is usually a *FileNode,
				// but for testing convenience we allow
				// importing directly onto the package.
				// Uverse requires this.
				if n.GetAttribute(ATTR_PREDEFINED) == true {
					// skip declarations already predefined
					// (e.g. through recursion for a dependent)
				} else {
					d := n.(Decl)
					if cd, ok := d.(*ValueDecl); ok {
						checkValDefineMismatch(cd)
					}

					// recursively predefine dependencies.
					preprocessed := predefineRecursively(store, last, d)
					if preprocessed {
						return d, TRANS_SKIP
					} else {
						return d, TRANS_CONTINUE
					}
				}

			// TRANS_ENTER -----------------------
			case *FuncTypeExpr:
				for i := range n.Params {
					p := &n.Params[i]
					if p.Name == "" || p.Name == blankIdentifier {
						panic("arg name should have been set in initStaticBlocks")
					}
					// The `cur` naming rules are enforced at TRANS_LEAVE below,
					// on the RESOLVED parameter type. They used to live here and
					// test the SPELLING (`p.Type.(*NameExpr).Name == "realm"`),
					// which an alias walked straight past — see there.
				}
				for i := range n.Results {
					r := &n.Results[i]
					if r.Name == blankIdentifier {
						panic("result name should have been set in initStaticBlock")
					}
				}
			}

			// TRANS_ENTER -----------------------
			return n, TRANS_CONTINUE

		// ----------------------------------------
		case TRANS_BLOCK:

			switch n := n.(type) {
			// TRANS_BLOCK -----------------------
			case *BlockStmt:
				pushInitBlock(n, &last, &stack)

			// TRANS_BLOCK -----------------------
			case *ForStmt:
				pushInitBlock(n, &last, &stack)

			// TRANS_BLOCK -----------------------
			case *IfStmt:
				// create faux block to store .Init.
				// the contents are copied onto the case block
				// in the if case below for .Body and .Else.
				// NOTE: similar to *SwitchStmt.
				pushInitBlock(n, &last, &stack)

			// TRANS_BLOCK -----------------------
			case *IfCaseStmt:
				// copies anything declared in the parent if statement.
				pushInitBlockAndCopy(n, &last, &stack)

			// TRANS_BLOCK -----------------------
			case *RangeStmt:
				pushInitBlock(n, &last, &stack)
				// NOTE: preprocess it here, so type can
				// be used to set n.IsMap/IsString and
				// define key/value.
				n.X = preprocessNested(store, last, n.X).(Expr)
				xt := evalStaticTypeOf(store, last, n.X)
				if xt == nil {
					panic("cannot range over nil")
				}

				switch xt.Kind() {
				case MapKind:
					n.IsMap = true
				case StringKind:
					n.IsString = true
				case PointerKind:
					if xt.Elem().Kind() != ArrayKind {
						panic("range iteration over pointer requires array elem type")
					}
					xt = xt.Elem()
					n.IsArrayPtr = true
				case ArrayKind, SliceKind:
				default:
					panic(fmt.Sprintf(
						"range iteration requires map, string, array, slice, or pointer to array; got %s",
						xt.Kind().String(),
					))
				}
				// key value if define.
				if n.Op == DEFINE {
					if xt.Kind() == MapKind {
						if n.Key != nil {
							kt := baseOf(xt).(*MapType).Key
							kn := n.Key.(*NameExpr).Name
							last.Define(kn, anyValue(kt))
						}
						if n.Value != nil {
							vt := baseOf(xt).(*MapType).Value
							vn := n.Value.(*NameExpr).Name
							last.Define(vn, anyValue(vt))
						}
					} else if xt.Kind() == StringKind {
						if n.Key != nil {
							it := IntType
							kn := n.Key.(*NameExpr).Name
							last.Define(kn, anyValue(it))
						}
						if n.Value != nil {
							et := Int32Type
							vn := n.Value.(*NameExpr).Name
							last.Define(vn, anyValue(et))
						}
					} else {
						if n.Key != nil {
							it := IntType
							kn := n.Key.(*NameExpr).Name
							last.Define(kn, anyValue(it))
						}
						if n.Value != nil {
							et := xt.Elem()
							vn := n.Value.(*NameExpr).Name
							last.Define(vn, anyValue(et))
						}
					}
				}

			// TRANS_BLOCK -----------------------
			case *FuncLitExpr:
				// retrieve cached function type.
				ft := evalStaticType(store, last, &n.Type).(*FuncType)
				if n.GetAttribute(ATTR_PREPROCESS_SKIPPED) == AttrPreprocessFuncLitExpr {
					// This preprocessing was initiated by predefineRecursively().
					// When predefined from a package/file, the dependant names may
					// be declared out of order, so preprocessing the body of
					// function literals is not performed.  When predefined from
					// within a function body, the depdent names must already be
					// declared, so preprocessing is not skipped.
					//
					// NOTE: Machine still needs the attribute later for evalStatic*.
					// Clear it @ initStaticBlocks.
					// n.DelAttribute(ATTR_PREPROCESS_SKIPPED)
					for _, p := range ns {
						// Prevent parents from being marked as attr
						// preprocessed.  Be not concerned about any inner
						// Preprocess() calls for newly constructed nodes:
						// either this node will be inside it, in which case it
						// too will be marked incomplete, or, it won't be
						// inside it, in which case it will complete.
						p.SetAttribute(ATTR_PREPROCESS_INCOMPLETE, true)
					}
					// n.SetAttribute(ATTR_PREPROCESS_INCOMPLETE, true)
					return n, TRANS_SKIP
				}
				// a crossing function can only be declared in a realm
				// (or, as a carve-out, in any *_test.gno file so p/ tests
				// can declare `TestXxx(cur realm, t *testing.T)` to drive
				// migrated methods).
				if ft.IsCrossing() && !crossingAllowed(ctx, n) {
					panic(fmt.Sprintf("crossing function literal (realm first argument) declared in non-realm package: %v", n))
				}
				// push func body block.
				pushInitBlock(n, &last, &stack)
				// define parameters in new block.
				for i, p := range ft.Params {
					last.Define(p.Name, anyValue(p.Type))
					n.Type.Params[i].Path = n.GetPathForName(nil, p.Name)
				}
				// define results in new block.
				for i, rf := range ft.Results {
					name := rf.Name
					last.Define(name, anyValue(rf.Type))
					n.Type.Results[i].Path = n.GetPathForName(nil, name)
				}

			// TRANS_BLOCK -----------------------
			case *SwitchStmt:
				// create faux block to store .Init/.Varname.
				// the contents are copied onto the case block
				// in the switch case below for switch cases.
				// NOTE: similar to *IfStmt, but with the major
				// difference that each clause block may have
				// different number of values.
				// To support the .Init statement and for
				// conceptual simplicity, we create a block in
				// OpExec.SwitchStmt, but since we don't initially
				// know which clause will match, we expand the
				// block once a clause has matched.
				pushInitBlock(n, &last, &stack)

			// TRANS_BLOCK -----------------------
			case *SwitchClauseStmt:
				// copies anything declared in ss.Init.
				pushInitBlockAndCopy(n, &last, &stack)
				// parent switch statement.
				ss := ns[len(ns)-1].(*SwitchStmt)
				// the type switch variable sits in the slot right after
				// the copies, and is defined once per clause with the
				// type that clause narrows the tag to.
				defineSwitchVar := func(t Type) {
					csb := last.GetStaticBlock()
					csb.defineFauxCopy(
						csb.numFauxCopiedNames(), ss.VarName, anyValue(t))
				}
				if ss.IsTypeSwitch {
					if len(n.Cases) == 0 {
						// evaluate default case.
						if ss.VarName != "" {
							// The type is the tag type.
							tt := evalStaticTypeOf(store, last, ss.X)
							defineSwitchVar(tt)
						}
					} else {
						// evaluate case types.
						for i, cx := range n.Cases {
							cx = preprocessNested(
								store, last, cx).(Expr)
							var ct Type
							if cxx, ok := cx.(*ConstExpr); ok {
								if cxx.IsUndefined() {
									// TODO: shouldn't cxx.T be TypeType?
									// Don't change cxx.GetType() for defensiveness.
									ct = nil
								} else {
									ct = cxx.GetType()
								}
							} else {
								ct = evalStaticType(store, last, cx)
							}
							n.Cases[i] = toConstTypeExpr(last, cx, ct)
							// maybe type-switch def.
							if ss.VarName != "" {
								if len(n.Cases) == 1 && ct != nil {
									// If there is only 1 case, the
									// define applies with type.
									// (re-definition).
									defineSwitchVar(ct)
								} else {
									// If there are 2 or more
									// cases, or the sole case is nil,
									// the type is the tag type.
									tt := evalStaticTypeOf(store, last, ss.X)
									defineSwitchVar(tt)
								}
							}
						}
					}
				} else {
					// evaluate tag type
					tt := evalStaticTypeOf(store, last, ss.X)
					// check or convert case types to tt.
					for i, cx := range n.Cases {
						cx = preprocessNested(
							store, last, cx).(Expr)
						checkOrConvertType(store, last, n, &cx, tt) // #nosec G601
						n.Cases[i] = cx
					}
				}

			// TRANS_BLOCK -----------------------
			case *FuncDecl:
				// retrieve cached function type.
				// the type and receiver are already set in predefineRecursively.
				ft := getType(&n.Type).(*FuncType)
				// a crossing function can only be declared in a realm
				// (or, as a carve-out, in any *_test.gno file so p/ tests
				// can declare `TestXxx(cur realm, t *testing.T)` to drive
				// migrated methods).
				if ft.IsCrossing() && !crossingAllowed(ctx, n) {
					panic(fmt.Sprintf("crossing function (realm first argument) declared in non-realm package: %v", n))
				}
				// push func body block.
				pushInitBlock(n, &last, &stack)
				// define receiver in new block, if method.
				if n.IsMethod {
					name := n.Recv.Name
					if name != "" {
						rft := getType(&n.Recv).(FieldType)
						rt := rft.Type
						last.Define(name, anyValue(rt))
						n.Recv.Path = n.GetPathForName(nil, name)
					}
				}
				// define parameters in new block.
				for i, p := range ft.Params {
					last.Define(p.Name, anyValue(p.Type))
					n.Type.Params[i].Path = n.GetPathForName(nil, p.Name)
				}
				// define results in new block.
				for i, rf := range ft.Results {
					name := rf.Name
					last.Define(name, anyValue(rf.Type))
					n.Type.Results[i].Path = n.GetPathForName(nil, name)
				}
				// functions that don't return a value do not need termination analysis
				// functions that are externally defined or builtin implemented in the vm can't be analysed
				if len(ft.Results) > 0 && ctxpn.PkgPath != uversePkgPath && n.Body != nil {
					errs := Analyze(n)
					if len(errs) > 0 {
						panic(fmt.Sprintf("%+v\n", errs))
					}
				}
			// TRANS_BLOCK -----------------------
			case *FileNode:
				// only for imports.
				pushInitBlock(n, &last, &stack)
				{
					// Supports out-of-order declarations.
					//
					// Machine entry points call PredefineFileSet
					// first, so anything tryPredefine handled
					// already has ATTR_PREDEFINED set and these
					// loops just skip it. The predefine fallback
					// stays for callers that invoke Preprocess
					// directly.
					//
					// This must run after pushInitBlock above,
					// otherwise it would happen at
					// *FileNode:ENTER.

					// Predefine all import decls.
					for i := range n.Decls {
						d := n.Decls[i]
						switch d.(type) {
						case *ImportDecl:
							if d.GetAttribute(ATTR_PREDEFINED) == true {
								// skip declarations already
								// predefined (e.g. through
								// recursion for a dependent)
							} else {
								// recursively predefine
								// dependencies.
								predefineRecursively(store, n, d)
								n.Decls[i] = d
							}
						}
					}
					// Predefine all type decls.
					for i := range n.Decls {
						d := n.Decls[i]
						switch d.(type) {
						case *TypeDecl:
							if d.GetAttribute(ATTR_PREDEFINED) == true {
								// skip declarations already
								// predefined (e.g. through
								// recursion for a dependent)
							} else {
								// recursively predefine
								// dependencies.
								predefineRecursively(store, n, d)
								n.Decls[i] = d
							}
						}
					}
					// Then, predefine all func/method decls.
					for i := range n.Decls {
						d := n.Decls[i]
						switch d.(type) {
						case *FuncDecl:
							if d.GetAttribute(ATTR_PREDEFINED) == true {
								// skip declarations already
								// predefined (e.g. through
								// recursion for a dependent)
							} else {
								// recursively predefine
								// dependencies.
								predefineRecursively(store, n, d)
								n.Decls[i] = d
							}
						}
					}
					// Finally, predefine other decls and
					// preprocess ValueDecls..
					for i := range n.Decls {
						d := n.Decls[i]
						if d.GetAttribute(ATTR_PREDEFINED) == true {
							// skip declarations already
							// predefined (e.g. through
							// recursion for a dependent)
						} else {
							// recursively predefine
							// dependencies.
							predefineRecursively(store, n, d)
							n.Decls[i] = d
						}
					}
				}

			// TRANS_BLOCK -----------------------
			default:
				panic("should not happen")
			}
			return n, TRANS_CONTINUE

		// ----------------------------------------
		case TRANS_BLOCK2:

			// The main TRANS_BLOCK2 switch.
			switch n := n.(type) {
			// TRANS_BLOCK2 -----------------------
			case *SwitchStmt:

				// NOTE: TRANS_BLOCK2 ensures after .Init.
				// Preprocess and convert tag if const.
				if n.X != nil {
					n.X = preprocessNested(store, last, n.X).(Expr)
					convertIfConst(store, last, n, n.X)
				}
			}
			return n, TRANS_CONTINUE

		// ----------------------------------------
		case TRANS_LEAVE:
			// mark as preprocessed so that it can be used
			// in evalStaticType(store,).
			setPreprocessed(n)

			// Defer pop block from stack.
			// NOTE: DO NOT USE TRANS_SKIP WITHIN BLOCK
			// NODES, AS TRANS_LEAVE WILL BE SKIPPED; OR
			// POP BLOCK YOURSELF.
			defer func() {
				switch n.(type) {
				case BlockNode:
					stack = stack[:len(stack)-1]
					last = stack[len(stack)-1]
				}
			}()

			// While leaving nodes w/ TRANS_COMPOSITE_TYPE,
			// (regardless of whether name or literal), any elided
			// type names are inserted. (This works because the
			// transcriber leaves the composite type before
			// entering the kv elements.)
			defer func() {
				switch ftype {
				// TRANS_LEAVE (deferred)---------
				case TRANS_COMPOSITE_TYPE:
					// fill elided element composite lit type exprs
					clx := ns[len(ns)-1].(*CompositeLitExpr)
					// get or evaluate composite type.
					clt := evalStaticType(store, last, n.(Expr))
					// elide composite lit element (nested) composite types.
					elideCompositeElements(last, clx, clt)
				}
			}()

			// The main TRANS_LEAVE switch.
			switch n := n.(type) {
			// TRANS_LEAVE -----------------------
			case *NameExpr:
				if isBlankIdentifier(n) {
					switch ftype {
					case TRANS_ASSIGN_LHS, TRANS_RANGE_KEY, TRANS_RANGE_VALUE, TRANS_VAR_NAME:
						// can use _ as value or type in these contexts
					default:
						panic("cannot use _ as value or type")
					}
				}
				// Validity: check that name isn't reserved.
				if isReservedName(n.Name) {
					panic(fmt.Sprintf(
						"should not happen: name %q is reserved", n.Name))
				}
				// Special case if struct composite key.
				if ftype == TRANS_COMPOSITE_KEY {
					clx := ns[len(ns)-1].(*CompositeLitExpr)
					clt := evalStaticType(store, last, clx.Type)
					switch bt := baseOf(clt).(type) {
					case *StructType:
						// Struct keys are field names, not variable
						// references, so undo any ".loopvar" rename applied
						// by the earlier loop-var pass (which cannot yet
						// distinguish struct keys from map/array/slice keys
						// referencing an enclosing loop variable).
						fname := strings.TrimSuffix(string(n.Name), ".loopvar")
						n.Name = Name(fname)
						n.Path = bt.GetPathForName(n.Name)
						// Check for unexported fields from external packages.
						if !isUpper(fname) && bt.PkgPath != ctxpn.PkgPath {
							panic(fmt.Sprintf(
								"cannot refer to unexported field %s in struct literal of type %s",
								fname, clt.String()))
						}
						return n, TRANS_CONTINUE
					case *ArrayType, *SliceType:
						fillNameExprPath(last, n, false)
						if last.GetIsConstAt(store, n.Path) {
							cx := evalConst(store, last, n)
							return cx, TRANS_CONTINUE
						}
						panic("slice/array literals may not contain non-const keys")
					}
				}
				// specific and general cases
				switch n.Name {
				case blankIdentifier:
					n.Path = NewValuePathBlock(0, 0, blankIdentifier)
					return n, TRANS_CONTINUE
				case iotaIdentifier:
					pd := lastDecl(ns)
					valueDecl, ok := pd.(*ValueDecl)
					if !ok || !valueDecl.Const {
						panic("cannot use iota outside constant declaration")
					}

					io := pd.GetAttribute(ATTR_IOTA).(int)
					cx := constUntypedBigint(n, int64(io))
					return cx, TRANS_CONTINUE
				case ".cur":
					// special name that is defined in uverse as undefined,
					// but should not be statically evaluated.
					// (will be replaced TRANS_LEAVE *CallExpr).
					return n, TRANS_CONTINUE
				case ".origin":
					// special name for compiler-synthesized chain-root cross
					// calls (keeper.go's MsgCall dispatch). Only valid as the
					// first arg of a crossing call; at TRANS_LEAVE the outer
					// call substitutes the with-cross AST shape (Args[0]=nil,
					// WithCross=true) so runtime routes through
					// installCrossingCur → buildOriginRealm to mint an
					// EOA-origin cur. The dot prefix makes `.origin`
					// unparseable from user source; only post-parse AST
					// injection (gno.Nx(".origin")) can introduce it.
					if ftype != TRANS_CALL_ARG || index != 0 {
						panic(".origin can only be used as the first argument to a crossing function")
					}
					return n, TRANS_CONTINUE
				case nilStr:
					// nil will be converted to
					// typed-nils when appropriate upon
					// leaving the expression nodes that
					// contain nil nodes.
					fallthrough
				default:
					switch ftype {
					case TRANS_ASSIGN_LHS:
						as := ns[len(ns)-1].(*AssignStmt)
						fillNameExprPath(last, n, as.Op == DEFINE)
						return n, TRANS_CONTINUE
					case TRANS_VAR_NAME:
						fillNameExprPath(last, n, true)
						return n, TRANS_CONTINUE
					default:
						fillNameExprPath(last, n, false)
					}
					// If uverse, return a *ConstExpr.
					if n.Path.Depth == 0 { // uverse
						cx := evalConst(store, last, n)
						// built-in functions must be called.
						if !cx.IsUndefined() &&
							cx.T.Kind() == FuncKind &&
							ftype != TRANS_CALL_FUNC {
							panic(fmt.Sprintf(
								"use of builtin %s not in function call",
								n.Name))
						}
						if !cx.IsUndefined() && cx.T.Kind() == TypeKind {
							return toConstTypeExpr(last, n, cx.GetType()), TRANS_CONTINUE
						}
						return cx, TRANS_CONTINUE
					}
					// Is const decl or type decl. Not (import) packages.
					if last.GetIsConstAt(store, n.Path) {
						// n.Name may refer to either
						// a value OR a type. But don't change
						// this behavior, it's reasonable for
						// a name to be a value by default.
						cx := evalConst(store, last, n)
						/*
							if !cx.IsUndefined() && cx.T.Kind() == TypeKind && ftype == TRANS_TYPE_TYPE {
								return toConstTypeExpr(last, n, cx.GetType()), TRANS_CONTINUE
							}
						*/
						return cx, TRANS_CONTINUE
					}
					// Special handling of packages
					nt := evalStaticTypeOf(store, last, n)
					if nt == nil {
						// this is fine, e.g. for TRANS_ASSIGN_LHS (define) etc.
					} else if nt.Kind() == FuncKind {
						if ftype != TRANS_CALL_FUNC && n.Path.Type == VPBlock &&
							isDeclaredFuncAt(last.GetBlockNodeForPath(store, n.Path), n.Path.Index) {
							markFuncHandle(n, nt)
						}
					} else if nt.Kind() == PackageKind {
						// If name refers to a package, and this is not in
						// the context of a selector, fail. Packages cannot
						// be used as a value, for go compatibility but also
						// to preserve the security expectation regarding imports.
						if ftype != TRANS_SELECTOR_X {
							panic(fmt.Sprintf(
								"package %s cannot only be referred to in a selector expression",
								n.Name))
						}
						// Remember the package path
						// for codaPackageSelectors().
						pvc := evalConst(store, last, n)
						pv, ok := pvc.V.(*PackageValue)
						if !ok {
							panic(fmt.Sprintf(
								"missing package %s",
								n.String()))
						}
						pref := RefValueFromPackage(pv)
						n.SetAttribute(ATTR_PACKAGE_REF, pref)
						n.SetAttribute(ATTR_PACKAGE_PATH, pv.PkgPath)
					}
				}

			// TRANS_LEAVE -----------------------
			case *BasicLitExpr:
				// Replace with *ConstExpr.
				cx := evalConst(store, last, n)
				return cx, TRANS_CONTINUE

			// TRANS_LEAVE -----------------------
			case *BinaryExpr:
				lt := evalStaticTypeOf(store, last, n.Left)
				rt := evalStaticTypeOf(store, last, n.Right)

				lcx, lic := n.Left.(*ConstExpr)
				rcx, ric := n.Right.(*ConstExpr)

				if debug {
					debug.Printf("TRANS_LEAVE, BinaryExpr, OP: %v, lx: %v, rx: %v, lt: %v, rt: %v, isLeftConstExpr: %v, isRightConstExpr %v, isLeftUntyped: %v, isRightUntyped: %v \n", n.Op, n.Left, n.Right, lt, rt, lic, ric, isUntyped(lt), isUntyped(rt))
				}
				// Shift case.
				if n.Op == SHL || n.Op == SHR {
					n.assertShiftExprCompatible1(store, last, lt, rt)
					if baseOf(rt) != UintType {
						// convert n.Right to (gno) uint type,
						rn := Expr(Call("uint", n.Right))
						// reset/create n2 to preprocess right child.
						n2 := &BinaryExpr{
							Left:  n.Left,
							Op:    n.Op,
							Right: rn,
						}
						// Mark the uint() conversion as a shift RHS so
						// doOpCall can assert non-negative at runtime.
						n2.Right.SetAttribute(ATTR_SHIFT_RHS, true)
						resn := preprocessNested(store, last, n2)
						return resn, TRANS_CONTINUE
					}

					// Then, evaluate the expression.
					if lic && ric {
						cx := evalConst(store, last, n)
						return cx, TRANS_CONTINUE
					}
					return n, TRANS_CONTINUE
				}

				// General cases.
				n.AssertCompatible(store, lt, rt) // check compatibility against binaryExprs other than shift expr
				if lic {
					if ric {
						// Left const, Right const ----------------------
						// Replace with *ConstExpr if const operands.
						//
						// First, convert untyped as necessary.
						// If either is interface type no conversion is required.
						if (lt == nil || lt.Kind() != InterfaceKind) &&
							(rt == nil || rt.Kind() != InterfaceKind) {
							if !shouldSwapOnSpecificity(lcx.T, rcx.T) {
								// convert n.Left to right type.
								checkOrConvertType(store, last, n, &n.Left, rt)
							} else {
								// convert n.Right to left type.
								checkOrConvertType(store, last, n, &n.Right, lt)
							}
						}
						// Then, evaluate the expression.
						cx := evalConst(store, last, n)
						return cx, TRANS_CONTINUE
					} else if isUntyped(lcx.T) {
						if !isUntyped(rt) { // right is typed
							checkOrConvertType(store, last, n, &n.Left, rt)
						} else if n.Op == EQL || n.Op == NEQ {
							// both untyped.
							// no push context type to == != expr.
							// fall through to default type of left or right.
							dt := defaultTypeOf(rt)
							if shouldSwapOnSpecificity(lt, rt) {
								dt = defaultTypeOf(lt)
							}
							checkOrConvertType(store, last, n, &n.Right, dt)
							checkOrConvertType(store, last, n, &n.Left, dt)
						}
					} else if lcx.T == nil { // LHS is nil.
						// convert n.Left to typed-nil type.
						checkOrConvertType(store, last, n, &n.Left, rt)
					} else {
						if isUntyped(rt) {
							checkOrConvertType(store, last, n, &n.Right, lt)
						}
					}
				} else if ric { // right is const, left is not
					if isUntyped(rcx.T) {
						if !isUntyped(lt) { // left is typed non-const, right is untyped const.
							checkOrConvertType(store, last, n, &n.Right, lt)
						} else if n.Op == EQL || n.Op == NEQ { // both untyped.
							// both untyped.
							// no push context type to == != expr.
							// fall through to default type of left or right.
							dt := defaultTypeOf(rt)
							if shouldSwapOnSpecificity(lt, rt) {
								dt = defaultTypeOf(lt)
							}
							checkOrConvertType(store, last, n, &n.Right, dt)
							checkOrConvertType(store, last, n, &n.Left, dt)
						}
					} else if rcx.T == nil { // RHS is nil
						// refer to tests/files/types/eql_0f20.gno
						checkOrConvertType(store, last, n, &n.Right, lt)
					} else if isUntyped(lt) { // left is not const, right is typed const
						checkOrConvertType(store, last, n, &n.Left, rt)
					}
				} else {
					// Left not const, Right not const ------------------
					// non-shift non-const binary operator.
					liu, riu := isUntyped(lt), isUntyped(rt)
					if liu {
						if riu {
							if lt.TypeID() != rt.TypeID() {
								panic(fmt.Sprintf(
									"incompatible types in binary expression: %v %v %v",
									lt.TypeID(), n.Op, rt.TypeID()))
							}
							// convert untyped to typed
							checkOrConvertType(store, last, n, &n.Left, defaultTypeOf(lt))
							checkOrConvertType(store, last, n, &n.Right, defaultTypeOf(rt))
						} else { // left untyped, right typed
							checkOrConvertType(store, last, n, &n.Left, rt)
						}
					} else if riu { // left typed, right untyped
						checkOrConvertType(store, last, n, &n.Right, lt)
					} else { // both typed, refer to 0a1g.gno
						if !shouldSwapOnSpecificity(lt, rt) {
							checkOrConvertType(store, last, n, &n.Left, rt)
						} else {
							checkOrConvertType(store, last, n, &n.Right, lt)
						}
					}
				}
			// TRANS_LEAVE -----------------------
			case *CallExpr:
				// Func type evaluation.
				nft := evalStaticTypeOf(store, last, n.Func)
				switch bnft := baseOf(nft).(type) {
				case *TypeType:
					// Not a func type, but a type conversion.
					if len(n.Args) != 1 {
						panic("type conversion requires single argument")
					}
					n.NumArgs = 1
					arg0 := n.Args[0]
					ct := evalStaticType(store, last, n.Func)
					at := evalStaticTypeOf(store, last, n.Args[0])

					// OPTIMIZATION: Skip redundant type conversions when source and target types are identical
					if at != nil && ct.TypeID() == at.TypeID() && !isUntyped(at) {
						n.SetAttribute(ATTR_TYPEOF_VALUE, ct)
						return n.Args[0], TRANS_CONTINUE
					}

					//----------------------------------------
					// LEAVE (TYPE) CALL EXPR CONST/BINARY/UNARY CASES:
					//----------------------------------------

					// Special case for const value conversions.
					var constConverted bool
					switch arg0 := arg0.(type) {
					case *ConstExpr:
						// As a special case, if a decimal cannot
						// be represented as an integer, it cannot be converted to one,
						// and the error is handled here.
						// Out of bounds errors are usually handled during evalConst().
						if isWhole(ct) {
							if bd, ok := arg0.TypedValue.V.(BigdecValue); ok {
								if !bd.IsInt() {
									panic(fmt.Sprintf(
										"cannot convert %s to integer type",
										arg0))
								}
							}
							if isNumeric(at) {
								convertConst(store, last, n, arg0, ct)
								constConverted = true
							}
						} else if ct.Kind() == Float32Kind || ct.Kind() == Float64Kind {
							// Convert float-valued and untyped-int constants
							// directly to the target type: constant conversion
							// has no signed zero, so an underflowing constant
							// rounds to +0, unlike the machine's runtime
							// narrowing; and an untyped int may exceed int64
							// (e.g. float64(1<<100)) yet be representable in
							// the float target, so it must not take the
							// default-type (int) path below.
							switch at.Kind() {
							case BigintKind, BigdecKind, Float32Kind, Float64Kind:
								convertConst(store, last, n, arg0, ct)
								constConverted = true
							}
						} else if ct.Kind() == SliceKind {
							switch ct.Elem().Kind() {
							case Uint8Kind, Int32Kind:
								// The inverse conversion is handled later, see "[]byte/rune CASE".
								// The conversion is legal, set the target type.
								n.SetAttribute(ATTR_TYPEOF_VALUE, ct)
								return n, TRANS_CONTINUE
							}
						}
						// (const) untyped decimal -> float64.
						// (const) untyped bigint -> int.
						if !constConverted {
							convertConst(store, last, n, arg0, nil)
						}

						// check legal type for nil
						if arg0.IsUndefined() {
							switch ct.Kind() { // special case for nil conversion check.
							case SliceKind, PointerKind, FuncKind, MapKind, InterfaceKind:
								convertConst(store, last, n, arg0, ct)
							default:
								panic(fmt.Sprintf(
									"cannot convert %v to %v",
									arg0, ct.Kind()))
							}
						}

						// A constant converted to an interface must satisfy it, just as a
						// non-constant operand does in the interface case below. In
						// particular, this enforces realm's hidden seal marker before the
						// expression is relabelled with the interface type.
						if _, ctIsIface := baseOf(ct).(*InterfaceType); ctIsIface {
							mustAssignableTo(store, n, at, ct)
						}

						// evaluate the new expression.
						cx := evalConst(store, last, n)
						// The conversion is legal, set the target type.
						// Though cx may be undefined if ct is interface,
						// the ATTR_TYPEOF_VALUE is still interface.
						cx.SetAttribute(ATTR_TYPEOF_VALUE, ct)
						return cx, TRANS_CONTINUE
					case *BinaryExpr:
						// special case to evaluate type of binaryExpr/UnaryExpr which has untyped shift nested.
						if isUntyped(at) {
							switch arg0.Op {
							case EQL, NEQ, LSS, GTR, LEQ, GEQ:
								mustAssignableTo(store, n, at, ct)
							default:
								checkOrConvertType(store, last, n, &n.Args[0], ct)
							}
							// The conversion is legal, set the target type.
							n.SetAttribute(ATTR_TYPEOF_VALUE, ct)
							return n, TRANS_CONTINUE
						}
						// continue...
					case *UnaryExpr:
						if isUntyped(at) {
							checkOrConvertType(store, last, n, &n.Args[0], ct)
							// The conversion is legal, set the target type.
							n.SetAttribute(ATTR_TYPEOF_VALUE, ct)
							return n, TRANS_CONTINUE
						}
						// continue...
					} // escapes...

					//----------------------------------------
					// LEAVE (TYPE) CALL EXPR INTERFACE CASES:
					// (when either is an interface)
					//----------------------------------------

					ctBase := baseOf(ct)
					atBase := baseOf(at)
					_, ctIface := ctBase.(*InterfaceType)
					_, atIface := atBase.(*InterfaceType)
					if ctIface {
						// e.g. <iface type>(...)
						mustAssignableTo(store, n, at, ct)
						// The conversion is legal, set the target type.
						n.SetAttribute(ATTR_TYPEOF_VALUE, ct)
						return n, TRANS_CONTINUE
					} else if atIface {
						// e.g. <concrete type>(<iface type>)
						panic(fmt.Sprintf("cannot convert %v to %v: need type assertion",
							at.TypeID(), ct.TypeID()))
					} // no escape.

					//----------------------------------------
					// LEAVE (TYPE) CALL EXPR NUMERIC CASE:
					//----------------------------------------

					if ctBase == StringType && isWhole(atBase) {
						// The conversion is legal, set the target type.
						n.SetAttribute(ATTR_TYPEOF_VALUE, ct)
						return n, TRANS_CONTINUE
					}
					if isNumeric(ctBase) {
						if isNumeric(atBase) {
							// The conversion is legal, set the target type.
							n.SetAttribute(ATTR_TYPEOF_VALUE, ct)
							return n, TRANS_CONTINUE
						} else {
							panic(fmt.Sprintf("cannot convert %v to %v: non-numeric to numeric",
								at, ct))
						}
					} else {
						if isNumeric(atBase) {
							panic(fmt.Sprintf("cannot convert %v to %v: non-numeric to numeric",
								at, ct))
						}
					} // escapes...

					//----------------------------------------
					// LEAVE (TYPE) CALL EXPR []byte/rune CASE:
					//----------------------------------------

					if ast, ok := atBase.(*SliceType); ok {
						switch ast.Elem().Kind() {
						case Uint8Kind, Int32Kind:
							if ct.Kind() == StringKind {
								// The conversion is legal, set the target type.
								n.SetAttribute(ATTR_TYPEOF_VALUE, ct)
								return n, TRANS_CONTINUE
							}
						default: // continue...
						}
					} else if cst, ok := ctBase.(*SliceType); ok {
						switch cst.Elem().Kind() {
						case Uint8Kind, Int32Kind:
							if at.Kind() == StringKind {
								// The conversion is legal, set the target type.
								n.SetAttribute(ATTR_TYPEOF_VALUE, ct)
								return n, TRANS_CONTINUE
							}
						default: // continue...
						}
					} // escapes...

					//----------------------------------------
					// LEAVE (TYPE) CALL EXPR POINTER CASE:
					// (*Foo)(&Bar{}} is legal, but only one level.
					//----------------------------------------

					if apt, ok := atBase.(*PointerType); ok {
						if cpt, ok := ctBase.(*PointerType); ok {
							if baseOf(apt.Elem()).TypeID() != baseOf(cpt.Elem()).TypeID() {
								panic(fmt.Sprintf("cannot convert %v (of type %v) to type %v",
									arg0, at, ct))
							} else {
								// The conversion is legal, set the target type.
								n.SetAttribute(ATTR_TYPEOF_VALUE, ct)
								return n, TRANS_CONTINUE
							}
						}
					}

					//----------------------------------------
					// LEAVE (TYPE) CALL EXPR GENERAL CASE:
					//----------------------------------------

					if ctBase.TypeID() != atBase.TypeID() {
						panic(fmt.Sprintf("cannot convert %v (of type %v) to type %v",
							arg0, at, ct))
					}

					// The conversion is legal, set the target type.
					n.SetAttribute(ATTR_TYPEOF_VALUE, ct)
					return n, TRANS_CONTINUE

				case *FuncType:
					//----------------------------------------
					// LEAVE (FUNC) CALL EXPR SPECIAL CASES:
					//----------------------------------------

					if namedCallee(store, last, n.Func) {
						n.SetAttribute(ATTR_NAMED_CALLEE, true)
					}

					// NOTE: these appear to be actually special cases in go.
					// In general, a string is not assignable to []bytes
					// without conversion.
					var fv *FuncValue
					if cx, ok := n.Func.(*ConstExpr); ok {
						fv = cx.GetFunc()
					}
					if fv != nil && fv.PkgPath == uversePkgPath {
						switch fv.Name {
						case "len", "cap":
							// As in Go, a deferred len or cap is refused:
							// its result has nowhere to go.
							if ftype == TRANS_DEFER_CALL {
								panic("defer discards result of " + fv.Name)
							}
							// As in Go, len and cap of an array, or of a
							// pointer to one, are constant when the operand
							// holds no call, and the operand is then not
							// evaluated. For an array this also spares the
							// copy of the whole array a call would pass.
							if len(n.Args) == 1 && !n.Varg {
								if _, ok := arrayOrPtrToArray(evalStaticTypeOf(store, last, n.Args[0])); ok && !hasCallOrFuncLit(store, last, n.Args[0]) {
									return evalConst(store, last, n), TRANS_CONTINUE
								}
							}
						case "append":
							if n.Varg && len(n.Args) == 2 {
								// If the second argument is a string,
								// convert to byteslice.
								args1 := n.Args[1]
								if evalStaticTypeOf(store, last, args1).Kind() == StringKind {
									fn, err := last.GetFuncNodeForExpr(store, n.Func)
									if err != nil {
										panic(fmt.Errorf("unexpected: %w", err))
									}
									ftx := fn.GetFuncTypeExpr()
									etx := ftx.Params[1].Type
									bsx := toConstTypeExpr(last, etx, gByteSliceType)
									args1 = Call(bsx, args1)
									args1 = preprocess1(store, last, args1).(Expr)
									n.Args[1] = args1
								}
							} else {
								var tx *constTypeExpr // array type expr, lazily initialized
								// Another special case for append: adding untyped constants.
								// They must be converted to the array type for consistency.
								for i, arg := range n.Args[1:] {
									if _, ok := arg.(*ConstExpr); !ok {
										// Consider only constant expressions.
										continue
									}
									if t1 := evalStaticTypeOf(store, last, arg); t1 != nil && !isUntyped(t1) {
										// Consider only untyped values (including nil).
										continue
									}
									if tx == nil {
										// Get the array type from the first argument.
										s0 := evalStaticTypeOf(store, last, n.Args[0])
										tx = toConstTypeExpr(last, arg, s0.Elem())
									}
									// Convert to the array type.
									// NOTE: append([]<iface>{}, nil) remains nil arg.
									arg1 := Call(tx, arg)
									n.Args[i+1] = preprocessNested(nil, last, arg1).(Expr)
								}
							}
						case "copy":
							if len(n.Args) == 2 {
								// If the second argument is a string,
								// convert to byteslice.
								args1 := n.Args[1]
								if evalStaticTypeOf(store, last, args1).Kind() == StringKind {
									bsx := toConstTypeExpr(last, args1, gByteSliceType)
									args1 = Call(bsx, args1)
									args1 = preprocess1(store, last, args1).(Expr)
									n.Args[1] = args1
								}
							}
						case "make":
							// Self-contained handling for make() builtin.
							// Validate argument count based on target type,
							// check size arguments are integers, resolve generics,
							// then skip the general case via TRANS_CONTINUE.
							// NOTE: If the general *FuncType call-expr path below changes
							// (e.g. embedded-call expansion, generic Specify semantics, or
							// checkOrConvertType behaviour), this block may need updating.
							ft := bnft
							n.NumArgs = countNumArgs(store, last, n)

							if n.Varg {
								panic("make does not accept variadic spread (...)")
							}
							if len(n.Args) == 0 {
								panic("missing argument to make")
							}

							// Validate arg count per target type.
							tt := evalStaticType(store, last, n.Args[0])
							switch baseOf(tt).(type) {
							case *SliceType:
								if len(n.Args) < 2 || len(n.Args) > 3 {
									panic(fmt.Sprintf(
										"invalid operation: make(%s) expects 2 or 3 arguments; found %d",
										tt, len(n.Args)))
								}
							case *MapType:
								if len(n.Args) > 2 {
									panic(fmt.Sprintf(
										"invalid operation: make(%s) expects 1 or 2 arguments; found %d",
										tt, len(n.Args)))
								}
							case *ChanType:
								panic("channel type is not yet supported")
							default:
								panic(fmt.Sprintf(
									"invalid argument: cannot make %s; type must be slice, map", tt))
							}

							// Reject negative constant size arguments (len, cap, hint).
							// Skip n.Args[0] which is the type argument.
							for _, arg := range n.Args[1:] {
								if cx, ok := arg.(*ConstExpr); ok {
									tv := cx.TypedValue
									if tv.T == nil || !isNumeric(tv.T) {
										panic(fmt.Sprintf(
											"cannot use %v as type int in argument to make", tv))
									}
									if tv.Sign() < 0 {
										panic(fmt.Sprintf(
											"invalid argument: index %v must not be negative", tv))
									}
								}
							}

							// Specify function param/result generics.
							argTVs := evalStaticTypedValues(store, last, n.Args...)
							isVarg := n.Varg
							sft := ft.Specify(store, n, argTVs, isVarg)
							spts := sft.Params
							srts := FieldTypeList(sft.Results).Types()

							// Update func attributes with specified types.
							n.Func.SetAttribute(ATTR_TYPEOF_VALUE, sft)
							cx := n.Func.(*ConstExpr)
							fv2 := cx.V.(*FuncValue).Copy(store.GetAllocator())
							fv2.Type = sft
							cx.T = sft
							cx.V = fv2
							n.SetAttribute(ATTR_TYPEOF_VALUE, &tupleType{Elts: srts})

							// Type-check arguments.
							// First arg is the type -- check against resolved param type.
							checkOrConvertType(store, last, n, &n.Args[0], spts[0].Type)

							// make's variadic params are declared as Vrd(AnyT()), so untyped
							// constants won't be automatically coerced to int; enforce it here.
							for i := 1; i < len(n.Args); i++ {
								expectedType := spts[len(spts)-1].Type.Elem()
								at := evalStaticTypeOf(store, last, n.Args[i])
								switch {
								case isUntyped(at):
									expectedType = IntType
								case !isInteger(at):
									panic(fmt.Sprintf(
										"invalid argument: index %v (variable of type %v) must be integer",
										n.Args[i], at))
								}
								checkOrConvertType(store, last, n, &n.Args[i], expectedType)
							}

							// For slices with 3 args, check len <= cap when both are constants.
							if _, ok := baseOf(tt).(*SliceType); ok && len(n.Args) == 3 {
								lcx, lOk := n.Args[1].(*ConstExpr)
								ccx, cOk := n.Args[2].(*ConstExpr)
								if lOk && cOk {
									if lcx.TypedValue.GetInt() > ccx.TypedValue.GetInt() {
										panic(fmt.Sprintf(
											"invalid argument: len larger than cap in make(%s)", tt))
									}
								}
							}

							return n, TRANS_CONTINUE
						case "cross":
							// cross(rlm) — the explicit cross-call form.
							// Three constraints, all enforced here:
							//
							//  (a) The argument must be a bare NameExpr (a
							//      realm-typed identifier in scope), not an
							//      arbitrary expression. The Go typechecker
							//      shim narrows to realm type via the
							//      gnobuiltins signature.
							//
							//  (b) cross must appear at Args[0] of a parent
							//      CallExpr (ftype == TRANS_CALL_ARG, index==0).
							//      Statement-level (`x := cross(rlm)`),
							//      non-Args[0] positions (`f(rlm, cross(rlm))`),
							//      and ExprStmt usage are all rejected.
							//
							//  (c) The parent CallExpr's Func must resolve to
							//      a crossing function. cross at Args[0] of
							//      a non-crossing call is rejected.
							//
							// Together these guarantee cross only appears where
							// the outer crossing-call's LEAVE handler will pick
							// it up — preventing the "virtual function" panic
							// or the silent-identity-return paths.
							if len(n.Args) != 1 {
								panic("cross takes exactly one argument: the in-scope realm")
							}
							if _, ok := n.Args[0].(*NameExpr); !ok {
								panic("cross argument must be a bare realm-typed identifier (a name, not an expression)")
							}
							if ftype != TRANS_CALL_ARG || index != 0 {
								panic("cross(rlm) can only be used as the first argument to a crossing-function call")
							}
							pc, ok := ns[len(ns)-1].(*CallExpr)
							if !ok {
								// ftype guarantees parent is a CallExpr; sanity.
								panic("cross(rlm): internal — parent is not a CallExpr")
							}
							// baseOf unwraps DeclaredType to its underlying *FuncType,
							// so named function types (`type Fn func(realm) error`)
							// are recognized as crossing-shape calls.
							pft, _ := baseOf(evalStaticTypeOf(store, last, pc.Func)).(*FuncType)
							if pft == nil || !pft.IsCrossing() {
								panic("cross(rlm) can only be used as the first argument to a crossing-function call")
							}
						case "crossing":
							panic("crossing() is reserved and deprecated")
						case "attach":
							// reserve attach() so we can support it later.
							panic("attach() not yet supported")
						}
					}

					//----------------------------------------
					// LEAVE (FUNC) CALL EXPR GENERAL CASE:
					//----------------------------------------

					ft := bnft
					if ft.IsCrossing() {
						// Special case when ctxpn.PkgPath is "testing",
						// pkg/test/test.gno will pass toConstExpr(Nx(`.cur`), NewConcreteRealm())
						// of the callee function's realm. Normally this isn't possible,
						// as non-realm packages do not have access to `cur`,
						// and you cannot pass `cur` to an external realm anyways.
						if ctxpn.PkgPath == TestingBasePkgPath {
							goto LEAVE_CALL_EXPR_END_CHECK_CROSSING
						}
						// START Check validity of crossing arg n.Args[0].(*NameExpr).
						// TODO: Refactor this out into a function call.
						{
							// a non-crossing call of a crossing function (passing in `cur`) may
							// only happen with a `cur` declared as the first realm argument
							// of a containing function.
							if len(n.Args) == 0 {
								panic(fmt.Sprintf("missing realm argument in calling crossing function call %v (expected cur or cross(rlm))", n))
							}

							// cross(rlm) appears here as a *CallExpr at Args[0]:
							// the inner CallExpr's TRANS_LEAVE (above) has already
							// validated the shape (exactly one NameExpr arg).
							// Leave Args[0] in place — at runtime the inner cross
							// native body validates IsCurrent-strict on rlm and
							// pushes it back unchanged. installCrossingCur peeks
							// that value and uses it as the new cur's prev.
							if inner, ok := n.Args[0].(*CallExpr); ok {
								innerFunc, fnOK := inner.Func.(*ConstExpr)
								if !fnOK || innerFunc.GetFunc() == nil ||
									innerFunc.GetFunc().PkgPath != uversePkgPath ||
									innerFunc.GetFunc().Name != "cross" {
									panic(fmt.Sprintf("only `cur` or `cross(rlm)` allowed as first arg to a crossing function; got call to %v", inner.Func))
								}
								// cross(rlm) form. The inner CallExpr's shape
								// was already validated by the inner TRANS_LEAVE
								// (one bare NameExpr arg). No path resolution
								// needed; the normal eval machinery handles
								// whatever scope rlm comes from (function param,
								// closure capture, threaded helper, etc.).
								n.SetWithCross()
								goto LEAVE_CALL_EXPR_END_CHECK_CROSSING
							}

							nx, ok := n.Args[0].(*NameExpr)
							if !ok || nx.Name != Name("cur") && nx.Name != Name(".cur") && nx.Name != Name(".origin") {
								panic(fmt.Sprintf("only `cur` or `cross(rlm)` are allowed as the first argument to a crossing function but got %s", n.Args[0]))
							}
							switch nx.Name {
							case Name(".origin"):
								// compiler-internal sentinel for chain-root MsgCall
								// synthesis. Lowers to with-cross AST shape so the
								// runtime path (installCrossingCur →
								// buildOriginRealm) mints an
								// EOA-origin cur.
								n.SetWithCross()
								n.Args[0] = constNil(nx)
							case Name(".cur"):
								if _, ok := skipFile(last).(*PackageNode); !ok {
									// .cur should only be used from
									// m.RunMainMaybeCrossing() or m.runFunc(maybeCrossing=true),
									// or as a special case in TestFoo(cur realm, t *testing.T),
									// but in the latter case nx.Name isn't `.cur`, but
									// eval(n.Args[0]).(*ConstExpr) and handled separately above.
									panic(fmt.Sprintf("unexpected context for .cur; wanted last.(*PackageNode), got last.(%T)", last))
								}
								// evaluation was skipped TRANS_LEAVE *NameExpr.
								// PackageNode top — no cross ancestor.
								crlm := NewConcreteRealm(store.GetAllocator(), ctxpn.PkgPath, gOriginRealmTV)
								n.Args[0] = toConstExpr(nx, crlm)
							case Name("cur"): // non-crossing call of a crossing function.
								// Try to check that called function is local.
								// NOTE: We don't necessaryily know statically
								// whether n.Func is a local realm function or external,
								// so this check must also happen at runtime.
								// tryEvalStatic refuses a callee whose evaluation
								// could run code or read changeable state (see
								// isStaticEvalSafe); the runtime check covers those.
								ftv, err := tryEvalStatic(store, ctxpn, last, n.Func)
								if err != nil {
									// Couldn't resolve statically.
									// Defer to the runtime check.
								} else if ftv.IsUndefined() {
									// Interface... what can we do?
								} else if fv := ftv.GetUnboundFunc(); fv != nil {
									// fv == nil: typed-nil crossing func (e.g.
									// `var f func(cur realm); f(cur)`) or a
									// lazy interface bind (no concrete func
									// until call time); fall through, the
									// runtime check covers both.
									if fv.PkgPath != ctxpn.PkgPath {
										panic(fmt.Sprintf(refuseExternalCurDeploy,
											fv.PkgPath, n.Func, ctxpn.PkgPath))
									}
								}
								// Check `cur` directly from parent crossing function's argument.
								dbn := last.GetBlockNodeForPath(store, nx.Path)
								switch dbn := dbn.(type) {
								case *FuncDecl:
									// dft := evalStaticType(store, last, &dbn.Type).(*FuncType)
									dft := getType(&dbn.Type).(*FuncType)
									if !dft.IsCrossing() {
										panic("only the `cur` argument of a containing crossing function maybe passed by cross-call")
									}
									// at this point we know that `cur` is from a containing crossing function.
									// NOT also tested by name: a crossing function may
									// bind its first realm parameter as `_`, and master
									// accepts a local `cur` threaded from one, so a
									// stored package may carry that shape and this runs
									// again at node boot. The gate refuses the
									// declaration for new source instead.
									// NOTE: TRANS_ENTER *FuncTypeExpr ensures that `cur realm` is the first
									// argument of the crossing function.
								case *FuncLitExpr:
									// dft := evalStaticType(store, last, &dbn.Type).(*FuncType)
									dft := getType(&dbn.Type).(*FuncType)
									if !dft.IsCrossing() {
										panic("only the `cur` argument of a containing crossing function maybe passed by cross-call")
									}
									// at this point we know that `cur` is from a containing crossing function.
									// NOT also tested by name: a crossing function may
									// bind its first realm parameter as `_`, and master
									// accepts a local `cur` threaded from one, so a
									// stored package may carry that shape and this runs
									// again at node boot. The gate refuses the
									// declaration for new source instead.
									// NOTE: TRANS_ENTER *FuncTypeExpr ensures that `cur realm` is the first
									// argument of the crossing function.
								default:
									panic("only the `cur` argument of a containing crossing function maybe passed by cross-call")
								}
								// NOTE: closure-captured cur is allowed here. With pointer-
								// receiver .grealm methods preserving HIV through dispatch
								// (see DefineNativePtrMethod), and persistence refusing realm
								// values (refusePersistHIV), a captured cur cannot
								// outlive its originating frame across txs. Within a single
								// tx, the captured cur is a valid handle to its frame's
								// authority — runtime semantics of pkg.Fn(cur, ...) flow
								// the captured value through installCrossingCur as the
								// new cur's prev.
							default:
								panic("should not happen")
							} // END Check validity of crossing arg n.Args[0].(*NameExpr).
						}
					LEAVE_CALL_EXPR_END_CHECK_CROSSING:
						// Reject crossing calls inside `defer`. doOpReturnCallDefers
						// (op_call.go) doesn't go through doOpPrecall, so
						// installCrossingCur never mints a fresh cur for the
						// deferred callee — the Args[0] placeholder stays nil and
						// the callee crashes on first use of cur. Wrapping the
						// cross-call in a closure deferred at the closure call
						// site is the workaround:
						//   defer func() { f(cross, args...) }()
						// The closure call is non-crossing; inside the closure
						// body, the cross-call goes through the normal precall
						// path and mints the fresh cur correctly.
						if n.WithCross && ftype == TRANS_DEFER_CALL {
							panic("crossing call `cross(rlm)` cannot be deferred directly — the deferred-call dispatch path doesn't mint a fresh cur. Wrap in a closure: `defer func() { fn(cross(rlm), args...) }()`")
						}
					} else if sx, ok := n.Func.(*SelectorExpr); ok && sx.Path.Type == VPField && ctxpn.PkgPath != TestingBasePkgPath {
						// Direct call of an unbound crossing method expression
						// `(*S).M(s, arg)` or `S.M(s, arg)`: `ft.Params[0]` is
						// the receiver so `ft.IsCrossing()` is false, while the
						// underlying method `M` is crossing and expects `cur`
						// at Args[1]. Validate Args[1] here so arbitrary realm
						// expressions (e.g. `cur.Previous()`, `cur.Sub(...)`)
						// and cross-realm calls are rejected at deploy time;
						// dynamic calls `f := (*S).M; f(s, arg)` remain legal
						// and are enforced at runtime by installInheritedCur +
						// startExternalCur.
						if _, isType := evalStaticTypeOf(store, last, sx.X).(*TypeType); isType {
							xt := evalStaticType(store, last, sx.X)
							var dt *DeclaredType
							switch ct := xt.(type) {
							case *PointerType:
								dt, _ = ct.Elt.(*DeclaredType)
							case *DeclaredType:
								dt = ct
							}
							if dt != nil {
								dt = dt.Canonical()
							}
							if dt != nil && int(sx.Path.Index) < len(dt.Methods) {
								if fv, ok := dt.Methods[sx.Path.Index].V.(*FuncValue); ok && fv.IsCrossing() {
									if fv.PkgPath != ctxpn.PkgPath {
										panic(fmt.Sprintf(refuseExternalCurDeploy,
											fv.PkgPath, n.Func, ctxpn.PkgPath))
									}
									if len(n.Args) < 2 {
										panic(fmt.Sprintf("only `cur` is allowed as the realm argument to crossing method expression %v", n))
									}
									nx, ok := n.Args[1].(*NameExpr)
									if !ok || nx.Name != Name("cur") {
										panic(fmt.Sprintf("only `cur` is allowed as the realm argument to crossing method expression %v, got %s", n.Func, n.Args[1]))
									}
									dbn := last.GetBlockNodeForPath(store, nx.Path)
									switch dbn := dbn.(type) {
									case *FuncDecl:
										if !getType(&dbn.Type).(*FuncType).IsCrossing() {
											panic("only the `cur` argument of a containing crossing function may be passed to a crossing method expression")
										}
									case *FuncLitExpr:
										if !getType(&dbn.Type).(*FuncType).IsCrossing() {
											panic("only the `cur` argument of a containing crossing function may be passed to a crossing method expression")
										}
									default:
										panic("only the `cur` argument of a containing crossing function may be passed to a crossing method expression")
									}
								}
							}
						}
					} // END if ft.IsCrossing()

					hasVarg := ft.HasVarg()
					isVarg := n.Varg
					embedded := false
					var argTVs []TypedValue
					minArgs := len(ft.Params)
					if hasVarg {
						minArgs--
					}
					numArgs := countNumArgs(store, last, n) // isVarg?
					n.NumArgs = numArgs

					// Check input arg count.
					if len(n.Args) == 1 && numArgs > 1 {
						// special case of x(f()) form:
						// use the number of results instead.
						if isVarg {
							panic("should not happen")
						}
						embedded = true
						pcx := n.Args[0].(*CallExpr)
						argTVs = getResultTypedValues(pcx)
						if !hasVarg {
							if numArgs != len(ft.Params) {
								panic(fmt.Sprintf(
									"wrong argument count in call to %s; want %d got %d (with embedded call expr as arg)",
									n.Func.String(),
									len(ft.Params),
									numArgs,
								))
							}
						} else if hasVarg && !isVarg {
							if numArgs < len(ft.Params)-1 {
								panic(fmt.Sprintf(
									"not enough arguments in call to %s; want %d (besides variadic) got %d (with embedded call expr as arg)",
									n.Func.String(),
									len(ft.Params)-1,
									numArgs))
							}
						}
					} else if !hasVarg {
						argTVs = evalStaticTypedValues(store, last, n.Args...)
						if len(n.Args) != len(ft.Params) {
							panic(fmt.Sprintf(
								"wrong argument count in call to %s; want %d got %d",
								n.Func.String(),
								len(ft.Params),
								len(n.Args),
							))
						}
					} else if hasVarg && !isVarg {
						argTVs = evalStaticTypedValues(store, last, n.Args...)
						if len(n.Args) < len(ft.Params)-1 {
							panic(fmt.Sprintf(
								"not enough arguments in call to %s; want %d (besides variadic) got %d",
								n.Func.String(),
								len(ft.Params)-1,
								len(n.Args)))
						}
					} else if hasVarg && isVarg {
						argTVs = evalStaticTypedValues(store, last, n.Args...)
						if len(n.Args) != len(ft.Params) {
							panic(fmt.Sprintf(
								"not enough arguments in call to %s; want %d (including variadic) got %d",
								n.Func.String(),
								len(ft.Params),
								len(n.Args)))
						}
					} else {
						panic("should not happen")
					}
					// Specify function param/result generics.
					sft := ft.Specify(store, n, argTVs, isVarg)
					spts := sft.Params
					srts := FieldTypeList(sft.Results).Types()
					// If generics were specified, override attr
					// and constexpr with specified types.  Also
					// copy the function value with updated type.
					n.Func.SetAttribute(ATTR_TYPEOF_VALUE, sft)
					if cx, ok := n.Func.(*ConstExpr); ok {
						switch fv := cx.V.(type) {
						case nil:
							// typed-nil func: nothing to specialize;
							// runtime nil-panics on call.
						case *FuncValue:
							fv2 := fv.Copy(store.GetAllocator())
							fv2.Type = sft
							cx.T = sft
							cx.V = fv2
						default:
							panic(fmt.Sprintf("unexpected const func value %T", cx.V))
						}
					} else if sft.TypeID() != ft.TypeID() {
						panic("non-const function value should have no generics")
					}
					n.SetAttribute(ATTR_TYPEOF_VALUE, &tupleType{Elts: srts})
					// Check given argument type against required.
					// Also replace const Args with *ConstExpr unless embedded.
					if embedded {
						if isVarg {
							panic("should not happen")
						}
						// Check each of f's results against the parameter it fills, and keep
						// both types so the record below can tell which ones convert.
						argTypes := make([]Type, len(argTVs))
						paramTypes := make([]Type, len(argTVs))
						for i, tv := range argTVs {
							var paramType Type
							if hasVarg && i >= len(spts)-1 {
								paramType = spts[len(spts)-1].Type.Elem() // extra results fill g's ...T
							} else {
								paramType = spts[i].Type
							}
							mustAssignableTo(store, n, tv.T, paramType)
							argTypes[i], paramTypes[i] = tv.T, paramType
						}
						// Record each argument that converts, as g(x)
						// would convert x.
						recordAssignConversions(n, argTypes, paramTypes)
					} else {
						for i := range n.Args { // iterate args
							if hasVarg {
								if (len(spts) - 1) <= i {
									if isVarg {
										if len(spts) <= i {
											panic("expected final vargs slice but got many")
										}
										checkOrConvertType(store, last, n, &n.Args[i], spts[i].Type)
									} else {
										checkOrConvertType(store, last, n, &n.Args[i], spts[len(spts)-1].Type.Elem())
									}
								} else {
									checkOrConvertType(store, last, n, &n.Args[i], spts[i].Type)
								}
							} else {
								checkOrConvertType(store, last, n, &n.Args[i], spts[i].Type)
							}
						}
					}
				default:
					panic(fmt.Sprintf(
						"unexpected func type %v (%v)",
						nft, reflect.TypeOf(nft)))
				}

			// TRANS_LEAVE -----------------------
			case *IndexExpr:
				dt := evalStaticTypeOf(store, last, n.X)
				if dt.Kind() == PointerKind {
					// if a is a pointer to an array,
					// a[low : high : max] is shorthand
					// for (*a)[low : high : max]
					dt = dt.Elem()
					n.X = &StarExpr{X: n.X}
					setPreprocessed(n.X)
				}
				switch dt.Kind() {
				case StringKind, ArrayKind, SliceKind:
					// Replace const index with int *ConstExpr,
					// or if not const, assert integer type..
					checkOrConvertIndexKind(store, last, n, n.Index)
				case MapKind:
					mt := baseOf(dt).(*MapType)
					checkOrConvertType(store, last, n, &n.Index, mt.Key)
					if len(heldRealmsOf(mt.Value)) > 0 {
						if owner := nilMapOwner(store, last, n.X); owner.IsRealmPkg() {
							n.SetAttribute(ATTR_NILMAP_OWNER, owner)
						}
					}
				default:
					panic(fmt.Sprintf(
						"unexpected index base kind for type %s",
						dt.String()))
				}

			// TRANS_LEAVE -----------------------
			case *SliceExpr:
				// Replace const L/H/M with int *ConstExpr,
				// or if not const, assert integer type..
				checkOrConvertIndexKind(store, last, n, n.Low)
				checkOrConvertIndexKind(store, last, n, n.High)
				checkOrConvertIndexKind(store, last, n, n.Max)

				t := evalStaticTypeOf(store, last, n.X)
				switch t.Kind() {
				case PointerKind:
					if t.Elem().Kind() != ArrayKind {
						panic(fmt.Sprintf("cannot slice variable of type %v", t))
					}
				case SliceKind, StringKind:
					// good.
				case ArrayKind:
					if !isAddressable(store, last, n.X) {
						panic(fmt.Sprintf(
							"invalid operation: %s (slice of unaddressable value)",
							n.X.String()))
					}
				default:
					panic(fmt.Sprintf("cannot slice variable of type %v", t))
				}

				// if n.X is untyped, convert to corresponding type
				if isUntyped(t) {
					dt := defaultTypeOf(t)
					checkOrConvertType(store, last, n, &n.X, dt)
				}

			// TRANS_LEAVE -----------------------
			case *TypeAssertExpr:
				if n.Type == nil {
					panic("should not happen")
				}

				// Type assertions on the blank identifier are illegal.

				if isBlankIdentifier(n.X) {
					panic("cannot use _ as value or type")
				}

				// ExprStmt of form `x.(<type>)`,
				// or special case form `c, ok := x.(<type>)`.
				t := evalStaticTypeOf(store, last, n.X)
				baseType := baseOf(t) // The base type of the asserted value must be an interface.
				switch baseType.(type) {
				case *InterfaceType:
					break
				default:
					panic(
						fmt.Sprintf(
							"invalid operation: %s (variable of type %s) is not an interface",
							n.X.String(),
							t.String(),
						),
					)
				}

			// TRANS_LEAVE -----------------------
			case *UnaryExpr:
				xt := evalStaticTypeOf(store, last, n.X)
				n.AssertCompatible(xt)

				// Replace with *ConstExpr if const X.
				if isConst(n.X) {
					cx := evalConst(store, last, n)
					return cx, TRANS_CONTINUE
				}

			// TRANS_LEAVE -----------------------
			case *CompositeLitExpr:
				// Get or evaluate composite type.
				clt := evalStaticType(store, last, n.Type)
				n.Type = toConstTypeExpr(last, n.Type, clt)
				// Replace const Elts with default *ConstExpr.
				switch cclt := baseOf(clt).(type) {
				case *StructType:
					if n.IsKeyed() {
						// NOTE: unexported field check for keyed literals
						// is handled in TRANS_COMPOSITE_KEY (*NameExpr).
						for i := range n.Elts {
							key := n.Elts[i].Key.(*NameExpr).Name
							path := cclt.GetPathForName(key)
							ft := cclt.GetStaticTypeOfAt(path)
							checkOrConvertType(store, last, n, &n.Elts[i].Value, ft)
						}
					} else {
						// Check for unexported fields in unkeyed struct literals
						// from external packages (implicit assignment).
						// Empty struct literals (T{}) are always allowed, even
						// from external packages, as they are zero-value initializations.
						if len(n.Elts) > 0 &&
							cclt.hasInaccessibleUnexportedFields(ctxpn.PkgPath) {
							panic(fmt.Sprintf(
								"implicit assignment to unexported field in struct literal of type %s",
								clt.String()))
						}
						for i := range n.Elts {
							ft := cclt.Fields[i].Type
							checkOrConvertType(store, last, n, &n.Elts[i].Value, ft)
						}
					}
				case *ArrayType:
					for i := range n.Elts {
						if cx, ok := n.Elts[i].Key.(*ConstExpr); ok && cx.TypedValue.Sign() < 0 {
							panic(fmt.Sprintf("invalid argument: index must not be negative: %v", cx.TypedValue))
						}
						convertType(store, last, n, &n.Elts[i].Key, IntType)
						checkOrConvertType(store, last, n, &n.Elts[i].Value, cclt.Elt)
					}
				case *SliceType:
					for i := range n.Elts {
						if cx, ok := n.Elts[i].Key.(*ConstExpr); ok && cx.TypedValue.Sign() < 0 {
							panic(fmt.Sprintf("invalid argument: index must not be negative: %v", cx.TypedValue))
						}
						convertType(store, last, n, &n.Elts[i].Key, IntType)
						checkOrConvertType(store, last, n, &n.Elts[i].Value, cclt.Elt)
					}
				case *MapType:
					if !isComparable(cclt.Key) {
						panic(fmt.Sprintf("invalid map key type %v", cclt.Key))
					}

					// kset tracks seen const keys for duplicate detection.
					// checkOrConvertType must be called before the check so that
					// values are stored in N (not V), making TypedValue comparable.
					kset := make(map[TypedValue]struct{})
					for i, elt := range n.Elts {
						checkOrConvertType(store, last, n, &n.Elts[i].Key, cclt.Key)
						checkOrConvertType(store, last, n, &n.Elts[i].Value, cclt.Value)
						if cx, ok := elt.Key.(*ConstExpr); ok && !cx.TypedValue.IsUndefined() {
							if _, ok := kset[cx.TypedValue]; ok {
								panic(fmt.Sprintf("duplicate key %v in map literal", cx.TypedValue))
							}
							kset[cx.TypedValue] = struct{}{}
						}
					}
				default:
					panic(fmt.Sprintf(
						"unexpected composite type %s",
						clt.String()))
				}
				// If variadic array lit, measure.
				if at, ok := clt.(*ArrayType); ok {
					if at.Vrd {
						idx := int64(0)
						for _, elt := range n.Elts {
							// The implied length is the largest index + 1; an index of
							// MaxInt64 overflows that to MaxInt64+1. Reject it as out of
							// bounds (matching Go, whose largest valid index here is
							// MaxInt64-1) so idx can't wrap negative past
							// checkArrayAllocFits below.
							if elt.Key == nil {
								if idx == math.MaxInt64 {
									panic(fmt.Sprintf("array index %d out of bounds [0:0]", idx))
								}
								idx++
							} else {
								k := evalConst(store, last, elt.Key).ConvertGetInt()
								if idx > k {
									panic("array lit key out of order")
								}
								if k == math.MaxInt64 {
									panic(fmt.Sprintf("array index %d out of bounds [0:0]", k))
								}
								idx = k + 1
							}
						}
						// update type
						// (dontcare)
						// at.Vrd = false
						// Reject an oversized [...]T{idx: v} array, whose length
						// is only known here, at compile time (see checkArrayAllocFits).
						checkArrayAllocFits(at.Elt, idx)
						at.Len = int(idx)
						// Mutating Len invalidates the cached typeid.
						at.typeid = ""
						// update node
						cx := constInt(n, idx)
						unconst(n.Type).(*ArrayTypeExpr).Len = cx
					}
				}

			// TRANS_LEAVE -----------------------
			case *KeyValueExpr:
				// NOTE: For simplicity we just
				// use the *CompositeLitExpr.
			// TRANS_LEAVE -----------------------
			case *StarExpr:
				xt := evalStaticTypeOf(store, last, n.X)
				if xt == nil {
					panic("invalid operation: cannot indirect nil")
				}
				if xt.Kind() != PointerKind && xt.Kind() != TypeKind {
					panic(fmt.Sprintf("invalid operation: cannot indirect %s (variable of type %s)", n.X.String(), xt.String()))
				}
				// `mut` qualifies a pointer type; on a dereference it would be ignored.
				if n.isMut && xt.Kind() == PointerKind {
					panic(fmt.Sprintf("mut *%s is not a type", userExprString(n.X, "")))
				}
			// TRANS_LEAVE -----------------------
			case *RefExpr:
				// Cache the static type of X as ATTR_REF_ELEM_TYPE
				// on the RefExpr so doOpRef can use it (instead of
				// the runtime type, which is wrong for interface variables).
				xt := evalStaticTypeOf(store, last, n.X)
				// Refuse a pointer to a realm-typed `cur`.
				//
				// Rejecting `cur = ...` (AssignStmt, below) only matches a
				// *NameExpr on the left. `p := &cur; *p = cur.Previous()`
				// writes the same slot through a StarExpr and does not match,
				// so it preprocesses cleanly and reaches the callee's frame
				// Cur, leaving only doOpCall's runtime check to notice — at
				// call time rather than at compile time. Enumerating
				// assignment shapes is the losing end of this: a slot that
				// cannot be addressed cannot be written through any of them,
				// so the address is what gets refused. This also covers `&cur`
				// escaping into a helper that assigns through it, which no LHS
				// rule would see.
				if ne, ok := n.X.(*NameExpr); ok && ne.Name == "cur" {
					if xt == gRealmType {
						panic("cannot take the address of a realm-typed `cur`: the binding is fixed for the life of the frame, and a pointer to it is a way to rebind it. `realm` is an interface, so a *realm is never needed — pass `cur` by value")
					}
				}
				if tt, ok := xt.(*tupleType); ok {
					panic(fmt.Sprintf(
						"cannot take address of multi-value call (results: %s)",
						tt.String()))
				}
				if xt == nil {
					// untyped nil has no static type; reported here so the
					// checks below can format xt without a nil dereference.
					panic(fmt.Sprintf(
						"invalid operation: cannot take address of %s",
						n.X.String()))
				}
				// Go spec: "As an exception to the addressability requirement,
				// x may also be a (possibly parenthesized) composite literal."
				// The exception is the operand of & only, so it is applied
				// here rather than inside isAddressable, which is also used
				// for slicing. go2gno drops parentheses, so a parenthesized
				// literal arrives as a bare *CompositeLitExpr.
				_, isComposite := n.X.(*CompositeLitExpr)
				if !isComposite && !isAddressable(store, last, n.X) {
					panic(fmt.Sprintf(
						"invalid operation: cannot take address of %s (value of type %s)",
						n.X.String(), xt.String()))
				}
				n.SetAttribute(ATTR_REF_ELEM_TYPE, xt)
			// TRANS_LEAVE -----------------------
			case *SelectorExpr:
				xt := evalStaticTypeOf(store, last, n.X)

				// Set selector path based on xt's type.
				switch cxt := xt.(type) {
				case *PointerType, *DeclaredType, *StructType, *InterfaceType:
					tr, _, rcvr, _, status := findEmbeddedFieldType(preprocessGasMeterOf(store), ctxpn.PkgPath, cxt, n.Sel)
					switch status {
					case embedLookupAccessError:
						panic(fmt.Sprintf("cannot access %s.%s from %s",
							cxt.String(), n.Sel, ctxpn.PkgPath))
					case embedLookupAmbiguous:
						panic(fmt.Sprintf("ambiguous selector %s in %s",
							n.Sel, cxt.String()))
					case embedLookupNone:
						panic(fmt.Sprintf("missing field %s in %s",
							n.Sel, cxt.String()))
					}
					// embedLookupFound guarantees tr != nil below.

					if len(tr) > 1 {
						// (the last vp, tr[len(tr)-1], is for n.Sel)
						if debug {
							if tr[len(tr)-1].Name != n.Sel {
								panic("should not happen")
							}
						}
						// replace n.X w/ tr[:len-1] selectors applied.
						nx2 := n.X
						for _, vp := range tr[:len(tr)-1] {
							nx2 = &SelectorExpr{
								X:    nx2,
								Path: vp,
								Sel:  vp.Name,
							}
						}
						// recursively preprocess new n.X.
						n.X = preprocessNested(store, last, nx2).(Expr)
					}
					// nxt2 may not be xt anymore.
					// (even the dereferenced of xt and nxt2 may not
					// be the same, with embedded fields)
					nxt2 := evalStaticTypeOf(store, last, n.X)
					// Case 1: If receiver is pointer type but n.X is
					// not:
					if rcvr != nil &&
						rcvr.Kind() == PointerKind &&
						nxt2.Kind() != PointerKind {
						// Go spec: "If x is addressable and &x's
						// method set contains m, x.m() is shorthand
						// for (&x).m()"
						// Go spec: "As with method calls, a reference
						// to a non-interface method with a pointer
						// receiver using an addressable value will
						// automatically take the address of that
						// value: t.Mp is equivalent to (&t).Mp."
						//
						// The address taken here is synthesized rather
						// than written, so it never reaches the RefExpr
						// case above; the spec's addressability
						// requirement has to be enforced where the
						// address is built. Without it a pointer method
						// on an unaddressable receiver either wrote
						// through to state the caller cannot name
						// (m["k"].Inc() mutated the stored map element),
						// silently discarded the write (T{}.Inc()), or
						// reached the runtime as an opaque "illegal
						// assignment X expression" (mk().Inc()).
						//
						// Reported against xt, the type actually written
						// as the receiver, rather than nxt2, which for a
						// promoted method is the embedded type the trail
						// resolved to.
						if !isAddressable(store, last, n.X) {
							panic(fmt.Sprintf(
								"cannot call pointer method %s on %s",
								n.Sel, xt.String()))
						}
						// convert to (&x).m, but leave xt as is.
						rx := &RefExpr{X: n.X}
						rx.SetAttribute(ATTR_REF_ELEM_TYPE, nxt2)
						n.X = rx
						setPreprocessed(n.X)
						switch tr[len(tr)-1].Type {
						case VPDerefPtrMethod:
							// When ptr method was called like x.y.z(), where x
							// is a pointer, y is an embedded struct, and z
							// takes a pointer receiver.  That becomes
							// &(x.y).z().
							// The x.y receiver wasn't originally a pointer,
							// yet the trail was
							// [VPSubrefField,VPDerefPtrMethod].
						case VPPtrMethod:
							tr[len(tr)-1].Type = VPDerefPtrMethod
						default:
							panic(fmt.Sprintf(
								"expected ultimate VPPtrMethod but got %v in trail %v",
								tr[len(tr)-1].Type,
								tr,
							))
						}
					} else if len(tr) > 0 &&
						tr[len(tr)-1].IsDerefType() &&
						nxt2.Kind() != PointerKind {
						// Case 2: If tr[0] is deref type, but xt
						// is not pointer type, replace n.X with
						// &RefExpr{X: n.X}.
						//
						// No addressability check, unlike Case 1: the deref
						// step means the field was reached through a pointer,
						// and Go never requires an address for a value method,
						// so a check could only reject valid code.
						rx := &RefExpr{X: n.X}
						rx.SetAttribute(ATTR_REF_ELEM_TYPE, nxt2)
						n.X = rx
						setPreprocessed(n.X)
					}
					// bound method or underlying.
					// NOTE: unexported field access is already checked
					// by findEmbeddedFieldType above (status).
					n.Path = tr[len(tr)-1]

					// n.Path = cxt.GetPathForName(n.Sel)
				case *PackageType:
					var pv *PackageValue
					if cx, ok := n.X.(*ConstExpr); ok {
						// NOTE: *Machine.TestMemPackage() needs this
						// to pass in an imported package as *ConstExpr.
						pv = cx.V.(*PackageValue)
					} else {
						// otherwise, packages can only be referred to by
						// *NameExprs, and cannot be copied.
						pvc := evalConst(store, last, n.X)
						pv_, ok := pvc.V.(*PackageValue)
						if !ok {
							panic(fmt.Sprintf(
								"missing package in selector expr %s",
								n.String()))
						}
						pv = pv_
					}
					pn := pv.GetPackageNode(store)
					// Ensure exposed or package path match.
					if !(isUpper(string(n.Sel)) || ctxpn.PkgPath == pv.PkgPath) {
						panic(fmt.Sprintf("cannot access %s.%s from %s",
							pv.PkgPath, n.Sel, ctxpn.PkgPath))
					}
					// Ensure no modification from code declared in external realm.
					//  1. ext.Name = xyz    // illegal assignment (static & runtime)
					//  2. (ext.Foo).Bar = 1 // illegal assignment (runtime)
					// For defensiveness the runtime check remains despite static checking here.
					// See also Machine.IsReadOnly().
					if ctxpn.PkgPath != pv.PkgPath {
						if ftype == TRANS_ASSIGN_LHS {
							panic(fmt.Sprintf("cannot directly mutate %s.%s from %s",
								pv.PkgPath, n.Sel, ctxpn.PkgPath))
						}
					}
					// NOTE: this can happen with software upgrades,
					// with multiple versions of the same package path.
					n.Path = pn.GetPathForName(store, n.Sel)
					if isNamedAt(pn, n.Path.Index) {
						n.SetAttribute(ATTR_NAMED_CALLEE, true)
					}
					// Produce const expr if typed or untyped const.
					tt := pn.GetStaticTypeOfAt(store, n.Path)
					if ftype != TRANS_CALL_FUNC && isDeclaredFuncAt(pn, n.Path.Index) {
						markFuncHandle(n, tt)
					}
					if isUntyped(tt) || pn.GetIsConstAt(store, n.Path) {
						cx := evalConst(store, last, n)
						return cx, TRANS_CONTINUE
					}
				case *TypeType:
					// unbound method
					xt := evalStaticType(store, last, n.X)
					var dt *DeclaredType
					switch ct := xt.(type) {
					case *PointerType:
						dt = ct.Elt.(*DeclaredType)
					case *DeclaredType:
						dt = ct
					default:
						panic(fmt.Sprintf(
							"unexpected selector expression type value %s",
							xt.String()))
					}
					// Ensure exposed or package path match. Without this gate,
					// `(*pkg.Type).unexportedMethod` from outside pkg resolves
					// successfully and yields a callable *FuncValue, since
					// GetUnboundPathForName does not enforce visibility (cf.
					// FindEmbeddedFieldType which does, at types.go:1685).
					// A confused-deputy callback in pkg can then invoke the
					// unexported method on pkg's own state.
					if !(isUpper(string(n.Sel)) || ctxpn.PkgPath == dt.PkgPath) {
						panic(fmt.Sprintf("cannot access unexported method %s.%s from %s",
							dt.PkgPath, n.Sel, ctxpn.PkgPath))
					}
					n.Path = dt.GetUnboundPathForName(n.Sel)
					if ftype != TRANS_CALL_FUNC {
						markFuncHandle(n, evalStaticTypeOf(store, last, n))
					}
				default:
					panic(fmt.Sprintf(
						"unexpected selector expression type %v",
						reflect.TypeOf(xt)))
				}

			// TRANS_LEAVE -----------------------
			case *FieldTypeExpr:
				// Replace const Tag with default *ConstExpr.
				convertIfConst(store, last, n, n.Tag)

			// TRANS_LEAVE -----------------------
			case *ArrayTypeExpr:
				if n.Len == nil {
					// Calculate length at *CompositeLitExpr:LEAVE
				} else {
					// Replace const Len with int *ConstExpr.
					cx := evalConst(store, last, n.Len)
					convertConst(store, last, n, cx, IntType)
					n.Len = cx
					// Reject an oversized fixed-size array at compile time (see
					// checkArrayAllocFits). This covers [N]T and [N]T{...}; the
					// [...]T{idx: v} form is measured and checked elsewhere.
					checkArrayAllocFits(evalStaticType(store, last, n.Elt), cx.GetInt())
				}
				// NOTE: For all TypeExprs, the node is not replaced
				// with *constTypeExprs (as *ConstExprs are) because
				// we want to support type logic at runtime.
				evalStaticType(store, last, n)

			// TRANS_LEAVE -----------------------
			case *SliceTypeExpr:
				evalStaticType(store, last, n)

			// TRANS_LEAVE -----------------------
			case *MutTypeExpr:
				// `mut h.B` on a value: refuse before evaluating it as a type.
				if _, ok := evalStaticTypeOf(store, last, n.X).(*TypeType); !ok {
					panic(fmt.Sprintf("mut %s is not a type: mut qualifies a type, not a value", userExprString(n.X, "")))
				}
				evalStaticType(store, last, n)

			// TRANS_LEAVE -----------------------
			case *InterfaceTypeExpr:
				evalStaticType(store, last, n)

			// TRANS_LEAVE -----------------------
			case *FuncTypeExpr:
				ftype := evalStaticType(store, last, n)
				// The `cur` naming rules decide on the RESOLVED type, because
				// that is what decides whether the function is crossing.
				//
				// They used to run at TRANS_ENTER against the SPELLING of the
				// type expression — `p.Type.(*NameExpr).Name == "realm"` — while
				// IsCrossing() compares the resolved type to gRealmType. A type
				// alias fits exactly in that gap: `type R = realm` leaves the
				// function crossing while neither naming rule fires, so it could
				// take a SECOND realm parameter, ordinary and caller-supplied,
				// literally named `cur`. That parameter then passes the cur-call
				// provenance check (it is declared by a crossing FuncDecl) and is
				// forwarded by bare name into a callee's frame identity, with no
				// assignment and no address taken anywhere for the write-shape
				// rules to catch.
				//
				// Deciding on the resolved type is what keeps the two answers
				// from drifting apart again: this asks the same question
				// IsCrossing() asks, of the same value.
				if ft, ok := ftype.(*FuncType); ok {
					for i := range ft.Params {
						if ft.Params[i].Type != gRealmType {
							continue
						}
						pn := ft.Params[i].Name
						if i == 0 {
							// XXX refactor .arg stuff; see isUnnamedResult.
							if pn != "cur" && !strings.HasPrefix(string(pn), ".arg") {
								panic("a crossing function's first realm argument must have name `cur`")
							}
						} else if pn == "cur" {
							panic("only the first realm type argument of a crossing function may have name `cur`")
						}
					}
				}

			// TRANS_LEAVE -----------------------
			case *MapTypeExpr:
				evalStaticType(store, last, n)

			// TRANS_LEAVE -----------------------
			case *StructTypeExpr:
				evalStaticType(store, last, n)

			// TRANS_LEAVE -----------------------
			case *AssignStmt:
				n.AssertCompatible(store, last)

				// The crossing `cur` parameter is a fixed binding, not a
				// rebindable local. It names the realm the frame is executing
				// as, established at entry and constant for the life of the
				// frame; rebinding the name makes it describe a realm the frame
				// is not in.
				//
				// `cur` is reserved as a PARAMETER name at the deploy gate, but
				// preprocess also re-runs stored packages, which may bind the
				// name anywhere. So the check is by TYPE: a realm-typed `cur`
				// on the left of `=` is the parameter, or a local shadowing it
				// in an inner block. Rejecting both is deliberate — a shadowing
				// local cannot be cur-called anyway (the provenance check below
				// requires a crossing FuncDecl/FuncLitExpr), so refusing it
				// costs nothing and avoids resolving which one this is.
				//
				// It matters because the parameter is the one realm value a
				// no-cross crossing call can forward (the cur-call check below
				// requires the bare name `cur`): a rebound `cur` passed down
				// becomes the callee's frame Cur, and from there IsCurrent() and
				// cross(rlm) both agree with it. Storing a realm value into some
				// other variable is unaffected — it cannot be cur-called and
				// keeps its own persist-time guard — so only `cur` is rejected
				// here. doOpCall carries the matching runtime check.
				if n.Op != DEFINE {
					for _, lh := range n.Lhs {
						ne, ok := lh.(*NameExpr)
						if !ok || ne.Name != "cur" {
							continue
						}
						if evalStaticTypeOf(store, last, ne) == gRealmType {
							panic("cannot reassign the crossing `cur` parameter: it names the realm this frame is executing as, and that binding is fixed for the life of the frame")
						}
					}
				}

				// NOTE: keep DEFINE and ASSIGN in sync.
				if n.Op == DEFINE {
					// Rhs consts become default *ConstExprs.
					for _, rx := range n.Rhs {
						// NOTE: does nothing if rx is "nil".
						convertIfConst(store, last, n, rx)
					}
					nameExprs := make([]*NameExpr, len(n.Lhs))
					for i := range len(n.Lhs) {
						nameExprs[i] = n.Lhs[i].(*NameExpr)
					}
					defineOrDecl(store, last, n, false, nameExprs, nil, n.Rhs, true)
				} else { // ASSIGN, or assignment operation (+=, -=, <<=, etc.)
					// NOTE: Keep in sync with DEFINE above.
					if len(n.Lhs) > len(n.Rhs) {
						// check is done in assertCompatible where we also
						// asserted we have at lease one element in Rhs
						if cx, ok := n.Rhs[0].(*CallExpr); ok {
							// Call case: a, b = x(...)
							ift := evalStaticTypeOf(store, last, cx.Func)
							cft := getGnoFuncTypeOf(store, ift)
							// A result whose type differs from its Lhs only by
							// name (NamedMap into map[string]int) needs the
							// conversion a single-value assignment gets from
							// checkOrConvertType, under the same rules: none into
							// an interface, named or not. A call's results cannot
							// each be wrapped in a conversion, so record the
							// target types and let doOpAssign convert. The
							// statement keeps its shape, so this holds in every
							// position it can sit in: a body, a for/if/switch
							// header, a method.
							resultTypes := make([]Type, len(cft.Results))
							lhsTypes := make([]Type, len(cft.Results))
							for i, rhsType := range cft.Results {
								resultTypes[i], lhsTypes[i] = rhsType.Type, evalStaticTypeOf(store, last, n.Lhs[i])
							}
							recordAssignConversions(n, resultTypes, lhsTypes)
						} else {
							// Comma-ok case: a, ok = m[k] or a, ok = x.(T).
							recordCommaOkConversions(store, last, n)
						}
					} else { // len(Lhs) == len(Rhs)
						switch n.Op {
						case SHL_ASSIGN, SHR_ASSIGN:
							// Special case if shift assign <<= or >>=.
							convertType(store, last, n, &n.Rhs[0], UintType)
						case ADD_ASSIGN, SUB_ASSIGN, MUL_ASSIGN, QUO_ASSIGN, REM_ASSIGN:
							// e.g. a += b, single value for lhs and rhs,
							lt := evalStaticTypeOf(store, last, n.Lhs[0])
							checkOrConvertType(store, last, n, &n.Rhs[0], lt)
						default: // all else, like BAND_ASSIGN, etc
							// General case: a, b = x, y.
							for i, lx := range n.Lhs {
								lt := evalStaticTypeOf(store, last, lx)

								// if lt is interface, nothing will happen
								checkOrConvertType(store, last, n, &n.Rhs[i], lt)
							}
						}
					}
				}

				// A same-scope `cur, x := ...` assigns the slot rather than
				// declaring it, so the DEFINE branch above does not see it.
				// It is refused at the deploy gate (checkCurRebind), not
				// here: stored packages re-run through preprocess at boot,
				// and master accepted this shape. doOpCall's identity check
				// is what stops a rebound cur from being used.

			// TRANS_LEAVE -----------------------
			case *BranchStmt:
				switch n.Op {
				case BREAK:
					if n.Label == "" {
						findBreakableNode(last, store)
					} else {
						// Make sure that the label exists, either for a switch or a
						// BranchStmt.
						if !isSwitchLabel(ns, n.Label) {
							findBranchLabel(last, n.Label)
						}
					}
				case CONTINUE:
					if n.Label == "" {
						findContinuableNode(last, store)
					} else {
						if isSwitchLabel(ns, n.Label) {
							panic(fmt.Sprintf("invalid continue label %q\n", n.Label))
						}
						findBranchLabel(last, n.Label)
					}
				case GOTO:
					_, blockDepth, frameDepth, index := findGotoLabel(last, n.Label)
					n.BlockDepth = blockDepth
					n.FrameDepth = frameDepth
					n.BodyIndex = index
				case FALLTHROUGH:
					swchC, ok := last.(*SwitchClauseStmt)
					if !ok {
						// fallthrough is only allowed in a switch statement
						panic("fallthrough statement out of place")
					}

					if n.GetAttribute(ATTR_LAST_BLOCK_STMT) != true {
						// no more clause after the one executed, this is not allowed
						panic("fallthrough statement out of place")
					}

					// last is a switch clause, find its index in the switch and assign
					// it to the fallthrough node BodyIndex. This will be used at
					// runtime to determine the next switch clause to run.
					swch := lastSwitch(ns)

					if swch.IsTypeSwitch {
						// fallthrough is not allowed in type switches
						panic("cannot fallthrough in type switch")
					}

					for i := range swch.Clauses {
						if i == len(swch.Clauses)-1 {
							panic("cannot fallthrough final case in switch")
						}

						if &swch.Clauses[i] == swchC {
							// switch clause found
							n.BodyIndex = i
							break
						}
					}
				default:
					panic("should not happen")
				}

			// TRANS_LEAVE -----------------------
			case *IncDecStmt:
				n.AssertCompatible(store, last)

			// TRANS_LEAVE -----------------------
			case *ForStmt:
				// Cond consts become bool *ConstExprs.
				checkOrConvertBoolKind(store, last, n, n.Cond)

			// TRANS_LEAVE -----------------------
			case *IfStmt:
				// Cond consts become bool *ConstExprs.
				checkOrConvertBoolKind(store, last, n, n.Cond)

			// TRANS_LEAVE -----------------------
			case *RangeStmt:
				// NOTE: k,v already defined @ TRANS_BLOCK.
				n.AssertCompatible(store, last)
				if n.Op == ASSIGN {
					recordRangeConversions(store, last, n)
				}
				// `for _, cur = range rs` writes the same parameter slot as
				// `cur = rs[0]` but is a RangeStmt, not an AssignStmt, so the
				// rejection in the AssignStmt handler never sees it and no
				// address is taken for the RefExpr handler to refuse. It
				// preprocessed cleanly and reached the callee's frame Cur,
				// noticed only by doOpCall's runtime check at call time. Found
				// by review AFTER the RefExpr rejection was added, which is the
				// whole argument for keeping that runtime check: this is the
				// third write shape into one slot, and the second one the
				// syntactic rules missed.
				// DEFINE (`for _, cur := range`) is not a write to the
				// parameter — it binds a new name, which cannot be cur-called
				// (the provenance check below refuses a name whose declaring
				// block is not a crossing FuncDecl/FuncLitExpr).
				if n.Op != DEFINE {
					for _, lh := range []Expr{n.Key, n.Value} {
						ne, ok := lh.(*NameExpr)
						if !ok || ne.Name != "cur" {
							continue
						}
						if evalStaticTypeOf(store, last, ne) == gRealmType {
							panic("cannot assign to a realm-typed `cur` in a range clause: it names the realm this frame is executing as, and that binding is fixed for the life of the frame")
						}
					}
				}

			// TRANS_LEAVE -----------------------
			case *ReturnStmt:
				fnode, ft := funcOf(last)
				// Mark return statement as needing to copy
				// results to named heap items of block.
				// This is necessary because if the results
				// are unnamed, they are omitted from block.
				if ft.Results.IsNamed() && len(n.Results) != 0 {
					// NOTE: We don't know yet whether any
					// results are heap items or not, as
					// they are found after this
					// preprocessor step.  Either find heap
					// items before, or do another pass to
					// demote for speed.
					n.CopyResults = true
				}
				// Check number of return arguments.
				if len(n.Results) != len(ft.Results) {
					if len(n.Results) == 0 {
						if ft.Results.IsNamed() {
							// ok, results already named.
						} else {
							panic(fmt.Sprintf("expected %d return values; got %d",
								len(ft.Results),
								len(n.Results),
							))
						}
					} else if len(n.Results) == 1 {
						if cx, ok := n.Results[0].(*CallExpr); ok {
							ift := evalStaticTypeOf(store, last, cx.Func)
							cft := getGnoFuncTypeOf(store, ift)
							if len(cft.Results) != len(ft.Results) {
								panic(fmt.Sprintf("expected %d return values; got %d",
									len(ft.Results),
									len(cft.Results),
								))
							}
							recordReturnCallConversions(store, fnode, ft, cft, n)
						} else {
							panic(fmt.Sprintf("expected %d return values; got %d",
								len(ft.Results),
								len(n.Results),
							))
						}
					} else {
						panic(fmt.Sprintf("expected %d return values; got %d",
							len(ft.Results),
							len(n.Results),
						))
					}
				} else {
					// Results consts become default *ConstExprs.
					for i := range n.Results {
						rtx := ft.Results[i].Type
						rt := evalStaticType(store, fnode.GetParentNode(nil), rtx)
						if isGeneric(rt) {
							// cannot convert generic result,
							// the result type depends.
							// XXX how to deal?
							panic("not yet implemented")
						} else {
							checkOrConvertType(store, last, n, &n.Results[i], rt)
						}
					}
				}

			// TRANS_LEAVE -----------------------
			case *SwitchStmt:
				// Ensure type switch cases are unique.
				if n.IsTypeSwitch {
					types := map[string]struct{}{}
					for _, clause := range n.Clauses {
						for _, casetype := range clause.Cases {
							var ctstr string
							ctype := casetype.(*constTypeExpr).Type
							if ctype == nil {
								ctstr = nilStr
							} else {
								ctstr = casetype.(*constTypeExpr).Type.String()
							}
							if _, exists := types[ctstr]; exists {
								panic(fmt.Sprintf(
									"duplicate type %s in type switch",
									ctstr))
							}
							types[ctstr] = struct{}{}
						}
					}
				}

			// TRANS_LEAVE -----------------------
			case *ValueDecl:
				assertValidAssignRhs(store, last, n)

				// evaluate value if const expr.
				if n.Const {
					// NOTE: may or may not be a *ConstExpr,
					// but if not, make one now.
					for i, vx := range n.Values {
						assertValidConstExpr(store, last, n, vx)
						n.Values[i] = evalConst(store, last, vx)
					}
				}
				// else, value(s) may already be *ConstExpr, but
				// otherwise as far as we know the
				// expression is not a const expr, so no
				// point evaluating it further.  this makes
				// the implementation differ from
				// runDeclaration(), as this uses OpStaticTypeOf.

				nameExprs := make([]*NameExpr, len(n.NameExprs))
				for i := range n.NameExprs {
					nameExprs[i] = &n.NameExprs[i]
				}
				defineOrDecl(store, last, n, n.Const, nameExprs, n.Type, n.Values, false)

				// TODO make note of constance in static block for
				// future use, or consider "const paths".  set as
				// preprocessed.

			// TRANS_LEAVE -----------------------
			case *TypeDecl:
				if n.Name == blankIdentifier {
					n.Path = NewValuePathBlock(0, 0, blankIdentifier)
					return n, TRANS_CONTINUE
				}
				// 'tmp' is a newly constructed type value, where
				// any recursive references refer to the
				// original type constructed by predefineRecursively()
				// during during *TypeDecl:ENTER.
				//
				// For recursive definitions 'tmp' is a new
				// unnamed type that is different than the
				// original, but its elements will contain the
				// original. It is later copied back into the
				// original type, thus completing the recursive
				// definition. (thus called 'tmp')
				tmp := evalStaticType(store, last, n.Type)
				// 'dst' is the actual original type structure
				// as contructed by predefineRecursively().
				//
				// In short, the relationship between tmp and dst is:
				//   `type dst tmp`.
				dstTV := last.GetSlot(store, n.Name, true)
				dstT := dstTV.GetType()
				switch dstT := dstT.(type) {
				case *FuncType:
					*dstT = *(tmp.(*FuncType))
				case *ArrayType:
					*dstT = *(tmp.(*ArrayType))
				case *SliceType:
					*dstT = *(tmp.(*SliceType))
				case *InterfaceType:
					*dstT = *(tmp.(*InterfaceType))
				case *MapType:
					*dstT = *(tmp.(*MapType))
				case *StructType:
					*dstT = *(tmp.(*StructType))
				case *DeclaredType:
					if n.IsAlias {
						dstTV.V = TypeValue{Type: tmp}
					} else {
						// Construct a temporary new *DeclaredType
						// and copy value to dst to keep the original pointer.
						//
						// NOTE: this is where the structured value
						// (e.g.  *ArrayType, *StructType) of declared
						// types are actually instantiated, not in
						// machine.go:runDeclaration().
						tmp2 := declareWith(ctxpn.PkgPath, last, n.Name, tmp)
						// if !n.IsAlias { // not sure why this was here.
						tmp2.Seal()
						// }
						clones := dstT.mutClones
						*dstT = *tmp2
						refreshMutClones(dstT, clones)
					}
				case PrimitiveType:
					dstTV.V = TypeValue{Type: tmp}
				case *PointerType:
					*dstT = *(tmp.(*PointerType))
				default:
					panic(fmt.Sprintf("unexpected type declaration type %v",
						reflect.TypeFor[*TypedValue]()))
				}
				// We need to replace all references of the new
				// Type with old Type, including in attributes.
				n.Type.SetAttribute(ATTR_TYPE_VALUE, dstT)
				// Replace the type with *{},
				// otherwise methods would be un at runtime.
				n.Type = toConstTypeExpr(last, n.Type, dstT)
			}
			// end type switch statement
			// END TRANS_LEAVE -----------------------
			return n, TRANS_CONTINUE
		}

		panic(fmt.Sprintf(
			"unknown stage %v", stage))
	})

	return nn
}

// defineOrDecl merges the code logic from op define (:=) and declare (var/const).
func defineOrDecl(
	store Store,
	bn BlockNode,
	n Node,
	isConst bool,
	nameExprs []*NameExpr,
	typeExpr Expr,
	valueExprs []Expr,
	isDefine bool, // if :=, nameExpr may not be the origin (if already defined)
) {
	numNames := len(nameExprs)
	numVals := len(valueExprs)

	if numVals > 1 && numNames != numVals {
		panic(fmt.Sprintf("assignment mismatch: %d variable(s) but %d value(s)", numNames, numVals))
	}
	if isConst && numVals == 0 && numNames > 0 && typeExpr == nil {
		// This occurs when a const group line inherits values from the previous
		// line but the number of names doesn't match (go2gno sets Values to nil
		// in that case). Report a proper error instead of a confusing internal panic.
		panic(fmt.Sprintf("assignment mismatch: %d variable(s) but 0 value(s)", numNames))
	}

	sts := make([]Type, numNames) // static types
	tvs := make([]TypedValue, numNames)

	if numVals == 1 && numNames > 1 {
		parseMultipleAssignFromOneExpr(store, bn, n, sts, tvs, nameExprs, typeExpr, valueExprs[0])
	} else {
		parseAssignFromExprList(store, bn, n, sts, tvs, isConst, nameExprs, typeExpr, valueExprs)
	}

	node := skipFile(bn)

	for i, nx := range nameExprs {
		if nx.Name == blankIdentifier {
			nx.Path = NewValuePathBlock(0, 0, nx.Name)
		} else {
			_, ok := node.GetLocalIndex(nx.Name)
			if isDefine && ok {
				// Keep the original nx, this one is fake.
				node.Define2(isConst, nx.Name, sts[i], tvs[i], noNameSource)
			} else {
				nsType := NSValueDecl
				if isDefine {
					nsType = NSDefine
				}
				node.Define2(isConst, nx.Name, sts[i], tvs[i], NameSource{nx, n, nsType, i})
			}
			nx.Path = bn.GetPathForName(nil, nx.Name)
		}
	}
}

// parseAssignFromExprList parses assignment to multiple variables from a list of expressions.
// This function will alter the value of sts, tvs.
func parseAssignFromExprList(
	store Store,
	bn BlockNode,
	n Node,
	sts []Type,
	tvs []TypedValue,
	isConst bool,
	nameExprs []*NameExpr,
	typeExpr Expr,
	valueExprs []Expr,
) {
	numNames := len(nameExprs)

	// Ensure that function only return 1 value.
	for _, v := range valueExprs {
		if cx, ok := v.(*CallExpr); ok {
			tt, ok := evalStaticTypeOfRaw(store, bn, cx).(*tupleType)
			if ok && len(tt.Elts) > 1 {
				panic(fmt.Sprintf("multiple-value %s (value of type %s) in single-value context", cx.Func.String(), tt.Elts))
			}
		}
	}

	// Evaluate types and convert consts.
	if typeExpr != nil {
		// Only a single type can be specified.
		nt := evalStaticType(store, bn, typeExpr)
		for i := range numNames {
			sts[i] = nt
		}
		// Convert if const to nt.
		for i := range valueExprs {
			checkOrConvertType(store, bn, n, &valueExprs[i], nt)
		}
	} else if isConst {
		// Derive static type from values.
		for i, vx := range valueExprs {
			vt := evalStaticTypeOf(store, bn, vx)
			sts[i] = vt
		}
	} else { // T is nil, n not const => same as AssignStmt DEFINE
		// Convert n.Value to default type.
		for i, vx := range valueExprs {
			if cx, ok := vx.(*ConstExpr); ok {
				convertConst(store, bn, n, cx, nil)
				// convertIfConst(store, last, vx)
			} else {
				checkOrConvertType(store, bn, n, &vx, nil)
			}
			vt := evalStaticTypeOf(store, bn, vx)
			sts[i] = vt
		}
	}

	// Evaluate typed value for static definition.

	for i := range nameExprs {
		// Consider value if specified.
		if len(valueExprs) > 0 {
			vx := valueExprs[i]
			if cx, ok := vx.(*ConstExpr); ok &&
				!cx.TypedValue.IsUndefined() {
				if isConst {
					// const _ = <const_expr>: static block should contain value
					tvs[i] = cx.TypedValue
				} else {
					// var _ = <const_expr>: static block should NOT contain value
					tvs[i] = anyValue(cx.TypedValue.T)
				}
				continue
			}
		}
		// For var decls of non-const expr.
		st := sts[i]
		tvs[i] = anyValue(st)
	}
}

// parseMultipleAssignFromOneExpr parses assignment to multiple variables from a single expression.
// This function will alter the value of sts, tvs.
// Declare:
// - var a, b, c T = f()
// - var a, b = n.(T)
// - var a, b = n[i], where n is a map
// Assign:
// - a, b, c := f()
// - a, b := n.(T)
// - a, b := n[i], where n is a map
func parseMultipleAssignFromOneExpr(
	store Store,
	bn BlockNode,
	n Node,
	sts []Type,
	tvs []TypedValue,
	nameExprs []*NameExpr,
	typeExpr Expr,
	valueExpr Expr,
) {
	var tuple *tupleType
	numNames := len(nameExprs)
	switch expr := valueExpr.(type) {
	case *CallExpr:
		// Call case:
		// var a, b, c T = f()
		// a, b, c := f()
		valueType := evalStaticTypeOfRaw(store, bn, valueExpr)
		tuple = valueType.(*tupleType)
	case *TypeAssertExpr:
		// Type assert case:
		// var a, b = n.(T)
		// a, b := n.(T)
		tt := evalStaticType(store, bn, expr.Type)
		tuple = &tupleType{Elts: []Type{tt, BoolType}}
		expr.HasOK = true
	case *IndexExpr:
		// Map index case:
		// var a, b = n[i], where n is a map
		// a, b := n[i], where n is a map
		var mt *MapType
		dt := evalStaticTypeOf(store, bn, expr.X)
		mt, ok := baseOf(dt).(*MapType)
		if !ok {
			panic(fmt.Sprintf("invalid index expression on %T", dt))
		}
		tuple = &tupleType{Elts: []Type{mt.Value, BoolType}}
		expr.HasOK = true
	default:
		panic(fmt.Sprintf("unexpected value expression type %T", expr))
	}

	if numValues := len(tuple.Elts); numValues != numNames {
		panic(
			fmt.Sprintf(
				"assignment mismatch: %d variable(s) but %s returns %d value(s)",
				numNames,
				valueExpr.String(),
				numValues,
			),
		)
	}

	var st Type = nil
	if typeExpr != nil {
		// Only a single type can be specified.
		st = evalStaticType(store, bn, typeExpr)
	}

	// `var a, b T = f()`: a result whose type differs from T only by name
	// needs the conversion `var a T = x` gets from checkOrConvertType, under
	// the same rules: none into an interface. A `_` gets none either: its
	// value is dropped, as `_, b = f()` drops it. Record it for
	// doOpValueDecl, as `a, b = f()` does for doOpAssign.
	_, isCall := valueExpr.(*CallExpr)
	var targetTypes []Type // the declared type each name gets, nil for `_`
	if isCall && st != nil {
		targetTypes = make([]Type, numNames)
	}
	for i := range nameExprs {
		if st != nil {
			tt := tuple.Elts[i]
			if err := checkAssignableTo(store, n, tt, st); err != nil {
				if debug {
					debug.Printf("checkAssignableTo fail: %v\n", err)
				}
				panic(
					fmt.Sprintf(
						"cannot use %v (value of type %s) as %s value in assignment",
						valueExpr.String(),
						tt.String(),
						st.String(),
					),
				)
			}
			sts[i] = st
			if targetTypes != nil && nameExprs[i].Name != blankIdentifier {
				targetTypes[i] = st
			}
		} else {
			// Set types as return types.
			sts[i] = tuple.Elts[i]
		}
		tvs[i] = anyValue(sts[i])
	}
	recordAssignConversions(n, tuple.Elts, targetTypes)
}

// Identifies NameExprTypeHeapDefines.
// Also finds GotoLoopStmts.
// XXX DEPRECATED but kept here in case needed in the future.
// We may still want this for optimizing heap defines;
// the current implementation of codaHeapDefinesByUse/codaHeapUsesDemoteDefines
// produces false positives.
//
//nolint:unused
func codaGotoLoopDefines(ctx BlockNode, bn BlockNode) {
	// iterate over all nodes recursively.
	_ = TranscribeB(ctx, bn, func(
		ns []Node,
		stack []BlockNode,
		last BlockNode,
		ftype TransField,
		index int,
		n Node,
		stage TransStage,
	) (Node, TransCtrl) {
		defer doRecover(stack, n)

		if debug {
			debug.Printf("codaGotoLoopDefines %s (%v) stage:%v\n", n.String(), reflect.TypeOf(n), stage)
		}

		switch stage {
		// ----------------------------------------
		case TRANS_ENTER:
			return n, TRANS_CONTINUE

		// ----------------------------------------
		case TRANS_BLOCK:
			return n, TRANS_CONTINUE

		// ----------------------------------------
		case TRANS_LEAVE:
			switch n := n.(type) {
			case *ForStmt, *RangeStmt:
				Transcribe(n,
					func(ns []Node, ftype TransField, index int, n Node, stage TransStage) (Node, TransCtrl) {
						switch stage {
						case TRANS_ENTER:
							switch n := n.(type) {
							case *FuncLitExpr:
								// inner funcs.
								return n, TRANS_SKIP
							case *FuncDecl:
								panic("unexpected inner func decl")
							case *NameExpr:
								if n.Type == NameExprTypeDefine {
									n.Type = NameExprTypeHeapDefine
								}
							}
						}
						return n, TRANS_CONTINUE
					})
			case *BranchStmt:
				switch n.Op {
				case GOTO:
					bn, _, _, _ := findGotoLabel(last, n.Label)
					// already done in Preprocess:
					// n.Depth = depth
					// n.BodyIndex = index

					// NOTE: we must not use line numbers
					// for logic, as line numbers are not
					// guaranteed (see checkNodeLinesLocations).
					// Instead we rely on the transcribe order
					// and keep track of whether we've seen
					// the label and goto stmts respectively.
					//
					// DOES NOT WORK:
					// gotoLine := n.GetLine()
					// if labelLine >= gotoLine {
					//	return n, TRANS_SKIP
					// }
					var (
						label        = n.Label
						labelReached bool
						origGoto     = n
					)

					// Recurse and mark stmts as ATTR_GOTOLOOP_STMT.
					// NOTE: ATTR_GOTOLOOP_STMT is not used.
					Transcribe(bn,
						func(ns []Node, ftype TransField, index int, n Node, stage TransStage) (Node, TransCtrl) {
							switch stage {
							case TRANS_ENTER:
								// Check to see if label reached.
								if _, ok := n.(Stmt); ok {
									// XXX HasLabel
									if n.GetLabel() == label {
										labelReached = true
									}
									// If goto < label,
									// then not a goto loop.
									if n == origGoto && !labelReached {
										return n, TRANS_EXIT
									}
								}

								// If label not reached, continue.
								if !labelReached {
									return n, TRANS_CONTINUE
								}

								// NOTE: called redundantly
								// for many goto stmts,
								// idempotenct updates only.
								switch n := n.(type) {
								// Skip the body of these:
								case *FuncLitExpr:
									if len(ns) > 0 {
										// inner funcs.
										return n, TRANS_SKIP
									}
									return n, TRANS_CONTINUE
								case *FuncDecl:
									if len(ns) > 0 {
										panic("unexpected inner func decl")
									}
									return n, TRANS_CONTINUE
								// Otherwise mark stmt as gotoloop.
								case Stmt:
									// we're done if we
									// re-encounter origGotoStmt.
									if n == origGoto {
										return n, TRANS_EXIT // done
									}
									return n, TRANS_CONTINUE
								// Special case, maybe convert
								// NameExprTypeDefine to
								// NameExprTypeHeapDefine.
								case *NameExpr:
									if n.Type == NameExprTypeDefine {
										n.Type = NameExprTypeHeapDefine
									}
								}
								return n, TRANS_CONTINUE
							}
							return n, TRANS_CONTINUE
						})
				}
			}
			return n, TRANS_CONTINUE
		}
		return n, TRANS_CONTINUE
	})
}

// Finds heap defines by their use in ref expressions or
// closures (captures). Also adjusts the name expr type,
// and sets new closure captures' path to refer to local
// capture.
// Also happens to declare all package and file names
// as heap use, so that functions added later may use them.
func codaHeapDefinesByUse(store Store, ctx BlockNode, bn BlockNode) {
	gasm := preprocessGasMeterOf(store)
	// Iterate over all nodes recursively.
	_ = TranscribeB(ctx, bn, func(
		ns []Node,
		stack []BlockNode,
		last BlockNode,
		ftype TransField,
		index int,
		n Node,
		stage TransStage,
	) (Node, TransCtrl) {
		defer doRecover(stack, n)

		if debug {
			debug.Printf("codaHeapDefinesByUse %s (%v) stage:%v\n", n.String(), reflect.TypeOf(n), stage)
		}

		switch stage {
		// ----------------------------------------
		case TRANS_BLOCK:

		// ----------------------------------------
		case TRANS_LEAVE:

			switch n := n.(type) {
			case *ValueDecl:
				// Top level value decls are always heap escaped.
				// See also corresponding case in codaHeapUsesDemoteDefines.
				if !n.Const {
					switch last.(type) {
					case *PackageNode, *FileNode:
						pn := skipFile(last)
						for _, nx := range n.NameExprs {
							if nx.Name == "_" {
								continue
							}
							addAttrHeapUse(pn, nx.Name)
						}
					}
				}
			case *RefExpr:
				lmx := LeftmostX(n.X)
				if nx, ok := lmx.(*NameExpr); ok {
					// Find the block where name is defined
					dbn := last.GetBlockNodeForPath(nil, nx.Path)
					// The leftmost name of possibly nested index
					// and selector exprs.
					// e.g. leftmost.middle[0][2].rightmost
					// Mark name for heap use.
					addAttrHeapUse(dbn, nx.Name)
					// adjust NameExpr type.
					nx.Type = NameExprTypeHeapUse
				}
			case *SliceExpr:
				// Slicing an array aliases the variable holding it, as
				// &x does. For a for loop's init variable that moves it
				// to the heap, where each iteration gets its own copy,
				// so a slice kept from one iteration keeps that
				// iteration's array, as in Go 1.22.
				t, _ := n.X.GetAttribute(ATTR_TYPEOF_VALUE).(Type)
				if _, ok := baseOf(t).(*ArrayType); !ok {
					break
				}
				// Walk to the variable holding the array through array
				// elements and struct fields only: past a pointer, a
				// slice or a map, the array lives outside the variable.
				x := n.X
			walk:
				for {
					var inner Expr
					switch tx := x.(type) {
					case *IndexExpr:
						inner = tx.X
					case *SelectorExpr:
						inner = tx.X
					default:
						break walk
					}
					if it, ok := inner.GetAttribute(ATTR_TYPEOF_VALUE).(Type); ok {
						switch baseOf(it).(type) {
						case *ArrayType, *StructType:
						default:
							break walk
						}
					}
					x = inner
				}
				nx, ok := x.(*NameExpr)
				if !ok || nx.Path.Type != VPBlock {
					break
				}
				fs, ok := last.GetBlockNodeForPath(nil, nx.Path).(*ForStmt)
				if !ok {
					break
				}
				if as, ok := fs.Init.(*AssignStmt); ok && as.Op == DEFINE &&
					slices.ContainsFunc(as.Lhs, func(lx Expr) bool {
						lnx, ok := lx.(*NameExpr)
						return ok && lnx.Name == nx.Name
					}) {
					addAttrHeapUse(fs, nx.Name)
					nx.Type = NameExprTypeHeapUse
				}
			case *NameExpr:
				// Ignore non-block type paths
				if n.Path.Type != VPBlock {
					return n, TRANS_CONTINUE
				}
				// Ignore blank identifers
				if n.Name == blankIdentifier {
					return n, TRANS_CONTINUE
				}
				// Ignore package names
				if n.GetAttribute(ATTR_PACKAGE_REF) != nil {
					return n, TRANS_CONTINUE
				}
				// Ignore decls names.
				if ftype == TRANS_VAR_NAME {
					return n, TRANS_CONTINUE
				}
				// Ignore := defines, etc.
				if n.Type != NameExprTypeNormal {
					return n, TRANS_CONTINUE
				}
				// Find the block where name is defined.
				dbn := last.GetBlockNodeForPath(nil, n.Path)
				decl := dbn
				for first := true; ; first = false {
					// If used as closure capture, mark as heap use.
					flx, depth, found, scanned := findFirstClosure(stack, dbn)
					chargeCPUGas(gasm, int64(scanned)*OpCPUSlopePreprocessClosureScan)
					if !found {
						return n, TRANS_CONTINUE
					}
					// Ignore top level declarations.
					// This get replaced by codaPackageSelectors.
					if pn, ok := dbn.(*PackageNode); ok {
						if pn.PkgPath != ".uverse" {
							n.SetAttribute(ATTR_PACKAGE_DECL, true)
							return n, TRANS_CONTINUE
						}
					}
					// Ignore type declaration names.
					// Types cannot be passed ergo cannot be captured.
					// (revisit when types become first class objects)
					// Only the defining block needs the check: every
					// later dbn is a closure, whose lookup would climb
					// back to the same declaration, unmetered.
					if first && dbn.GetStaticTypeOf(nil, n.Name).Kind() == TypeKind {
						return n, TRANS_CONTINUE
					}

					// Found a heap item closure capture.
					addAttrHeapUse(dbn, n.Name)
					// The path must stay same for now,
					// used later in codaHeapUsesDemoteDefines.
					idx, added, copied := addHeapCapture(decl, flx, depth, n)
					if added {
						chargeCPUGas(gasm, OpCPUSlopePreprocessClosureCapture+
							int64(copied)*OpCPUSlopePreprocessCaptureGrowCopy)
					}
					// adjust NameExpr type.
					n.Type = NameExprTypeHeapUse
					n.Path.SetDepth(uint8(depth))
					n.Path.Index = idx
					// Loop again for more closures.
					dbn = flx
				}
			}
			return n, TRANS_CONTINUE
		}
		return n, TRANS_CONTINUE
	})
}

// addAttrHeapUse adds name to bn's heap-use set. ATTR_HEAP_USES holds a
// map[Name]struct{} (was []Name pre-fix); membership and insertion are
// O(1). DEGEN3 DeepClosureCapture: K refs × D closures × O(1) = O(K*D).
func addAttrHeapUse(bn BlockNode, name Name) {
	set, _ := bn.GetAttribute(ATTR_HEAP_USES).(map[Name]struct{})
	if _, ok := set[name]; ok {
		return
	}
	if set == nil {
		set = map[Name]struct{}{}
		bn.SetAttribute(ATTR_HEAP_USES, set)
	}
	set[name] = struct{}{}
}

func hasAttrHeapUse(bn BlockNode, name Name) bool {
	set, _ := bn.GetAttribute(ATTR_HEAP_USES).(map[Name]struct{})
	_, ok := set[name]
	return ok
}

// adds ~name to func lit static block and to heap captures atomically, and
// reports whether it added one. decl is the block declaring name: reading the
// slot there rather than climbing from fle's parent keeps a capture's cost
// independent of how many closures it crosses. copied counts the block slots
// the define moved: growBlockValues copies them all when it reallocates,
// every blockValuesGrowIncrement captures once the block is past
// blockValuesGrowThreshold, so a closure's captures cost more the more it
// already holds.
func addHeapCapture(decl BlockNode, fle *FuncLitExpr, depth int, nx *NameExpr) (idx uint16, added bool, copied int) {
	if depth <= 0 {
		panic("invalid depth")
	}
	name := nx.Name
	if _, exists := fle.heapCapturesIdx[name]; exists {
		// assert ~name also already defined.
		var ok bool
		idx, ok = fle.GetLocalIndex("~" + name)
		if !ok {
			panic("~name not added to fle atomically")
		}
		return idx, false, 0 // already exists
	}

	// define ~name to fle.
	_, ok := fle.GetLocalIndex("~" + name)
	if ok {
		panic("~name already defined in fle")
	}

	tv := decl.GetSlot(nil, name, true)
	before := fle.Block.Values
	fle.Define("~"+name, tv.Copy(nil, nil))
	if cap(fle.Block.Values) != cap(before) {
		copied = len(before)
	}

	// add name to fle.HeapCaptures.
	// NOTE: this doesn't work with shadowing, see define1.gno.
	// vp := fle.GetPathForName(nil, name)
	vp := nx.Path
	vp.SetDepth(vp.Depth - uint8(depth))
	// vp.SetDepth(vp.Depth - 1) // minus 1 for fle itself.
	ne := NameExpr{
		Path: vp,
		Name: name,
		Type: NameExprTypeHeapClosure,
	}
	fle.HeapCaptures = append(fle.HeapCaptures, ne)
	if fle.heapCapturesIdx == nil {
		fle.heapCapturesIdx = map[Name]uint16{}
	}
	fle.heapCapturesIdx[name] = uint16(len(fle.HeapCaptures) - 1)

	// find index after define (O(1) via StaticBlock.nameIndex once
	// past threshold; linear scan only on small blocks).
	var found bool
	idx, found = fle.GetLocalIndex("~" + name)
	if !found {
		panic("should not happen, idx not found")
	}
	return idx, true, copied
}

// finds the first FuncLitExpr in the stack after (excluding) stop.  returns
// the depth of first closure, 1 if last stack item itself is a closure, or 0
// if not found.
func findFirstClosure(stack []BlockNode, stop BlockNode) (fle *FuncLitExpr, depth int, found bool, scanned int) {
	faux := 0 // count faux block
	for i := len(stack) - 1; i >= 0; i-- {
		scanned++
		stbn := stack[i]
		switch stbn := stbn.(type) {
		case *FuncLitExpr:
			if stbn == stop { // if fle is stopBn, does not count, use last fle
				return
			}
			fle = stbn
			depth = len(stack) - 1 - faux - i + 1 // +1 since 1 is lowest.
			found = true
			// even if found, continue iteration in case
			// an earlier *FuncLitExpr is found.
		default:
			if fauxChildBlockNode(stbn) {
				faux++
			}
			if stbn == stop {
				return
			}
		}
	}
	// This can happen e.g. if stop is a package but we are
	// Preprocess()'ing an expression such as `func(){ ... }()` from
	// Machine.Eval() on an already preprocessed package.
	return
}

// finds the last FuncLitExpr in the stack at (including) or after stop.
// returns the depth of last function, 1 if last stack item itself is a
// closure, or 0 if not found.
func findLastFunction(last BlockNode, stop BlockNode) (fn FuncNode, depth int, found bool) {
	faux := 0   // count faux block
	depth2 := 0 // working value
	for stbn := last; stbn != stop; stbn = stbn.GetParentNode(nil) {
		depth2 += 1
		switch stbn := stbn.(type) {
		case *FuncLitExpr, *FuncDecl:
			fn = stbn.(FuncNode)
			depth = depth2 - faux
			found = true
			return
		default:
			if fauxChildBlockNode(stbn) {
				faux++
			}
			if stbn == stop {
				return
			}
		}
	}
	// This can happen e.g. if stop is a package but we are
	// Preprocess()'ing an expression such as `func(){ ... }()` from
	// Machine.Eval() on an already preprocessed package.
	return
}

// If a name is used as a heap item, Convert all other uses of such names
// for heap use. If a name of type heap define is not actually used
// as heap use, demotes them.
func codaHeapUsesDemoteDefines(ctx BlockNode, bn BlockNode) {
	// create stack of BlockNodes.
	last := ctx
	stack := append(make([]BlockNode, 0, 32), last)

	// Iterate over all nodes recursively.
	_ = Transcribe(bn, func(ns []Node, ftype TransField, index int, n Node, stage TransStage) (Node, TransCtrl) {
		defer doRecover(stack, n)

		if debug {
			debug.Printf("codaHeapUsesDemoteDefines %s (%v) stage:%v\n", n.String(), reflect.TypeOf(n), stage)
		}

		switch stage {
		// ----------------------------------------
		case TRANS_BLOCK:
			pushInitBlock(n.(BlockNode), &last, &stack)

		// ----------------------------------------
		case TRANS_ENTER:
			switch n := n.(type) {
			// type switch is a special cast that varName is
			// defined in case clauses.
			case *SwitchClauseStmt:
				// parent switch statement.
				ss := ns[len(ns)-1].(*SwitchStmt)
				if ss.IsTypeSwitch && ss.VarName != "" {
					// If the name is actually heap used:
					if hasAttrHeapUse(n, ss.VarName) {
						// Make record in static block.
						// will be populated in ExpandWith().
						n.SetIsHeapItem(ss.VarName)
					}
				}
			case *NameExpr:
				// Ignore non-block type paths
				if n.Path.Type != VPBlock {
					return n, TRANS_CONTINUE
				}
				switch n.Type {
				case NameExprTypeNormal:
					// Find the block where name is defined
					dbn := last.GetBlockNodeForPath(nil, n.Path)
					// If the name is heap used,
					if hasAttrHeapUse(dbn, n.Name) {
						// Change type to heap use.
						n.Type = NameExprTypeHeapUse
					}
				case NameExprTypeDefine, NameExprTypeHeapDefine:
					// Find the block where name is defined
					dbn := last.GetBlockNodeForPath(nil, n.Path)
					// If the name is actually heap used:
					if hasAttrHeapUse(dbn, n.Name) {
						// Promote type to heap define.
						n.Type = NameExprTypeHeapDefine
						// Make record in static block.
						dbn.SetIsHeapItem(n.Name)
					} else {
						// Demote type to regular define.
						n.Type = NameExprTypeDefine
					}
				}
			case *ValueDecl:
				// Top level var value decls are always heap escaped.
				// See also corresponding case in codaHeapDefinesByUse.
				if !n.Const {
					switch last.(type) {
					case *PackageNode, *FileNode:
						pn := skipFile(last)
						for i := range n.NameExprs {
							nx := &n.NameExprs[i]
							if nx.Name == "_" {
								continue
							}
							if !hasAttrHeapUse(pn, nx.Name) {
								panic("expected heap use for top level value decl")
							}
							nx.Type = NameExprTypeHeapDefine
							pn.SetIsHeapItem(nx.Name)
						}
					}
				}
			}
			return n, TRANS_CONTINUE

		// ----------------------------------------
		case TRANS_LEAVE:

			// Defer pop block from stack.
			// NOTE: DO NOT USE TRANS_SKIP WITHIN BLOCK
			// NODES, AS TRANS_LEAVE WILL BE SKIPPED; OR
			// POP BLOCK YOURSELF.
			defer func() {
				switch n.(type) {
				case BlockNode:
					stack = stack[:len(stack)-1]
					last = stack[len(stack)-1]
				}
			}()

			switch n := n.(type) {
			case BlockNode:
				switch fd := n.(type) {
				case *FuncDecl:
					recv := &fd.Recv
					if hasAttrHeapUse(fd, recv.Name) {
						recv.NameExpr.Type = NameExprTypeHeapDefine
						fd.SetIsHeapItem(recv.Name)
					}
					for i := 0; i < len(fd.Type.Params); i++ {
						name := fd.Type.Params[i].Name
						if hasAttrHeapUse(fd, name) {
							fd.Type.Params[i].NameExpr.Type = NameExprTypeHeapDefine
							fd.SetIsHeapItem(name)
						}
					}
					for i := 0; i < len(fd.Type.Results); i++ {
						name := fd.Type.Results[i].Name
						if hasAttrHeapUse(fd, name) {
							fd.Type.Results[i].NameExpr.Type = NameExprTypeHeapDefine
							fd.SetIsHeapItem(name)
						}
					}
				case *FuncLitExpr:
					for i := 0; i < len(fd.Type.Params); i++ {
						name := fd.Type.Params[i].Name
						if hasAttrHeapUse(fd, name) {
							fd.Type.Params[i].NameExpr.Type = NameExprTypeHeapDefine
							fd.SetIsHeapItem(name)
						}
					}
					for i := 0; i < len(fd.Type.Results); i++ {
						name := fd.Type.Results[i].Name
						if hasAttrHeapUse(fd, name) {
							fd.Type.Results[i].NameExpr.Type = NameExprTypeHeapDefine
							fd.SetIsHeapItem(name)
						}
					}
				}

				// no need anymore
				n.DelAttribute(ATTR_HEAP_USES)
				n.DelAttribute(ATTR_HEAP_DEFINES)
			}
			return n, TRANS_CONTINUE
		}
		return n, TRANS_CONTINUE
	})
}

// Replace package name with ref:
//   - `pkg`  ->                RefValue{PkgPath}
//
// Replace package declared name ref:
//   - `name` -> SelectorExpr{X:RefValue{PkgPath},Sel:name}
func codaPackageSelectors(bn BlockNode) {
	// Iterate over all nodes recursively.
	_ = Transcribe(bn, func(ns []Node, ftype TransField, index int, n Node, stage TransStage) (Node, TransCtrl) {
		switch stage {
		case TRANS_ENTER:
			switch n := n.(type) {
			case *NameExpr:
				// Replace a package name with RefValue{PkgPath}
				if pref, ok := n.GetAttribute(ATTR_PACKAGE_REF).(RefValue); ok {
					cx := &ConstExpr{
						Source: n,
						TypedValue: TypedValue{
							T: gPackageType,
							V: pref,
						},
					}
					return cx, TRANS_CONTINUE
				}
				// Replace a local package declared name with
				// SelectorExpr{X:RefValue{PkgPath},Sel:name}
				pdi := n.GetAttribute(ATTR_PACKAGE_DECL)
				if pdi != nil { // is true
					if n.Path.Type != VPBlock {
						panic("expected block path")
					}
					pn := packageOf(bn)
					cx := &ConstExpr{
						Source: Nx(".pkgSelector"),
						TypedValue: TypedValue{
							T: gPackageType,
							V: RefValue{PkgPath: pn.PkgPath},
						},
					}
					setPreprocessed(cx)
					sx := &SelectorExpr{
						X:    cx,
						Path: NewValuePathBlock(1, n.Path.Index, n.Name),
						Sel:  n.Name,
					}
					setPreprocessed(sx)
					return sx, TRANS_CONTINUE
				}
			}
		}
		return n, TRANS_CONTINUE
	})
}

func isSwitchLabel(ns []Node, label Name) bool {
	for {
		swch := lastSwitch(ns)
		if swch == nil {
			break
		}

		if swch.GetLabel() == label && label != "" {
			return true
		}

		ns = ns[:len(ns)-1]
	}

	return false
}

// Idempotent.
// Also makes sure the stack doesn't reach MaxUint8 in length.
func pushInitBlock(bn BlockNode, last *BlockNode, stack *[]BlockNode) {
	if !bn.IsInitialized() {
		bn.InitStaticBlock(bn, *last)
	}
	if bn.GetStaticBlock().Source != bn {
		panic("expected the source of a block node to be itself")
	}
	*last = bn
	*stack = append(*stack, bn)
	if len(*stack) >= math.MaxUint8 {
		panic("block node depth reached maximum MaxUint8")
	}
}

// like pushInitBlock(), but when the last block is a faux block,
// namely after SwitchStmt and IfStmt.
func pushInitBlockAndCopy(bn BlockNode, last *BlockNode, stack *[]BlockNode) {
	if !fauxChildBlockNode(bn) {
		panic("should not happen")
	}
	orig := *last
	pushInitBlock(bn, last, stack)
	copyFromFauxBlock(bn, orig)
}

// anything declared in orig are copied.
// They occupy bn's leading slots, in orig's order, so that bn and orig can
// share one runtime block; see StaticBlock.numFauxCopiedNames.
func copyFromFauxBlock(bn BlockNode, orig BlockNode) {
	sb := bn.GetStaticBlock()
	for i, n := range orig.GetBlockNames() {
		tv := orig.GetSlot(nil, n, false)
		sb.defineFauxCopy(uint16(i), n, *tv)
	}
}

// Evaluates (constructs) the value of x which is expected to be a typeval.
// Caches the result as an attribute of x.
// To discourage mis-use, expects x to already be preprocessed.
func evalStaticType(store Store, last BlockNode, x Expr) Type {
	if t, ok := x.GetAttribute(ATTR_TYPE_VALUE).(Type); ok {
		return t
	} else if ctx, ok := x.(*constTypeExpr); ok {
		return ctx.Type // no need to set attribute.
	}
	// Fast path: build compositional types directly from the AST,
	// reusing ATTR_TYPE_VALUE on inner subexpressions. Avoids spinning up
	// a Machine per call, which would re-run all inner doOp* even when
	// inner subexpression types are already cached. Without this, a chain
	// like [][]…[]int costs O(N²) doOp invocations (one full sub-walk per
	// TRANS_LEAVE level).
	if t, ok := staticTypeFromAST(store, last, x); ok {
		validateTypeDepth(t, x)
		x.SetAttribute(ATTR_TYPE_VALUE, t)
		return t
	}
	return evalStaticTypeMachine(store, last, x)
}

// evalStaticTypeMachine is the original Machine-backed implementation of
// evalStaticType, retained for AST shapes the fast path doesn't cover
// (NameExpr, SelectorExpr, etc.). Sets ATTR_TYPE_VALUE before returning.
func evalStaticTypeMachine(store Store, last BlockNode, x Expr) Type {
	pn := packageOf(last)
	// See comment in evalStaticTypeOfRaw.
	if store != nil && pn.PkgPath != uversePkgPath {
		// this used pn.NewPackage previously; however, that function
		// additionally calls PrepareNewValues, which is not necessary in this
		// context and incurs in very expensive allocations.
		// Stamp PkgID on both the PackageValue and its inner Block.
		pid := pn.GetPkgID()
		blk := &Block{
			Source: pn,
		}
		blk.ObjectInfo.SetPkgID(pid)
		pv := &PackageValue{
			Block:   blk,
			PkgName: pn.PkgName,
			PkgPath: pn.PkgPath,
			PkgID:   pid,
		}
		pv.ObjectInfo.SetPkgID(pid)
		store = store.BeginTransaction(nil, nil, nil, nil)
		store.SetCachePackage(pv)
	}
	m := NewMachineWithOptions(MachineOptions{
		PkgPath:            pn.PkgPath,
		Store:              store,
		BoundedPanicRender: true,
	})
	tv := m.EvalStatic(last, x)
	m.Release()
	if _, ok := tv.V.(TypeValue); !ok {
		panic(fmt.Sprintf("%s is not a type", x.String()))
	}
	t := tv.GetType()
	validateTypeDepth(t, x)
	x.SetAttribute(ATTR_TYPE_VALUE, t)
	return t
}

// staticTypeFromAST constructs a Type directly from an AST type expression,
// mirroring doOp{Slice,Array,Pointer,Map,Chan,Func,Struct,Interface}Type in
// op_types.go field-for-field. Inner type expressions are resolved via
// evalStaticType, which hits ATTR_TYPE_VALUE on cache hits — making the
// fast path O(1) per node when called bottom-up via TRANS_LEAVE.
//
// Returns (nil, false) for AST shapes not handled here (NameExpr,
// SelectorExpr, *ConstExpr, etc.); the caller must fall back to the
// Machine path.
func staticTypeFromAST(store Store, last BlockNode, x Expr) (Type, bool) {
	switch x := x.(type) {
	case *SliceTypeExpr:
		return &SliceType{
			Elt: evalStaticType(store, last, x.Elt),
			Vrd: x.Vrd,
			Mut: x.isMut,
		}, true
	case *ArrayTypeExpr:
		if x.Len == nil { // [...]T variadic; Len is patched at preprocess.go:2346
			return &ArrayType{
				Elt: evalStaticType(store, last, x.Elt),
				Vrd: true,
			}, true
		}
		// evalConst requires the length to already be a *ConstExpr;
		// fall back to Machine if it hasn't been folded yet.
		if _, ok := x.Len.(*ConstExpr); !ok {
			return nil, false
		}
		return &ArrayType{
			Elt: evalStaticType(store, last, x.Elt),
			Len: int(evalConst(store, last, x.Len).GetInt()),
		}, true
	case *StarExpr:
		// *T as a type expression. Mirrors doOpStar's TypeType case
		// (op_expressions.go:191): wraps inner type in PointerType.
		return &PointerType{Elt: evalStaticType(store, last, x.X), Mut: x.isMut}, true
	case *MapTypeExpr:
		return &MapType{
			Key:   evalStaticType(store, last, x.Key),
			Value: evalStaticType(store, last, x.Value),
			Mut:   x.isMut,
		}, true
	case *ChanTypeExpr:
		return &ChanType{
			Dir: x.Dir,
			Elt: evalStaticType(store, last, x.Value),
		}, true
	case *FuncTypeExpr:
		// doOpFuncType does NOT call fillEmbeddedName on params/results.
		ft := &FuncType{
			Params:  buildFieldTypesAST(store, last, x.Params, false),
			Results: buildFieldTypesAST(store, last, x.Results, false),
			Scoped:  x.isScoped,
			Mut:     x.isMut,
		}
		if ft.Mut && ft.IsCrossing() {
			panic(refuseV3MutFuncKind)
		}
		return ft, true
	case *StructTypeExpr:
		st := &StructType{
			PkgPath: packageOf(last).PkgPath,
			Fields:  buildFieldTypesAST(store, last, x.Fields, true),
		}
		validateEmbedDepth(st, "<anonymous struct>")
		validateStructFields(st, "<anonymous struct>")
		return st, true
	case *InterfaceTypeExpr:
		pn := packageOf(last)
		pkgPath := pn.PkgPath
		var fn *FileNode
		for cur := last; cur != nil; cur = cur.GetParentNode(store) {
			if f, ok := cur.(*FileNode); ok {
				fn = f
				break
			}
		}
		fts := buildFieldTypesAST(store, last, x.Methods, false)
		stampV3InterfaceMethods(fts, shouldCheckInterrealmV3(pn, fn))
		it := &InterfaceType{
			PkgPath: pkgPath,
			// Build without embed naming (embed=false): flattenInterfaceMethods
			// expands embedded interfaces into their method set, making identity
			// the method set rather than the embedded-interface (alias) spelling.
			Methods: flattenInterfaceMethods(fts, pkgPath),
			Generic: x.Generic,
			Mut:     x.isMut,
		}
		validateEmbedDepth(it, "<anonymous interface>")
		validateInterfaceMethods(it, "<anonymous interface>")
		return it, true
	case *MutTypeExpr:
		t := evalStaticType(store, last, x.X)
		if !canBeMut(t) {
			panic(fmt.Sprintf("mut %s is not a type: mut applies only to a pointer, slice, map, interface or func type", t.String()))
		}
		return WithMut(t), true
	case *FieldTypeExpr:
		ft := FieldType{
			Name:    x.Name,
			Type:    evalStaticType(store, last, x.Type),
			MutRecv: x.mutRecv,
		}
		if x.Tag != nil {
			ft.Tag = Tag(evalConst(store, last, x.Tag).GetString())
		}
		return ft, true
	}
	return nil, false
}

// buildFieldTypesAST constructs a []FieldType directly from FieldTypeExprs,
// mirroring doOpFieldType + doOp{Struct,Interface,Func}Type aggregation.
// embed=true mirrors doOpStructType, which names embedded fields per field;
// embed=false mirrors doOpFuncType and the interface path (which leaves embeds
// unnamed and flattens them via flattenInterfaceMethods).
func buildFieldTypesAST(store Store, last BlockNode, fxs FieldTypeExprs, embed bool) []FieldType {
	fts := make([]FieldType, len(fxs))
	for i := range fxs {
		fx := &fxs[i]
		ft := FieldType{
			Name:    fx.Name,
			Type:    evalStaticType(store, last, fx.Type),
			MutRecv: fx.mutRecv,
		}
		if fx.Tag != nil {
			ft.Tag = Tag(evalConst(store, last, fx.Tag).GetString())
		}
		if embed {
			fillEmbeddedName(&ft, fx.Type)
		}
		fts[i] = ft
	}
	return fts
}

// If it is known that the type was already evaluated,
// use this function instead of evalStaticType(store,).
func getType(x Expr) Type {
	if ctx, ok := x.(*constTypeExpr); ok {
		return ctx.Type
	} else if t, ok := x.GetAttribute(ATTR_TYPE_VALUE).(Type); ok {
		return t
	} else {
		panic(fmt.Sprintf(
			"getType() called on expr not yet evaluated with evalStaticType(store,): %s",
			x.String(),
		))
	}
}

// Unlike evalStaticType, x is not expected to be a typeval,
// but rather computes the type OF x.
func evalStaticTypeOf(store Store, last BlockNode, x Expr) Type {
	t := evalStaticTypeOfRaw(store, last, x)

	if tt, ok := t.(*tupleType); ok && len(tt.Elts) == 1 {
		return tt.Elts[0]
	}

	return t
}

// like evalStaticTypeOf() but returns the raw *tupleType for *CallExpr.
func evalStaticTypeOfRaw(store Store, last BlockNode, x Expr) (t Type) {
	if t, ok := x.GetAttribute(ATTR_TYPEOF_VALUE).(Type); ok {
		return t
	} else if _, ok := x.(*constTypeExpr); ok {
		return gTypeType
	} else if ctx, ok := x.(*ConstExpr); ok {
		return ctx.T
	} else {
		pn := packageOf(last)
		// NOTE: do not load the package value from store,
		// because we may be preprocessing in the middle of
		// PreprocessAllFilesAndSaveBlockNodes,
		// and the preprocessor will panic when
		// package values are already there that weren't
		// yet predefined this time around.
		if store != nil && pn.PkgPath != uversePkgPath {
			// Stamp PkgID on PackageValue + Block.
			pid := pn.GetPkgID()
			blk := &Block{
				Source: pn,
			}
			blk.ObjectInfo.SetPkgID(pid)
			pv := &PackageValue{
				// this used pn.NewPackage previously; however, that function
				// additionally calls PrepareNewValues, which is not necessary in this
				// context and incurs in very expensive allocations.
				Block:   blk,
				PkgName: pn.PkgName,
				PkgPath: pn.PkgPath,
				PkgID:   pid,
			}
			pv.ObjectInfo.SetPkgID(pid)
			store = store.BeginTransaction(nil, nil, nil, nil)
			store.SetCachePackage(pv)
		}
		m := NewMachineWithOptions(MachineOptions{
			PkgPath:            pn.PkgPath,
			Store:              store,
			BoundedPanicRender: true,
		})
		t = m.EvalStaticTypeOf(last, x)
		m.Release()
		validateTypeDepth(t, x)
		x.SetAttribute(ATTR_TYPEOF_VALUE, t)
		return t
	}
}

// If it is known that the type was already evaluated,
// use this function instead of evalStaticTypeOf().
func getTypeOf(x Expr) Type {
	if t, ok := x.GetAttribute(ATTR_TYPEOF_VALUE).(Type); ok {
		if tt, ok := t.(*tupleType); ok {
			if len(tt.Elts) != 1 {
				panic(fmt.Sprintf(
					"getTypeOf() only supports *CallExpr with 1 result, got %s",
					tt.String(),
				))
			} else {
				return tt.Elts[0]
			}
		} else {
			return t
		}
	} else {
		panic(fmt.Sprintf(
			"getTypeOf() called on expr not yet evaluated with evalStaticTypeOf(): %s",
			x.String(),
		))
	}
}

// like evalStaticTypeOf() but for list of exprs, and the result
// includes the value if type is TypeKind.
func evalStaticTypedValues(store Store, last BlockNode, xs ...Expr) []TypedValue {
	res := make([]TypedValue, len(xs))
	for i, x := range xs {
		t := evalStaticTypeOf(store, last, x)
		if t != nil && t.Kind() == TypeKind {
			v := evalStaticType(store, last, x)
			res[i] = TypedValue{
				T: t,
				V: toTypeValue(v),
			}
		} else {
			res[i] = TypedValue{
				T: t,
				V: nil,
			}
		}
	}
	return res
}

// errStaticEvalUnsafe is the error tryEvalStatic returns for an expression it
// refuses to evaluate; see isStaticEvalSafe.
var errStaticEvalUnsafe = errors.New("evaluating the expression could run code or read changeable state")

// isStaticEvalSafe reports whether tryEvalStatic may evaluate x: whether
// evaluating it runs no code, and reads nothing that can change after the
// package being preprocessed is deployed. Preprocessing runs at deploy and
// again whenever a node boots (VMKeeper.Initialize), and both must give the
// same result. It decides from the preprocessed expression and declarations
// alone.
//
// That holds for a constant, a name, and a chain of selectors on a name that
// is not an import, possibly through the &x the preprocessor inserts for a
// pointer-receiver method: tryEvalStatic reads those from static blocks and a
// throwaway package. A selector on an import reads the imported package's
// current state, so of those only pkg.F qualifies, with F a function
// declaration, which cannot be assigned to. Anything else may run code or read
// state that can change, and is refused.
func isStaticEvalSafe(store Store, x Expr) bool {
	if sx, ok := x.(*SelectorExpr); ok && isPackageRef(sx.X) {
		return isPackageFuncDecl(store, sx)
	}
	for {
		switch cx := x.(type) {
		case *ConstExpr, *NameExpr:
			return true
		case *SelectorExpr:
			if isPackageRef(cx.X) {
				return false
			}
			x = cx.X
		case *RefExpr:
			x = cx.X
		default:
			return false
		}
	}
}

// isPackageRef reports whether x, the X of a selector, refers to an imported
// package. Preprocessing marks a package name twice, with the *PackageType it
// caches and with ATTR_PACKAGE_PATH; either mark is enough, so that losing one
// cannot make isStaticEvalSafe take a selector on a package for a selector on
// a local name.
func isPackageRef(x Expr) bool {
	if _, ok := cachedStaticTypeOf(x).(*PackageType); ok {
		return true
	}
	return importedPkgPath(x) != ""
}

// isPackageFuncDecl reports whether sx, a selector on an imported package,
// names a function that package declares. It reads declarations only.
//
// Evaluating such a pkg.F can only reject the call, since F never belongs to
// the package being preprocessed; tryEvalStatic still evaluates it so that a
// deploy containing one uses the same gas as before.
func isPackageFuncDecl(store Store, sx *SelectorExpr) bool {
	pkgPath := importedPkgPath(sx.X)
	if pkgPath == "" {
		return false
	}
	nsrcs := store.GetPackageNode(pkgPath).GetBlockNodeForPath(store, sx.Path).GetNameSources()
	i := int(sx.Path.Index)
	return i < len(nsrcs) && nsrcs[i].Type == NSFuncDecl
}

// importedPkgPath returns the path of the package x refers to, or "" if x does
// not refer to an imported package.
func importedPkgPath(x Expr) string {
	switch cx := x.(type) {
	case *NameExpr:
		pkgPath, _ := cx.GetAttribute(ATTR_PACKAGE_PATH).(string)
		return pkgPath
	case *ConstExpr:
		// The test runner refers to the testing package with a *ConstExpr
		// (testingcx in gnovm/pkg/test); see the *PackageType case of the
		// *SelectorExpr leave.
		if pv, ok := cx.V.(*PackageValue); ok {
			return pv.PkgPath
		}
	}
	return ""
}

// Evaluate (but do not memoize) x. May fail for a variety of reasons. It
// refuses an x that is not isStaticEvalSafe, with errStaticEvalUnsafe:
// evaluation runs any code x contains, and reads the current state of any
// package x selects from.
func tryEvalStatic(store Store, pn *PackageNode, last BlockNode, x Expr) (tv TypedValue, err error) {
	if cx, ok := x.(*ConstExpr); ok {
		return cx.TypedValue, nil
	}
	if !isStaticEvalSafe(store, x) {
		return tv, errStaticEvalUnsafe
	}
	// store.GetAllocator() may be nil here — store.BeginTransaction
	// below forks alloc which propagates nil — and that's fine: this
	// PackageValue is a throwaway, never persisted, so a nil (no-op)
	// allocator suffices.
	pv := pn.NewPackage(nil) // throwaway
	store = store.BeginTransaction(nil, nil, nil, nil)
	store.SetCachePackage(pv)
	m := NewMachineWithOptions(MachineOptions{
		PkgPath:            pn.PkgPath,
		Store:              store,
		BoundedPanicRender: true,
	})
	defer m.Release()
	func() {
		// cannot be resolved statically
		defer func() {
			r := recover()
			if r == nil {
				return // no panic: evaluation succeeded, leave err nil
			}
			if e, ok := r.(error); ok {
				err = e
			} else {
				err = fmt.Errorf("recovered panic with: %v", r)
			}
		}()
		// try to evaluate n
		tv = m.EvalStatic(last, x)
	}()
	return
}

func getGnoFuncTypeOf(store Store, it Type) *FuncType {
	return baseOf(it).(*FuncType)
}

func getResultTypedValues(cx *CallExpr) []TypedValue {
	if t, ok := cx.GetAttribute(ATTR_TYPEOF_VALUE).(Type); ok {
		if tt, ok := t.(*tupleType); ok {
			res := make([]TypedValue, len(tt.Elts))
			for i, tte := range tt.Elts {
				res[i] = anyValue(tte)
			}
			return res
		} else {
			panic(fmt.Sprintf(
				"expected *tupleType of *CallExpr but got %v",
				reflect.TypeOf(t)))
		}
	} else {
		panic(fmt.Sprintf(
			"getResultTypedValues() called on call expr not yet evaluated: %s",
			cx.String(),
		))
	}
}

// hasCallOrFuncLit reports whether x contains a function call or a function
// literal. A conversion is not a call, as in Go's rule for constant len and
// cap, but a call inside its operand is. It errs towards true: an expression
// it rejects is evaluated as written.
func hasCallOrFuncLit(store Store, last BlockNode, x Expr) bool {
	found := false
	Transcribe(x, func(ns []Node, ftype TransField, index int, n Node, stage TransStage) (Node, TransCtrl) {
		switch n := n.(type) {
		case *CallExpr:
			if _, ok := baseOf(evalStaticTypeOf(store, last, n.Func)).(*TypeType); ok {
				return n, TRANS_CONTINUE
			}
			found = true
			return n, TRANS_EXIT
		case *FuncLitExpr:
			found = true
			return n, TRANS_EXIT
		}
		return n, TRANS_CONTINUE
	})
	return found
}

// Evaluate constant expressions. Assumes all operands are already defined
// consts; the machine doesn't know whether a value is const or not, so this
// function always returns a *ConstExpr, even if the operands aren't actually
// consts in the code.
//
// No type conversion is done by the machine in general -- operands of
// binary expressions should be converted to become compatible prior
// to evaluation.
//
// NOTE: Generally, conversion happens in a separate step while leaving
// composite exprs/nodes that contain constant expression nodes (e.g. const
// exprs in the rhs of AssignStmts).
//
// Array-related expressions like `len` and `cap` are manually evaluated
// as constants, even if the array itself is not a constant. This evaluation
// is handled independently of the rest of the constant evaluation process,
// bypassing machine.EvalStatic.
func evalConst(store Store, last BlockNode, x Expr) *ConstExpr {
	// TODO: some check or verification for ensuring x
	var cx *ConstExpr
	if clx, ok := x.(*CallExpr); ok {
		// Only len and cap fold here: a conversion such as (*A)(nil) also
		// has one argument of pointer-to-array type.
		var fv *FuncValue
		if fx, ok := clx.Func.(*ConstExpr); ok {
			fv, _ = fx.V.(*FuncValue)
		}
		if fv != nil && fv.PkgPath == uversePkgPath && (fv.Name == "len" || fv.Name == "cap") {
			if ar, ok := arrayOrPtrToArray(evalStaticTypeOf(store, last, clx.Args[0])); ok {
				tv := TypedValue{T: IntType}
				tv.SetInt(int64(ar.Len))
				cx = &ConstExpr{
					Source:     x,
					TypedValue: tv,
				}
			}
		}
	}

	if cx == nil {
		// is constant?  From the machine?
		m := NewMachineWithOptions(MachineOptions{
			PkgPath:            ".dontcare",
			Store:              store,
			BoundedPanicRender: true,
		})
		cv := m.EvalStatic(last, x)
		m.Release()
		// The machine computes with runtime (IEEE) semantics, but a folded
		// expression is a constant, and constants have no signed zero: a
		// float -0 result (e.g. from negation) becomes +0.
		if cv.T != nil {
			switch cv.T.Kind() {
			case Float32Kind:
				if cv.GetFloat32() == softfloat.NegZero32 {
					cv.SetFloat32(0)
				}
			case Float64Kind:
				if cv.GetFloat64() == softfloat.NegZero64 {
					cv.SetFloat64(0)
				}
			}
		}
		cx = &ConstExpr{
			Source:     x,
			TypedValue: cv,
		}
	} else {
		if cx.Source != x {
			panic(fmt.Sprintf("source si diffenrent? %v, %v", cx.Source, x))
		}
	}
	// cx.SetSpan(x.GetSpan())
	setPreprocessed(cx)
	setConstAttrs(cx)
	return cx
}

func toConstTypeExpr(last BlockNode, source Expr, t Type) *constTypeExpr {
	source = unconst(source)
	cx := &constTypeExpr{}
	cx.Last = last
	cx.Source = source
	cx.Type = t
	cx.SetSpan(source.GetSpan())
	setPreprocessed(cx)
	return cx
}

func toConstExpr(source Expr, tv TypedValue) *ConstExpr {
	source = unconst(source)
	cx := &ConstExpr{}
	cx.Source = source
	cx.TypedValue = tv
	cx.SetSpan(source.GetSpan())
	setPreprocessed(cx)
	return cx
}

func unconst(cx Expr) Expr {
	switch cx := cx.(type) {
	case *constTypeExpr:
		return cx.Source
	case *ConstExpr:
		return cx.Source
	default:
		return cx
	}
}

func constInt(source Expr, i int64) *ConstExpr {
	source = unconst(source)
	cx := &ConstExpr{Source: source}
	cx.T = IntType
	cx.SetInt(i)
	setPreprocessed(cx)
	return cx
}

func constUntypedBigint(source Expr, i64 int64) *ConstExpr {
	source = unconst(source)
	cx := &ConstExpr{Source: source}
	cx.T = UntypedBigintType
	cx.V = BigintValue{big.NewInt(i64)}
	setPreprocessed(cx)
	return cx
}

func constNil(source Expr) *ConstExpr {
	source = unconst(source)
	cx := &ConstExpr{Source: source}
	cx.T = nil
	cx.V = nil
	setPreprocessed(cx)
	return cx
}

func setConstAttrs(cx *ConstExpr) {
	cv := &cx.TypedValue
	cx.SetAttribute(ATTR_TYPEOF_VALUE, cv.T)
	if cv.T != nil && cv.T.Kind() == TypeKind {
		if cv.GetType() == nil {
			panic("should not happen")
		}
		cx.SetAttribute(ATTR_TYPE_VALUE, cv.GetType())
	}
}

// This gets set immediately upon preprocess/TRANS_LEAVE.  This means its type
// can be evaluated during TRANS_LEVE, as the node's attribute
// ATTR_PREPROCESSED is already set. But it also makes it a bit of misnomer;
// preprocessing isn't exactly complete.
func setPreprocessed(x Node) Node {
	if x.GetAttribute(ATTR_PREPROCESS_INCOMPLETE) == nil {
		x.SetAttribute(ATTR_PREPROCESSED, true)
	}
	return x
}

func isRealm(ctx BlockNode) bool {
	pn := packageOf(ctx)
	return IsRealmPath(pn.PkgPath)
}

// crossingAllowed reports whether n (a FuncDecl or FuncLitExpr with a
// realm-first-arg signature) is allowed to be a crossing function in ctx.
// Crossing functions are allowed in realm packages OR in any *_test.gno
// file (regardless of package). The test-file carve-out lets `p/` package
// tests declare `func TestXxx(cur realm, t *testing.T)` and pass `cur`
// into newly-migrated methods — production code in `p/` still can't
// define crossing functions.
//
// MsgRun ephemeral `/e/` packages may also declare a crossing top-level
// `main` — the single entry point — so a run script can opt into
// `func main(cur realm)` + `cross(cur)`. Only the FuncDecl named `main`
// is allowed (no helper functions, no function literals), matching the
// ephemeral one-shot model.
func crossingAllowed(ctx BlockNode, n BlockNode) bool {
	if isRealm(ctx) {
		return true
	}
	file := n.GetLocation().File
	if strings.HasSuffix(file, "_test.gno") {
		return true
	}
	if fd, ok := n.(*FuncDecl); ok && fd.Name == "main" {
		if IsEphemeralPath(packageOf(ctx).PkgPath) {
			return true
		}
	}
	return false
}

func packageOf(last BlockNode) *PackageNode {
	for {
		if pn, ok := last.(*PackageNode); ok {
			return pn
		}
		last = last.GetParentNode(nil)
	}
}

func fileOfSafe(last BlockNode) *FileNode {
	for {
		if last == nil {
			return nil
		}
		if fn, ok := last.(*FileNode); ok {
			return fn
		}
		last = last.GetParentNode(nil)
	}
}

func funcOf(last BlockNode) (BlockNode, *FuncTypeExpr) {
	for {
		if flx, ok := last.(*FuncLitExpr); ok {
			return flx, &flx.Type
		} else if fd, ok := last.(*FuncDecl); ok {
			return fd, &fd.Type
		}
		last = last.GetParentNode(nil)
	}
}

func findBreakableNode(last BlockNode, store Store) {
	for last != nil {
		switch last.(type) {
		case *FuncLitExpr, *FuncDecl:
			panic("break statement out of place")
		case *ForStmt:
			return
		case *RangeStmt:
			return
		case *SwitchClauseStmt:
			return
		}

		last = last.GetParentNode(store)
	}
}

func findContinuableNode(last BlockNode, store Store) {
	for last != nil {
		switch last.(type) {
		case *FuncLitExpr, *FuncDecl:
			panic("continue statement out of place")
		case *ForStmt:
			return
		case *RangeStmt:
			return
		}

		last = last.GetParentNode(store)
	}
}

func findBranchLabel(last BlockNode, label Name) (
	bn BlockNode, depth uint8, bodyIdx int,
) {
	for {
		switch cbn := last.(type) {
		case *BlockStmt, *ForStmt, *IfCaseStmt, *RangeStmt, *SelectCaseStmt, *SwitchClauseStmt:
			lbl := cbn.GetLabel()
			if label == lbl {
				bn = cbn
				return
			}
			last = skipFaux(cbn.GetParentNode(nil))
			depth += 1
		case *IfStmt, *SwitchStmt:
			// These are faux blocks -- shouldn't happen.
			panic("unexpected faux blocknode")
		case *FileNode:
			panic("unexpected file blocknode")
		case *PackageNode:
			panic("unexpected package blocknode")
		case *FuncLitExpr:
			body := cbn.GetBody()
			_, bodyIdx = body.GetLabeledStmt(label)
			if bodyIdx != -1 {
				bn = cbn
				return
			}
			panic(fmt.Sprintf(
				"cannot find branch label %q",
				label))
		case *FuncDecl:
			panic(fmt.Sprintf(
				"cannot find branch label %q",
				label))
		default:
			panic("unexpected block node")
		}
	}
}

func findGotoLabel(last BlockNode, label Name) (
	bn BlockNode, blockDepth uint8, frameDepth uint8, bodyIdx int,
) {
	for {
		switch cbn := last.(type) {
		case *IfStmt, *SwitchStmt:
			// These are faux blocks -- shouldn't happen.
			panic("unexpected faux blocknode")
		case *FileNode:
			panic("unexpected file blocknode")
		case *PackageNode:
			panic("unexpected package blocknode")
		case *FuncLitExpr, *FuncDecl:
			body := cbn.GetBody()
			_, bodyIdx = body.GetLabeledStmt(label)
			if bodyIdx != -1 {
				bn = cbn
				return
			} else {
				panic(fmt.Sprintf(
					"cannot find GOTO label %q within current function",
					label))
			}
		case *ForStmt, *RangeStmt, *SwitchClauseStmt:
			body := cbn.GetBody()
			_, bodyIdx = body.GetLabeledStmt(label)
			if bodyIdx != -1 {
				bn = cbn
				return
			} else {
				last = skipFaux(cbn.GetParentNode(nil))
				frameDepth += 1
				blockDepth = 0 // reset
			}
		case *IfCaseStmt, *SelectCaseStmt, *BlockStmt:
			body := cbn.GetBody()
			_, bodyIdx = body.GetLabeledStmt(label)
			if bodyIdx != -1 {
				bn = cbn
				return
			} else {
				last = skipFaux(cbn.GetParentNode(nil))
				// NOTE: frameDepth may be zero or positive.
				blockDepth += 1
			}
		default:
			panic("unexpected block node")
		}
	}
}

func lastDecl(ns []Node) Decl {
	for i := len(ns) - 1; 0 <= i; i-- {
		if d, ok := ns[i].(Decl); ok {
			return d
		}
	}
	return nil
}

func lastSwitch(ns []Node) *SwitchStmt {
	for i := len(ns) - 1; 0 <= i; i-- {
		if d, ok := ns[i].(*SwitchStmt); ok {
			return d
		}
	}
	return nil
}

func asValue(t Type) TypedValue {
	return TypedValue{
		T: gTypeType,
		V: toTypeValue(t),
	}
}

func anyValue(t Type) TypedValue {
	return TypedValue{
		T: t,
		V: nil,
	}
}

func isConst(x Expr) bool {
	_, ok := x.(*ConstExpr)
	return ok
}

// isAddressable reports whether x is addressable, as the Go spec defines it:
// "either a variable, pointer indirection, or slice indexing operation; or a
// field selector of an addressable struct operand; or an array indexing
// operation of an addressable array."
//
// The spec's composite literal exception ("As an exception to the
// addressability requirement, x may also be a (possibly parenthesized)
// composite literal") is deliberately not applied here. A composite literal is
// addressable only as the direct operand of &, never as the base of a
// selector, index, or slice expression. The RefExpr case applies the exception
// at its own call site, which is what keeps &T{} legal while rejecting
// &T{}.field, &[...]T{}[0], and [...]T{}[:].
//
// This is deliberately NOT assertValidAssignLhs: addressable and assignable
// are different sets, and neither contains the other. A map index is
// assignable but not addressable (`m[k] = v` is legal, `&m[k]` is not), so
// reusing that predicate here would re-admit the cases this function exists to
// reject. The converse direction is the useful one -- Go's assignability rule
// is "addressable, or a map index expression" -- but that is a fix to the
// assignment path, not to this one.
func isAddressable(store Store, last BlockNode, x Expr) bool {
	switch cx := x.(type) {
	case *StarExpr:
		// pointer indirection. Not every StarExpr is one: `*T` as a type
		// expression survives preprocess as a StarExpr too (the *StarExpr
		// case above admits a TypeKind operand), and it is the base of a
		// method expression like (*T).M, which is a func value rather than
		// an indirection of anything.
		xt := evalStaticTypeOf(store, last, cx.X)
		return xt != nil && xt.Kind() != TypeKind
	case *NameExpr:
		// a name is addressable only when it denotes a variable. Resolved by
		// Path, not by name, so a later local shadowing a func does not answer
		// for this use. Types and constants were folded before this runs.
		if cx.Path.Type == VPUverse {
			return false
		}
		return !isFuncDeclAt(last.GetBlockNodeForPath(store, cx.Path), cx.Path.Index)
	case *IndexExpr:
		xt := evalStaticTypeOf(store, last, cx.X)
		if xt == nil {
			return false
		}
		switch xt.Kind() {
		case SliceKind:
			return true
		case PointerKind:
			// p[i] on a pointer to array is (*p)[i]. The *IndexExpr case
			// already rewrites it that way, so this is only a fallback.
			return true
		case ArrayKind:
			// an array element is addressable iff the array is.
			return isAddressable(store, last, cx.X)
		default:
			// map and string index expressions never are.
			return false
		}
	case *SelectorExpr:
		switch cx.Path.Type {
		case VPValMethod, VPPtrMethod, VPInterface,
			VPDerefValMethod, VPDerefPtrMethod, VPDerefInterface:
			// a method value is a newly built func value, not a field.
			return false
		case VPField, VPSubrefField, VPDerefField:
			// a field access; addressability follows the base, below.
		case VPBlock:
			// pkg.X: the same rule as the *NameExpr case, asked of the
			// imported package's own block, whose slot for the import holds
			// the *PackageValue.
			if nx, ok := cx.X.(*NameExpr); ok {
				if tv := last.GetSlot(store, nx.Name, true); tv != nil {
					if pv, ok := tv.V.(*PackageValue); ok {
						return !isFuncDeclAt(pv.GetPackageNode(store), cx.Path.Index)
					}
				}
			}
			return isAddressable(store, last, cx.X)
		default:
			// VPUverse, and any path type added later: not a field
			// access, so not addressable. Failing closed here matters --
			// falling through would consult the base instead, and an
			// addressable base would wrongly make the selection
			// addressable.
			return false
		}
		if bt := evalStaticTypeOf(store, last, cx.X); bt != nil &&
			bt.Kind() == PointerKind {
			// implicit indirection: (*p).field.
			return true
		}
		return isAddressable(store, last, cx.X)
	default:
		return false
	}
}

// isFuncDeclAt reports whether slot idx of bn was declared by a func decl.
func isFuncDeclAt(bn BlockNode, idx uint16) bool {
	return bn.GetNameSources()[idx].Type == NSFuncDecl
}

func isConstType(x Expr) bool {
	_, ok := x.(*constTypeExpr)
	return ok
}

// check before convert type
func checkOrConvertType(store Store, last BlockNode, n Node, x *Expr, t Type) {
	if debug {
		debug.Printf("checkOrConvertType, *x: %v:, t:%v \n", *x, t)
	}
	if cx, ok := (*x).(*ConstExpr); ok {
		// A nil t means "no destination type, just default-convert below"
		// (the typeless `var x = <expr>` path and recursive untyped-operand
		// calls). It must be guarded here: checkAssignableTo now panics on a
		// nil dt rather than treating it as a no-op.
		if t != nil {
			// e.g. int(1) == int8(1)
			mustAssignableTo(store, n, cx.T, t)
		}
	} else if bx, ok := (*x).(*BinaryExpr); ok && (bx.Op == SHL || bx.Op == SHR) {
		xt := evalStaticTypeOf(store, last, *x)
		if debug {
			debug.Printf("shift, xt: %v, Op: %v, t: %v \n", xt, bx.Op, t)
		}

		if isUntyped(xt) {
			if t == nil || t.Kind() == InterfaceKind {
				if t != nil {
					// An untyped shift assigned to an interface target takes
					// its default type below, which drops the target on the
					// floor — so assert satisfaction before doing that, or
					// `var r R = 1 << 2` for a non-empty R is only caught at
					// runtime. Checked against xt, not defaultTypeOf(xt), so
					// the diagnostic names the untyped operand.
					mustAssignableTo(store, n, xt, t)
				}
				t = defaultTypeOf(xt)
			}
			// t is the type from context or default.
			bx.assertShiftExprCompatible2(t)

			// Convert untyped to typed.
			checkOrConvertType(store, last, n, &bx.Left, t)
			bx.SetAttribute(ATTR_TYPEOF_VALUE, t) // propagate converted type from left operand to shift expr.
		} else if t != nil {
			mustAssignableTo(store, n, xt, t)
		}
		return
	} else if *x != nil {
		xt := evalStaticTypeOf(store, last, *x)
		if t != nil {
			mustAssignableTo(store, n, xt, t)
		}
		if isUntyped(xt) {
			// Push type into expr if qualifying binary expr.
			if bx, ok := (*x).(*BinaryExpr); ok {
				switch bx.Op {
				case ADD, SUB, MUL, QUO, REM, BAND, BOR, XOR,
					BAND_NOT, LAND, LOR:
					lt := evalStaticTypeOf(store, last, bx.Left)
					rt := evalStaticTypeOf(store, last, bx.Right)
					if t != nil {
						// push t into bx.Left and bx.Right
						checkOrConvertType(store, last, n, &bx.Left, t)
						checkOrConvertType(store, last, n, &bx.Right, t)
						return
					} else { // t is nil, and bx is untyped binary expr.
						if shouldSwapOnSpecificity(lt, rt) {
							// e.g. 1.0<<s + 1
							// The expression '1.0<<s' does not trigger assertions of
							// incompatible types when evaluated alone.
							// However, when evaluating the full expression '1.0<<s + 1'
							// without a specific context type, '1.0<<s' is checked against
							// its default type, the BigDecKind, will trigger assertion failure.
							// so here in checkOrConvertType, shift expression is "finally" checked.
							checkOrConvertType(store, last, n, &bx.Left, nil)
							checkOrConvertType(store, last, n, &bx.Right, lt)
						} else {
							checkOrConvertType(store, last, n, &bx.Left, rt)
							checkOrConvertType(store, last, n, &bx.Right, nil)
						}
					}
					return
				case EQL, LSS, GTR, NEQ, LEQ, GEQ:
					t = BoolType
				default:
					// do nothing
				}
			} else if ux, ok := (*x).(*UnaryExpr); ok {
				xt := evalStaticTypeOf(store, last, *x)
				// check assignable first
				if t != nil {
					mustAssignableTo(store, n, xt, t)
				}

				if t == nil || t.Kind() == InterfaceKind {
					t = defaultTypeOf(xt)
				}
				checkOrConvertType(store, last, n, &ux.X, t)
				return
			}
		}
	}
	// convert recursively
	convertType(store, last, n, x, t)
}

// 1. convert x to t if x is *ConstExpr.
// 2. otherwise, assert that x can be coerced to t.
// NOTE: also see checkOrConvertIntegerKind()
func convertType(store Store, last BlockNode, n Node, x *Expr, t Type) {
	if debug {
		debug.Printf("convertType, *x: %v:, t:%v \n", *x, t)
	}
	if cx, ok := (*x).(*ConstExpr); ok {
		convertConst(store, last, n, cx, t)
	} else if *x != nil {
		xt := evalStaticTypeOf(store, last, *x)
		if isUntyped(xt) {
			if t == nil {
				t = defaultTypeOf(xt)
			}
			// convert x to destination type t
			doConvertType(store, last, x, t)
		} else {
			// x's type differs from t only by name: convert x to t.
			if needsAssignConversion(xt, t) {
				doConvertType(store, last, x, t)
			}
		}
	}
}

// convert x to destination type t
func doConvertType(store Store, last BlockNode, x *Expr, t Type) {
	cx := Expr(Call(toConstTypeExpr(last, *x, t), *x))
	cx = preprocessNested(store, last, cx).(Expr)
	*x = cx
}

// isNamedConversion returns true if assigning a value of type
// xt (rhs) into a value of type t (lhs) entails an implicit type conversion.
// xt is the result of an expression type.
//
// In a few special cases, we should not perform the conversion:
//
//	case 1: the LHS is an interface, which is unnamed, so we should not
//	convert to that even if right is a named type.
//	case 2: isNamedConversion is called within evaluating make() or new()
//	(uverse functions). It returns TypType (generic) which does have IsNamed appropriate
func isNamedConversion(xt, t Type) bool {
	if t == nil {
		t = xt
	}
	// no conversion case 1: the LHS is an interface

	_, c1 := t.(*InterfaceType)

	// no conversion case2: isNamedConversion is called within evaluating make() or new()
	//   (uverse functions)

	_, oktt := t.(*TypeType)
	_, oktt2 := xt.(*TypeType)
	c2 := oktt || oktt2

	if !c1 && !c2 { // carve out above two cases
		// covert right to the type of left if one side is unnamed type and the other side is not

		if t.IsNamed() && !xt.IsNamed() ||
			!t.IsNamed() && xt.IsNamed() {
			return true
		}
	}
	return false
}

// needsAssignConversion reports whether assigning a valueType value to a
// targetType variable converts it, as []string into `type L []string` does.
// Nothing converts into an interface.
func needsAssignConversion(valueType, targetType Type) bool {
	return targetType != nil && targetType.Kind() != InterfaceKind &&
		isNamedConversion(valueType, targetType)
}

// recordAssignConversions sets ATTR_ASSIGN_CONVERT on n: entry i is
// targetTypes[i] where a valueTypes[i] value converts to it, nil elsewhere. It
// sets nothing when none converts.
func recordAssignConversions(n Node, valueTypes, targetTypes []Type) {
	var convertTo []Type
	for i, targetType := range targetTypes {
		if needsAssignConversion(valueTypes[i], targetType) {
			if convertTo == nil {
				convertTo = make([]Type, len(targetTypes))
			}
			convertTo[i] = targetType
		}
	}
	if convertTo != nil {
		n.SetAttribute(ATTR_ASSIGN_CONVERT, convertTo)
	}
}

// recordCommaOkConversions records on `a, ok = m[k]` or `a, ok = x.(T)` what a
// and ok convert to.
func recordCommaOkConversions(store Store, last BlockNode, n *AssignStmt) {
	valueType := evalStaticTypeOf(store, last, n.Rhs[0])
	if tuple, ok := valueType.(*tupleType); ok {
		valueType = tuple.Elts[0]
	}
	convertTo := make([]Type, 2)
	if lhsType := evalStaticTypeOf(store, last, n.Lhs[0]); needsAssignConversion(valueType, lhsType) {
		convertTo[0] = lhsType
	}
	// isNamedConversion misses bool into a declared bool: both count as named.
	if okType, ok := evalStaticTypeOf(store, last, n.Lhs[1]).(*DeclaredType); ok {
		convertTo[1] = okType
	}
	if convertTo[0] != nil || convertTo[1] != nil {
		n.SetAttribute(ATTR_ASSIGN_CONVERT, convertTo)
	}
}

// recordReturnCallConversions records on `return f()` which of f's results
// convert to the result types of the function holding the return.
func recordReturnCallConversions(store Store, enclosingFunc BlockNode, enclosingType *FuncTypeExpr, calleeType *FuncType, n *ReturnStmt) {
	resultTypes := make([]Type, len(calleeType.Results))
	declaredTypes := make([]Type, len(calleeType.Results))
	for i, result := range calleeType.Results {
		resultTypes[i] = result.Type
		declaredTypes[i] = evalStaticType(store, enclosingFunc.GetParentNode(nil), enclosingType.Results[i].Type)
	}
	recordAssignConversions(n, resultTypes, declaredTypes)
}

// rangeKeyValueTypes returns the key and value types a range over rangedType
// gives, or nils for a type no range takes.
func rangeKeyValueTypes(rangedType Type) (keyType, valueType Type) {
	base := baseOf(rangedType)
	// `range &arr` ranges over arr.
	if ptr, ok := base.(*PointerType); ok {
		base = baseOf(ptr.Elem())
	}
	switch typ := base.(type) {
	case *MapType:
		return typ.Key, typ.Value
	case *SliceType, *ArrayType:
		return IntType, typ.Elem()
	case PrimitiveType:
		if typ.Kind() == StringKind {
			return IntType, Int32Type // rune
		}
	}
	return nil, nil
}

// recordRangeConversions records on the loop variables of `for k, v = range x`
// what each converts to.
func recordRangeConversions(store Store, last BlockNode, n *RangeStmt) {
	yieldedKeyType, yieldedValueType := rangeKeyValueTypes(evalStaticTypeOf(store, last, n.X))
	if n.Key != nil && yieldedKeyType != nil {
		if keyTargetType := evalStaticTypeOf(store, last, n.Key); needsAssignConversion(yieldedKeyType, keyTargetType) {
			n.Key.SetAttribute(ATTR_ASSIGN_CONVERT, []Type{keyTargetType})
			n.converts = true
		}
	}
	if n.Value != nil && yieldedValueType != nil {
		if valueTargetType := evalStaticTypeOf(store, last, n.Value); needsAssignConversion(yieldedValueType, valueTargetType) {
			n.Value.SetAttribute(ATTR_ASSIGN_CONVERT, []Type{valueTargetType})
			n.converts = true
		}
	}
}

// checkArrayAllocFits rejects a fixed-size array of element type et and the given
// length whose backing allocation would overflow int64, mirroring the runtime
// allocator's allocMustFit guard (AllocateListArray/AllocateDataArray). Go's
// compiler rejects such an array at compile time ("larger than address space");
// go/types does not, so without this it would only fail at allocation time.
// Called for every fixed-size array form: [N]T, [N]T{...}, and [...]T{idx: v}.
func checkArrayAllocFits(et Type, length int64) {
	if length <= 0 {
		return // negative lengths are rejected earlier (go/types).
	}
	per := arrayItemAllocSize(et)
	if length > (math.MaxInt64-allocArray)/per {
		panic(fmt.Sprintf("type [%d]%s larger than address space", length, et.String()))
	}
}

// like checkOrConvertType(last, x, nil)
func convertIfConst(store Store, last BlockNode, n Node, x Expr) {
	if cx, ok := x.(*ConstExpr); ok {
		convertConst(store, last, n, cx, nil)
	}
}

func convertConst(store Store, last BlockNode, n Node, cx *ConstExpr, t Type) {
	if t != nil && t.Kind() == InterfaceKind {
		if cx.T != nil {
			mustAssignableTo(store, n, cx.T, t)
		}
		t = nil // signifies to convert to default type.
	}
	if isUntyped(cx.T) {
		ConvertUntypedTo(&cx.TypedValue, t)
		setConstAttrs(cx)
	} else if t != nil {
		// e.g. a named type or uint8 type to int for indexing.
		// convertConst's store may be nil (e.g. the Preprocess(nil, ...)
		// special-case in append-iface-nil at line ~1804). The
		// conversion lands in a ConstExpr that isn't persisted directly,
		// so use a nil (no-op) allocator: no stamping needed.
		ConvertTo(nil, store, &cx.TypedValue, t, true)
		setConstAttrs(cx)
	}
}

// Returns any names not yet defined nor predefined in expr.  These happen
// upon transcribe:enter from the top, so value paths cannot be used.  If no
// names are un and x is TypeExpr, evalStaticType(store,last, x) must not
// panic.
//
// NOTE: has no side effects except for the case of composite
// type expressions, which must get preprocessed for inner
// composite type eliding to work.
//
// Args:
//   - direct: If true x must not be a *NameExpr in stack/defining (illegal direct recursion).
//   - elide: For composite type eliding.
//
// Returns:
//   - un: undefined dependency's name if any
//   - directR: if un != "", `direct` passed to final name expr.
//     NOTE: 'direct' is passed through, or becomes overridden with false and
//     passed to higher/later calls in the stack, and the `direct` argument
//     seen at the top of the stack is returned all the way back.
func findUndefinedV(store Store, last BlockNode, x Expr, stack []Name, defining map[Name]struct{}, direct bool, elide Type) (un Name, directR bool) {
	return findUndefinedAny(store, last, x, stack, defining, false, direct, false, elide)
}

func findUndefinedT(store Store, last BlockNode, x Expr, stack []Name, defining map[Name]struct{}, isalias bool, direct bool) (un Name, directR bool) {
	return findUndefinedAny(store, last, x, stack, defining, isalias, direct, true, nil)
}

func findUndefinedAny(store Store, last BlockNode, x Expr, stack []Name, defining map[Name]struct{}, isalias bool, direct bool, astype bool, elide Type) (un Name, directR bool) {
	if debugFind {
		fmt.Printf("findUndefinedAny(%v, %v, %v, isalias=%v, direct=%v, astype=%v, elide=%v\n", x, stack, defining, isalias, direct, astype, elide)
	}
	if x == nil {
		return
	}
	switch cx := x.(type) {
	case *NameExpr:
		if _, ok := UverseNode().GetLocalIndex(cx.Name); ok {
			return
		}
		/*
			if _, ok := defining[cx.Name]; !ok {
				return cx.Name
			}

				else if idx, ok := UverseNode().GetLocalIndex(tx.Name); ok {
					// uverse name
					path := NewValuePathUverse(idx, tx.Name)
					tv := Uverse().GetValueAt(nil, path)
					t = tv.GetType()
				} else {
					// yet undefined
					un = tx.Name
					directR = direct // returns along callstack.
					untype = true
					return
				}
		*/
		// XXX simplify
		if direct {
			if astype {
				if _, ok := defining[cx.Name]; ok {
					panic(fmt.Sprintf("invalid recursive type: %s -> %s",
						Names(stack).Join(" -> "), cx.Name))
				}
				if tv := last.GetSlot(store, cx.Name, true); tv != nil {
					return
				}
			} else {
				if tv := last.GetSlot(store, cx.Name, true); tv != nil {
					return
				}
				return cx.Name, direct
			}
		} else {
			if tv := last.GetSlot(store, cx.Name, true); tv != nil {
				return
			}
		}
		return cx.Name, direct
	case *BasicLitExpr:
		return
	case *BinaryExpr:
		un, directR = findUndefinedV(store, last, cx.Left, stack, defining, direct, nil)
		if un != "" {
			return
		}
		un, directR = findUndefinedV(store, last, cx.Right, stack, defining, direct, nil)
		if un != "" {
			return
		}
	case *SelectorExpr:
		return findUndefinedV(store, last, cx.X, stack, defining, direct, nil)
	case *SliceExpr:
		un, directR = findUndefinedV(store, last, cx.X, stack, defining, direct, nil)
		if un != "" {
			return
		}
		if cx.Low != nil {
			un, directR = findUndefinedV(store, last, cx.Low, stack, defining, direct, nil)
			if un != "" {
				return
			}
		}
		if cx.High != nil {
			un, directR = findUndefinedV(store, last, cx.High, stack, defining, direct, nil)
			if un != "" {
				return
			}
		}
		if cx.Max != nil {
			un, directR = findUndefinedV(store, last, cx.Max, stack, defining, direct, nil)
			if un != "" {
				return
			}
		}
	case *StarExpr: // POINTER & DEREF
		// NOTE: *StarExpr can either mean dereference, or a pointer type.
		// It's not only confusing for new developers, it causes complexity
		// in type checking. A *StarExpr is indirect as a type unless alias.
		if astype {
			return findUndefinedT(store, last, cx.X, stack, defining, isalias, isalias)
		} else {
			return findUndefinedV(store, last, cx.X, stack, defining, direct, nil)
		}
	case *RefExpr:
		return findUndefinedV(store, last, cx.X, stack, defining, direct, nil)
	case *TypeAssertExpr:
		un, directR = findUndefinedV(store, last, cx.X, stack, defining, direct, nil)
		if un != "" {
			return
		}
		return findUndefinedT(store, last, cx.Type, stack, defining, isalias, direct)
	case *UnaryExpr:
		return findUndefinedV(store, last, cx.X, stack, defining, direct, nil)
	case *CompositeLitExpr:
		var ct Type
		if cx.Type == nil {
			panic("should not happen")
			/*
				if elide == nil {
					panic("cannot elide unknown composite type")
				}
				ct = elide
				// When the type expr is elided, .elided is generated.
				tx := Nx(".elided")
				tx.SetSpan(Span{Pos: cx.GetPos(), End: cx.GetPos()})
				cx.Type = toConstTypeExpr(tx, elide)
			*/
		} else {
			un, directR = findUndefinedT(store, last, cx.Type, stack, defining, isalias, astype && direct)
			if un != "" {
				return
			}
			// preprocess now for eliding purposes.
			// TODO recursive preprocessing here is hacky, find a better
			// way.  This cannot be done asynchronously, cuz undefined
			// names ought to be returned immediately to let the caller
			// predefine it.
			cx.Type = preprocessNested(store, last, cx.Type).(Expr) // recursive
			ct = evalStaticType(store, last, cx.Type)
			// elide composite lit element (nested) composite types.
			elideCompositeElements(last, cx, ct)
		}
		switch ct.Kind() {
		case ArrayKind, SliceKind, MapKind:
			for _, kvx := range cx.Elts {
				un, directR = findUndefinedV(store, last, kvx.Key, stack, defining, direct, nil)
				if un != "" {
					return
				}
				un, directR = findUndefinedV(store, last, kvx.Value, stack, defining, direct, ct.Elem())
				if un != "" {
					return
				}
			}
		case StructKind:
			for _, kvx := range cx.Elts {
				un, directR = findUndefinedV(store, last, kvx.Value, stack, defining, direct, nil)
				if un != "" {
					return
				}
			}
		default:
			panic(fmt.Sprintf(
				"unexpected composite lit type %s",
				ct.String()))
		}
	case *FuncLitExpr:
		un, directR = findUndefinedT(store, last, &cx.Type, stack, defining, isalias, astype && isalias)
		if un != "" {
			return
		}
		_, _, found := findLastFunction(last, nil)
		if !found {
			cx.SetAttribute(ATTR_PREPROCESS_SKIPPED, AttrPreprocessFuncLitExpr)
		}
	case *FieldTypeExpr: // FIELD
		return findUndefinedT(store, last, cx.Type, stack, defining, isalias, direct)
	case *ArrayTypeExpr:
		if cx.Len != nil {
			un, directR = findUndefinedV(store, last, cx.Len, stack, defining, direct, nil)
			if un != "" {
				return
			}
		}
		return findUndefinedT(store, last, cx.Elt, stack, defining, isalias, direct)
	case *SliceTypeExpr:
		return findUndefinedT(store, last, cx.Elt, stack, defining, isalias, astype && isalias)
	case *MutTypeExpr:
		return findUndefinedT(store, last, cx.X, stack, defining, isalias, direct)
	case *InterfaceTypeExpr:
		for i := range cx.Methods {
			method := &cx.Methods[i]
			direct2 := false
			if _, ok := method.Type.(*NameExpr); ok {
				direct2 = true
			}
			un, directR = findUndefinedT(store, last, &cx.Methods[i], stack, defining, isalias, direct2)
			if un != "" {
				return
			}
		}
	case *FuncTypeExpr:
		for i := range cx.Params {
			un, directR = findUndefinedT(store, last, &cx.Params[i], stack, defining, isalias, astype && isalias)
			if un != "" {
				return
			}
		}
		for i := range cx.Results {
			un, directR = findUndefinedT(store, last, &cx.Results[i], stack, defining, isalias, astype && isalias)
			if un != "" {
				return
			}
		}
	case *MapTypeExpr: // MAP
		un, directR = findUndefinedT(store, last, cx.Key, stack, defining, isalias, astype && isalias)
		if un != "" {
			return
		}
		// e.g.;
		// type Int = map[Int]IntIllegal;
		// type Int = struct{Int};
		// type Int = *Int;
		un, directR = findUndefinedT(store, last, cx.Value, stack, defining, isalias, isalias)
		if un != "" {
			return
		}
	case *StructTypeExpr: // STRUCT
		for i := range cx.Fields {
			un, directR = findUndefinedT(store, last, &cx.Fields[i], stack, defining, isalias, direct)
			if un != "" {
				return
			}
		}
	case *CallExpr:
		un, directR = findUndefinedV(store, last, cx.Func, stack, defining, direct, nil)
		if un != "" {
			return
		}
		for i := range cx.Args {
			un, directR = findUndefinedV(store, last, cx.Args[i], stack, defining, direct, nil)
			if un != "" {
				return
			}
		}
	case *IndexExpr:
		un, directR = findUndefinedV(store, last, cx.X, stack, defining, direct, nil)
		if un != "" {
			return
		}
		un, directR = findUndefinedV(store, last, cx.Index, stack, defining, direct, nil)
		if un != "" {
			return
		}
	case *constTypeExpr:
		return
	case *ConstExpr:
		return
	default:
		panic(fmt.Sprintf(
			"unexpected expr: %v (%v)",
			x, reflect.TypeOf(x)))
	}
	return
}

// like checkOrConvertType() but for any typed bool kind.
func checkOrConvertBoolKind(store Store, last BlockNode, n Node, x Expr) {
	if cx, ok := x.(*ConstExpr); ok {
		convertConst(store, last, n, cx, BoolType)
	} else if x != nil {
		xt := evalStaticTypeOf(store, last, x)
		checkBoolKind(xt)
	}
}

// assert that xt is a typed bool kind.
func checkBoolKind(xt Type) {
	switch xt.Kind() {
	case BoolKind:
		return // ok
	default:
		panic(fmt.Sprintf(
			"expected typed bool kind, but got %v",
			xt.Kind()))
	}
}

// checkOrConvertIndexKind ensures the expression evaluates to an integer
// and, if it is a constant, ensures it is non-negative.
func checkOrConvertIndexKind(store Store, last BlockNode, n Node, x Expr) {
	if cx, ok := x.(*ConstExpr); ok && cx.TypedValue.Sign() < 0 {
		panic(fmt.Sprintf("invalid argument: index must not be negative: %v", cx.TypedValue))
	}
	checkOrConvertIntegerKind(store, last, n, x)
}

// like checkOrConvertType() but for any typed integer kind.
func checkOrConvertIntegerKind(store Store, last BlockNode, n Node, x Expr) {
	if cx, ok := x.(*ConstExpr); ok {
		convertConst(store, last, n, cx, IntType)
	} else if x != nil {
		xt := evalStaticTypeOf(store, last, x)
		if isUntyped(xt) {
			dt := IntType // Push IntType for untyped.
			checkOrConvertType(store, last, n, &x, dt)
		} else {
			checkIntegerKind(xt)
		}
	}
}

// assert that xt is a typed integer kind.
func checkIntegerKind(xt Type) {
	switch xt.Kind() {
	case IntKind, Int8Kind, Int16Kind, Int32Kind, Int64Kind,
		UintKind, Uint8Kind, Uint16Kind, Uint32Kind, Uint64Kind,
		BigintKind:
		return // ok
	default:
		panic(fmt.Sprintf(
			"expected typed integer kind, but got %v",
			xt.Kind()))
	}
}

// predefineRecursively() recursively defines or predefines (partially defines)
// all package level declaration names. *FuncDecl and *ValueDecl declarations
// are predefined (partially defined) while *ImportDecl and *TypeDecl are fully
// defined.
//
// It assumes that initStaticBlock has been called so that names are pre-reserved.
//
// It does NOT enter function bodies.
//
// This function works for all block nodes and is called for all declarations,
// but in two stages: in the first stage at the file level, and the second
// stage while preprocessing the body of each function.
//
// Returns true if the result was also preprocessed for *ImportDecl, *TypeDecl
// and *ValueDecl. *ValueDecl values are NOT evaluated at this stage. *FuncDecl
// are only partially defined and also only partially preprocessed.
func predefineRecursively(store Store, last BlockNode, d Decl) bool {
	return predefineRecursivelyIndexed(store, last, d, nil)
}

// predefineRecursivelyIndexed is the indexed entry point for PredefineFileSet.
func predefineRecursivelyIndexed(store Store, last BlockNode, d Decl, index *predefineDeclIndex) bool {
	defer doRecover([]BlockNode{last}, d)
	stack := []Name{}
	defining := make(map[Name]struct{})
	direct := true
	return predefineRecursively2(store, last, d, stack, defining, direct, index)
}

// `stack` and `defining` are used for cycle detection. They hold the same data.
// NOTE: `stack` never truncates; a slice is used instead of a map to show a
// helpful message when a circular declaration is found. `defining` is also used as
// a map to ensure best time performance of circular definition detection.
func predefineRecursively2(store Store, last BlockNode, d Decl, stack []Name, defining map[Name]struct{}, direct bool, index *predefineDeclIndex) bool {
	pkg := packageOf(last)

	// NOTE: PredefineFileSet splits multi-value decls like `var a, b = c, d`
	// into individual decls before calling this function, so that GetDeclFor
	// resolves each name to its own standalone decl. Without the split,
	// all names in the original multi-value decl would be added to `defining`,
	// causing false cycle detection for valid DAG dependencies.
	for _, dn := range d.GetDeclNames() {
		if isUverseName(dn) {
			panic(fmt.Sprintf(
				"builtin identifiers cannot be shadowed: %s", dn))
		}
		stack = append(stack, dn)
		defining[dn] = struct{}{}
	}
	// After definition, remove items from map.
	// The stack doesn't need to be truncated because
	// the caller's stack slice remains the same regardless,
	// but the defining map must remove predefined names,
	// otherwise later declarations will fail.
	defer func() {
		for _, dn := range d.GetDeclNames() {
			delete(defining, dn)
		}
	}()

	// recursively predefine any dependencies.
	var un Name // undefined name
	var untype bool
	var directR bool
	// var direct = true // invalid cycle detection
	for {
		un, untype, directR = tryPredefine(store, pkg, last, d, stack, defining, direct)
		if debugFind {
			fmt.Printf("tryPredefine(%v, %v, defining=%v, direct=%v)-->un=%v,untype=%v,direct2=%v\n", d, stack, defining, direct, un, untype, directR)
		}
		if un != "" {
			// `un` is undefined, so define recursively.
			// first, check circularity.
			if _, exists := defining[un]; exists {
				if untype {
					panic(fmt.Sprintf("invalid recursive type: %s -> %s",
						Names(stack).Join(" -> "), un))
				} else {
					panic(fmt.Sprintf("invalid recursive value: %s -> %s",
						Names(stack).Join(" -> "), un))
				}
			}
			// Look up the dependency declaration in the fileset.
			//
			// index is non-nil only when called from PredefineFileSet, the
			// package-level pass where lookups can chain N deep
			// (v0 -> v1 -> ... -> vN) and a live scan per hop is O(N^2).
			// Calls from Preprocess (function-body DeclStmts and the
			// per-file fallback loops) pass nil: on machine paths they run
			// after PredefineFileSet has already defined every package-level
			// name, so this branch is only reached for a name defined
			// nowhere, which is a single scan followed by GetDeclFor's panic.
			var dependency predefineDecl
			if index == nil {
				dependency = lookupPredefineDecl(pkg.FileSet, un)
			} else {
				dependency = index.lookup(un)
			}
			// preprocess if not already preprocessed.
			if !dependency.file.IsInitialized() {
				panic("all types from files in file-set should have already been predefined")
			}
			// predefine dependency recursively.
			// `directR` is passed on.
			predefineRecursively2(store, dependency.file, dependency.decl, stack, defining, directR, index)
		} else {
			break // predefine successfully performed.
		}
	}
	switch cd := d.(type) {
	case *FuncDecl:
		// We cannot Preprocess the body of *FuncDecl as it may
		// refer to package names in any order.
		return false
	case *ValueDecl:
		vd2 := Preprocess(store, last, cd).(*ValueDecl)
		*cd = *vd2
		return true
	case *TypeDecl:
		td2 := Preprocess(store, last, cd).(*TypeDecl)
		*cd = *td2
		return true
	case *ImportDecl:
		id2 := Preprocess(store, last, cd).(*ImportDecl)
		*cd = *id2
		return true
	default:
		panic("should not happen")
	}
}

// If a dependent name is not yet defined, that name is returned; this return
// value is used by the caller to enforce declaration order.
//
// If all dependencies are met, constructs and empty definition value (for a
// *TypeDecl is a TypeValue) and sets it on last. As an exception, *FuncDecls
// will preprocess receiver/argument/result types recursively.
func tryPredefine(store Store, pkg *PackageNode, last BlockNode, d Decl, stack []Name, defining map[Name]struct{}, direct bool) (un Name, untype bool, directR bool) {
	if d.GetAttribute(ATTR_PREDEFINED) == true {
		panic(fmt.Sprintf("decl node already predefined! %v", d))
	}

	// If un is blank, it means the predefine succeeded.
	defer func() {
		if un == "" {
			d.SetAttribute(ATTR_PREDEFINED, true)
		}
	}()

	// NOTE: These happen upon enter from the top,
	// so value paths cannot be used here.
	switch d := d.(type) {
	case *ImportDecl:
		// stdlib internal package
		if strings.HasPrefix(d.PkgPath, "internal/") && !IsStdlib(pkg.PkgPath) {
			panic("cannot import stdlib internal/ package outside of standard library")
		}

		base, isInternal := IsInternalPath(d.PkgPath)
		if isInternal &&
			pkg.PkgPath != base &&
			!strings.HasPrefix(pkg.PkgPath, base+"/") {
			panic("internal/ packages can only be imported by packages rooted at the parent of \"internal\"")
		}

		// NOTE: imports from "pure packages" are actually sometimes
		// allowed, most notably filetests.
		if IsPPackagePath(pkg.PkgPath) && IsRealmPath(d.PkgPath) && !IsTestFile(last.GetLocation().File) {
			panic(fmt.Sprintf("pure package path %q cannot import realm path %q", pkg.PkgPath, d.PkgPath))
		}

		pv := store.GetPackage(d.PkgPath, true)
		if pv == nil {
			panic(fmt.Sprintf(
				"unknown import path %s",
				d.PkgPath))
		}
		switch d.Name {
		case "": // use default
			exp, ok := expectedPkgName(d.PkgPath)
			if !ok {
				// should not happen, because the package exists in the store.
				panic(fmt.Sprintf("invalid pkg path: %q", d.PkgPath))
			}
			if exp != string(pv.PkgName) {
				panic(fmt.Sprintf(
					"package name for %q (%q) doesn't match its expected identifier %q; "+
						"the import declaration must specify an identifier", pv.PkgPath, pv.PkgName, exp))
			}
			d.Name = pv.PkgName
		case blankIdentifier: // no definition
			return
		case ".": // see initStaticBlocks2 (+ #6076): dot imports not allowed
			panic("dot imports not allowed in gno")
		}
		// NOTE imports usually must happen with a file,
		// and so last is usually a *FileNode, but for
		// testing convenience we allow importing
		// directly onto the package.
		last.Define(d.Name, TypedValue{
			T: gPackageType,
			V: pv,
		})
		d.Path = last.GetPathForName(store, d.Name)
	case *ValueDecl:
		// check for blank identifier in type
		// e.g., `var x _`
		if isBlankIdentifier(d.Type) {
			panic("cannot use _ as value or type")
		}
		isalias := false                                                                   // a value decl can't be.
		un, directR = findUndefinedT(store, last, d.Type, stack, defining, isalias, false) // XXX
		if un != "" {
			untype = true
			return
		}
		// NOTE: cyclic *ValueDecl at the package/file level such as
		// `var a, b, c = 1, a, b` was already split up before reaching
		// here, whereas they are illegal inside a function.
		for _, vx := range d.Values {
			un, directR = findUndefinedV(store, last, vx, stack, defining, direct, nil)
			if un != "" {
				untype = false
				return
			}
		}
		for i := range d.NameExprs {
			nx := &d.NameExprs[i]
			if nx.Name == blankIdentifier {
				nx.Path.Name = blankIdentifier
			} else {
				nx.Path = last.GetPathForName(store, nx.Name)
			}
		}
	case *TypeDecl:
		if d.Name == blankIdentifier {
			return
		}
		// before looking for dependencies, predefine empty type.
		last2 := skipFile(last)
		if !isLocallyDefined(last2, d.Name) {
			// construct empty t type
			var t Type
			innerType := d.Type
			hasMut := false
			if mt, ok := innerType.(*MutTypeExpr); ok {
				innerType = mt.X
				hasMut = true
			}
			switch tx := innerType.(type) {
			case *FuncTypeExpr:
				t = &FuncType{}
			case *ArrayTypeExpr:
				t = &ArrayType{}
			case *SliceTypeExpr:
				t = &SliceType{}
			case *InterfaceTypeExpr:
				t = &InterfaceType{}
			case *MapTypeExpr:
				t = &MapType{}
			case *StructTypeExpr:
				t = &StructType{}
			case *StarExpr:
				t = &PointerType{}
			case *NameExpr:
				// check for blank identifier in type
				// e.g., `type T _`
				if isBlankIdentifier(tx) {
					panic("cannot use _ as value or type")
				}
				// do not allow nil as type.
				if tx.Name == "nil" {
					panic("nil is not a type")
				}
				// sanity check.
				if tv := last.GetSlot(store, tx.Name, true); tv != nil {
					t = tv.GetType()
					if dt, ok := t.(*DeclaredType); ok {
						// A type still being declared is reached only
						// back through itself (`type L []M; type M = mut L`);
						// its mut clone is refreshed once it is complete.
						if !dt.sealed && !(hasMut && d.IsAlias && dt.declaring) {
							// predefineRecursively should have
							// already preprocessed dependent types!
							panic("should not happen")
						}
					}
				}
				// set t for proper type.
				if idx, ok := UverseNode().GetLocalIndex(tx.Name); ok {
					// uverse name
					path := NewValuePathUverse(idx, tx.Name)
					tv := Uverse().GetValueAt(nil, path)
					t = tv.GetType()
				}
				if hasMut && t == nil {
					// Target type not yet predefined; resolve dependency first
					// so alias/defined mut types receive the real underlying type.
					un, untype, directR = tx.Name, true, true
					return
				}
			case *SelectorExpr:
				// get package value.
				un, directR = findUndefinedV(store, last, tx.X, stack, defining, false, nil)
				if un != "" {
					untype = true
					return
				}
				pkgName := tx.X.(*NameExpr).Name
				tv := last.GetSlot(store, pkgName, true)
				pv, ok := tv.V.(*PackageValue)
				if !ok {
					panic(fmt.Sprintf(
						"unknown package name %s in %s",
						pkgName,
						tx.String(),
					))
				}
				// check package node for name.
				pn := pv.GetPackageNode(store)
				tx.Path = pn.GetPathForName(store, tx.Sel)
				ptr := pv.GetBlock(store).GetPointerTo(store, tx.Path)
				t = ptr.TV.GetType()
			default:
				panic(fmt.Sprintf(
					"unexpected type declaration type %v",
					reflect.TypeOf(d.Type)))
			}
			if d.IsAlias {
				if hasMut && t != nil {
					t = WithMut(t)
				}
			} else {
				// create new declared type.
				pn := packageOf(last)
				dt := declareWith(pn.PkgPath, last, d.Name, t)
				dt.declaring = true
				t = dt
			}
			// fill in later.
			last2.Define2(true, d.Name, t, asValue(t), NameSource{&d.NameExpr, d, NSTypeDecl, -1})
			d.Path = last.GetPathForName(store, d.Name)
		} // END if !isLocallyDefined(last2, d.Name) {
		// now it is or was locally defined.

		// after predefinitions (for reasonable recursion support),
		// return any undefined dependencies.
		un, directR = findUndefinedAny(
			store, last, d.Type, stack, defining, d.IsAlias, direct, true, nil)
		if un != "" {
			untype = true
			return
		}
		// END *TypeDecl
	case *FuncDecl:
		un, directR = findUndefinedT(store, last, &d.Type, stack, defining, false, false)
		if un != "" {
			untype = true
			return
		}
		if d.IsMethod {
			un, directR = findUndefinedT(store, last, &d.Recv, stack, defining, false, false)
			if un != "" {
				untype = true
				return
			}
			if d.Recv.Name == "" || d.Recv.Name == blankIdentifier {
				panic("d.Recv.Name should have been set in initStaticBlocks")
			}
			d.Recv = *Preprocess(store, last, &d.Recv).(*FieldTypeExpr)
			d.Type = *Preprocess(store, last, &d.Type).(*FuncTypeExpr)
			rft := evalStaticType(store, last, &d.Recv).(FieldType)
			rt := rft.Type
			ft := evalStaticType(store, last, &d.Type).(*FuncType)
			ubft := ft.UnboundType(rft)
			dt := (*DeclaredType)(nil)

			// check base type of receiver type, should not be pointer type or interface type
			assertValidReceiverType := func(t Type) {
				if _, ok := t.(*PointerType); ok {
					panic(fmt.Sprintf("invalid receiver type %v (base type is pointer type)", rt))
				}
				if _, ok := t.(*InterfaceType); ok {
					panic(fmt.Sprintf("invalid receiver type %v (base type is interface type)", rt))
				}
			}

			if pt, ok := rt.(*PointerType); ok {
				assertValidReceiverType(pt.Elem())
				if ddt, ok := pt.Elem().(*DeclaredType); ok {
					assertValidReceiverType(baseOf(ddt))
					dt = ddt
				} else {
					panic("should not happen")
				}
			} else if ddt, ok := rt.(*DeclaredType); ok {
				assertValidReceiverType(baseOf(ddt))
				dt = ddt
			} else {
				panic("should not happen")
			}
			// The body may get altered during preprocessing later.
			methodFV := &FuncValue{
				Type:       ubft,
				IsMethod:   true,
				Source:     d,
				Name:       d.Name,
				Parent:     nil, // set lazily
				FileName:   fileNameOf(last),
				PkgPath:    pkg.PkgPath,
				Crossing:   ft.IsCrossing(),
				body:       d.Body,
				nativeBody: nil,
			}
			// Method FuncValue belongs to the declaring package's
			// realm.
			methodFV.ObjectInfo.SetPkgID(PkgIDFromPkgPath(pkg.PkgPath))
			if !dt.TryDefineMethod(methodFV) {
				// Revert to old function declarations in the package we're preprocessing.
				pkg := packageOf(last)
				pkg.StaticBlock.revertToOld()
				panic(fmt.Sprintf("redeclaration of method %s.%s",
					dt.Name, d.Name))
			}
		} else {
			if d.Name == "init" {
				panic("d.Name 'init' should have been appended with a number in initStaticBlocks")
			}
			// define package-level function.
			ft := &FuncType{}
			// define a FuncValue w/ above type as d.Name.
			// fill in later during *FuncDecl:BLOCK.
			// The body may get altered during preprocessing later.
			fv := &FuncValue{
				Type:       ft,
				IsMethod:   false,
				Source:     d,
				Name:       d.Name,
				Parent:     nil, // set lazily.
				FileName:   fileNameOf(last),
				PkgPath:    pkg.PkgPath,
				Crossing:   false, // gets set after evalStaticType(d.Type)
				body:       d.Body,
				nativeBody: nil,
			}
			// Top-level function FuncValue belongs to the declaring
			// package's realm.
			fv.ObjectInfo.SetPkgID(PkgIDFromPkgPath(pkg.PkgPath))
			// NOTE: fv.body == nil means no body (ie. not even curly braces)
			// len(fv.body) == 0 could mean also {} (ie. no statements inside)
			if fv.body == nil && store != nil {
				fv.nativeBody = store.GetNative(pkg.PkgPath, d.Name)
				if fv.nativeBody == nil {
					panic(fmt.Sprintf("function %s does not have a body but is not natively defined (did you build after pulling from the repository?)", d.Name))
				}
				fv.NativePkg = pkg.PkgPath
				fv.NativeName = d.Name
			}
			// Set placeholder ft and fv.
			pkg.Define(d.Name, TypedValue{
				T: ft,
				V: fv,
			})
			d.Type = *Preprocess(store, last, &d.Type).(*FuncTypeExpr)
			ft2 := evalStaticType(store, last, &d.Type).(*FuncType)
			if !ft.IsZero() {
				// redefining function.
				// make sure the type is the same.
				if ft.TypeID() != ft2.TypeID() {
					panic(fmt.Sprintf(
						"Redefinition (%s) cannot change .T; was %v, new %v",
						d, ft, ft2))
				}
				// keep the orig type.
			} else {
				*ft = *ft2
			}
			fv.Crossing = ft.IsCrossing()
		}
	default:
		panic(fmt.Sprintf(
			"unexpected declaration type %v",
			d.String()))
	}
	// predefine complete.
	return "", false, false // zero values
}

var reExpectedPkgName = regexp.MustCompile(`(?:^|/)([^/]+)(?:/v\d+)?$`)

// expectedPkgName returns the expected default package name from the given
// package path, given its pkgpath.
//
// This is the last part of the pkgpath, ignoring any version specifier at the
// end of the path; for instance, the expected pkg name of net/url is "url";
// the expected pkg name of math/rand/v2 is "rand".
func expectedPkgName(path string) (string, bool) {
	res := reExpectedPkgName.FindStringSubmatch(path)
	if res == nil {
		return "", false
	}
	return res[1], true
}

func skipFaux(bn BlockNode) BlockNode {
	if fauxBlockNode(bn) {
		return bn.GetParentNode(nil)
	}
	return bn
}

func fauxBlockNode(bn BlockNode) bool {
	switch bn.(type) {
	case *IfStmt, *SwitchStmt:
		return true
	}
	return false
}

func fauxChildBlockNode(bn BlockNode) bool {
	switch bn.(type) {
	case *IfCaseStmt, *SwitchClauseStmt:
		return true
	}
	return false
}

func fillNameExprPath(last BlockNode, nx *NameExpr, isDefineLHS bool) {
	if nx.Name == blankIdentifier {
		// Blank name has no path; caller error.
		panic("should not happen")
	}

	// If not DEFINE_LHS, yet is statically undefined, set path from parent.
	if !isDefineLHS {
		if last.GetStaticTypeOf(nil, nx.Name) == nil {
			// NOTE: We cannot simply call last.GetPathForName() as
			// below here, because .GetPathForName() doesn't
			// distinguish between undefined reserved and and
			// (pre)defined variables. See tests/files/define1.go
			// for test case.
			var (
				path      ValuePath
				i         = 0
				fauxChild = 0
			)
			for {
				i++
				if fauxChildBlockNode(last) {
					fauxChild++
				}
				last = last.GetParentNode(nil)
				if last == nil {
					if isUverseName(nx.Name) {
						idx, ok := UverseNode().GetLocalIndex(nx.Name)
						if !ok {
							panic("should not happen")
						}
						nx.Path = NewValuePathUverse(idx, nx.Name)
						return
					} else {
						panic(fmt.Sprintf(
							"name not defined: %s", nx.Name))
					}
				}
				if last.GetStaticTypeOf(nil, nx.Name) == nil {
					continue
				} else {
					path = last.GetPathForName(nil, nx.Name)
					if path.Type != VPBlock {
						panic("expected block value path type; check this is not shadowing a builtin type")
					}
					break
				}
			}
			path.SetDepth(path.Depth + uint8(i) - uint8(fauxChild))
			path.Validate()
			nx.Path = path
			return
		}
	} else if isUverseName(nx.Name) {
		panic(fmt.Sprintf(
			"builtin identifiers cannot be shadowed: %s", nx.Name))
	}
	// Otherwise, set path for name.
	// Uverse name paths get set here as well.
	nx.Path = last.GetPathForName(nil, nx.Name)
}

func skipFile(n BlockNode) BlockNode {
	if fn, ok := n.(*FileNode); ok {
		return packageOf(fn)
	} else {
		return n
	}
}

const curReservedMsg = "`cur` is a contextual keyword: it may only be declared as the first parameter of a crossing function"

// returns "" if not in a file node.
func fileNameOf(n BlockNode) string {
	if n == nil {
		return ""
	}
	fn := fileOfSafe(n)
	if fn == nil {
		return ""
	}
	return fn.FileName
}

func elideCompositeElements(last BlockNode, clx *CompositeLitExpr, clt Type) {
	switch clt := baseOf(clt).(type) {
	case *ArrayType:
		et := clt.Elt
		el := len(clx.Elts)
		for i := range el {
			kvx := &clx.Elts[i]
			elideCompositeExpr(last, &kvx.Value, et)
		}
	case *SliceType:
		et := clt.Elt
		el := len(clx.Elts)
		for i := range el {
			kvx := &clx.Elts[i]
			elideCompositeExpr(last, &kvx.Value, et)
		}
	case *MapType:
		kt := clt.Key
		vt := clt.Value
		el := len(clx.Elts)
		for i := range el {
			kvx := &clx.Elts[i]
			elideCompositeExpr(last, &kvx.Key, kt)
			elideCompositeExpr(last, &kvx.Value, vt)
		}
	case *StructType:
		// Struct fields cannot be elided in Go for
		// legibility, but Gno could support them (e.g. for
		// certain tagged struct fields).
		// TODO: support eliding.
		for _, kvx := range clx.Elts {
			vx := kvx.Value
			if vclx, ok := vx.(*CompositeLitExpr); ok {
				if vclx.Type == nil {
					panic("types cannot be elided in composite literals for struct types")
				}
			}
		}
	default:
		panic(fmt.Sprintf(
			"unexpected composite lit type %s",
			clt.String()))
	}
}

// if *vx is composite lit type, fill in elided type.
// if composite type is pointer type, replace composite
// expression with ref expr.
func elideCompositeExpr(last BlockNode, x *Expr, t Type) {
	if clx, ok := (*x).(*CompositeLitExpr); ok {
		if clx.Type == nil {
			// Make a placeholder name expr.
			tx := Nx(".elided")
			span := Span{Pos: (*x).GetPos(), End: (*x).GetPos()}
			tx.SetSpan(span)
			// Handle implicit &{}.
			if t.Kind() == PointerKind {
				clx.Type = toConstTypeExpr(last, tx, t.Elem())
				// Cache static type for doOpRef; see TRANS_LEAVE *RefExpr.
				clx.SetAttribute(ATTR_TYPEOF_VALUE, t.Elem())
				refx := &RefExpr{X: clx}
				refx.SetAttribute(ATTR_REF_ELEM_TYPE, t.Elem())
				refx.SetSpan(clx.GetSpan())
				*x = refx
				elideCompositeElements(last, clx, t.Elem()) // recurse
			} else {
				clx.Type = toConstTypeExpr(last, tx, t)
				elideCompositeElements(last, clx, t) // recurse
			}
		}
	}
}

// returns number of args, or if arg is a call result,
// the number of results of the return tuple type.
func countNumArgs(store Store, last BlockNode, n *CallExpr) (numArgs int) {
	if len(n.Args) != 1 {
		return len(n.Args)
	} else if cx, ok := n.Args[0].(*CallExpr); ok {
		cxift := evalStaticTypeOf(store, last, cx.Func) // cx (iface) func type
		if cxift.Kind() == TypeKind {
			return 1 // type conversion
		} else {
			cxft := getGnoFuncTypeOf(store, cxift)
			numResults := len(cxft.Results)
			return numResults
		}
	} else {
		return 1
	}
}

// codaInitOrderDeps records ATTR_DECL_DEPS on package-level *ValueDecl and
// *FuncDecl nodes by scanning for all references to other package-level names.
// It must run after preprocess1 (so all NameExpr paths are filled) and before
// codaPackageSelectors (which replaces NameExprs with SelectorExprs).
//
// This is implemented as a separate post-preprocess pass (rather than inline
// within preprocess1) because preprocess1 recursively calls Preprocess for
// inner function literal bodies with a fresh context, losing the enclosing
// declaration. By iterating fn.Decls and transcribing each one, the target
// declaration is always known from the outer loop.
func codaInitOrderDeps(pn *PackageNode, fn *FileNode) {
	if pn.PkgPath == ".uverse" {
		return
	}
	for _, decl := range fn.Decls {
		switch decl.(type) {
		case *FuncDecl, *ValueDecl:
		default:
			continue
		}

		var deps map[Name]struct{}
		addDep := func(name Name) {
			if deps == nil {
				deps = make(map[Name]struct{})
			}
			deps[name] = struct{}{}
		}
		vd, isValueDecl := decl.(*ValueDecl)
		isConstDecl := isValueDecl && vd.Const

		var visit TransformB
		visit = func(
			ns []Node,
			stack []BlockNode,
			last BlockNode,
			ftype TransField,
			index int,
			n Node,
			stage TransStage,
		) (Node, TransCtrl) {
			switch stage {
			case TRANS_ENTER:
				// Skip function literal bodies that were not preprocessed;
				// same guard as the main coda Transcribe in Preprocess.
				if flx, ok := n.(*FuncLitExpr); ok {
					if flx.GetAttribute(ATTR_PREPROCESS_SKIPPED) == AttrPreprocessFuncLitExpr {
						return n, TRANS_SKIP
					}
				}
			case TRANS_LEAVE:
				switch n := n.(type) {
				case *NameExpr:
					// Only track names resolved via the block hierarchy.
					if n.Path.Type != VPBlock {
						return n, TRANS_CONTINUE
					}
					// Ignore blank identifiers.
					if n.Name == blankIdentifier {
						return n, TRANS_CONTINUE
					}
					// Ignore package-name references (e.g. `fmt` in `fmt.Println`).
					if n.GetAttribute(ATTR_PACKAGE_REF) != nil {
						return n, TRANS_CONTINUE
					}
					// Ignore the declaration name itself (LHS of var/const decl).
					if ftype == TRANS_VAR_NAME {
						return n, TRANS_CONTINUE
					}
					// Check that the name is defined at package level.
					dbn := last.GetBlockNodeForPath(nil, n.Path)
					if dbn != pn {
						return n, TRANS_CONTINUE
					}
					// Ignore type declarations; they have no runtime
					// initialization order.
					if li, ok := pn.GetLocalIndex(n.Name); ok {
						if pn.NameSources[li].Type == NSTypeDecl {
							return n, TRANS_CONTINUE
						}
					}
					addDep(n.Name)
				case *ConstExpr:
					// A folded constant hides its source from the
					// transcriber, but len or cap of an array still refers
					// to its operand, at any depth of the fold (len(a)-1),
					// and Go's initialization order counts that reference.
					// A source that is a bare name refers to a const, and
					// consts, like const decls, gate nothing here.
					if _, isName := n.Source.(*NameExpr); n.Source != nil && !isName && !isConstDecl {
						TranscribeB(last, n.Source, visit)
					}
				case *SelectorExpr:
					// Track same-package method calls so that resolveEffectiveDeps
					// can transitively discover vars referenced in method bodies.
					// e.g. `A = T{}.GetB()` records "T.GetB" as a dep of A;
					// resolveEffectiveDeps then walks GetB's body to find B.
					switch n.Path.Type {
					case VPValMethod, VPPtrMethod, VPDerefValMethod, VPDerefPtrMethod:
						// Get the receiver type from ATTR_REF_ELEM_TYPE
						// on the RefExpr, or ATTR_TYPEOF_VALUE on n.X.
						//
						// For auto-addressed receivers (n.X is a synthetic *RefExpr),
						// read from ATTR_REF_ELEM_TYPE. For already-pointer receivers
						// (VPDerefValMethod/VPDerefPtrMethod), n.X is not a RefExpr;
						// fall back to ATTR_TYPEOF_VALUE on the expression itself.
						var xt Type
						var ok bool
						if rx, ok2 := n.X.(*RefExpr); ok2 {
							xt, ok = rx.GetAttribute(ATTR_REF_ELEM_TYPE).(Type)
						}
						if !ok {
							xt, ok = n.X.GetAttribute(ATTR_TYPEOF_VALUE).(Type)
						}
						if !ok {
							break
						}
						// Dereference pointer receiver types.
						if pt, ok2 := xt.(*PointerType); ok2 {
							xt = pt.Elt
						}
						dt, ok := xt.(*DeclaredType)
						if !ok || dt.PkgPath != pn.PkgPath {
							break
						}
						addDep(dt.Name + "." + n.Sel)
					case VPField:
						// VPField is struct-field access (s.F) or an unbound
						// method expression (T.M, (*T).M). Only the latter
						// evaluates n.X as a type, so ATTR_TYPE_VALUE holds
						// the receiver type; struct fields lack it and break.
						rt, ok := n.X.GetAttribute(ATTR_TYPE_VALUE).(Type)
						if !ok {
							break
						}
						// Unwrap a pointer receiver, covering both (*T).M and
						// the pointer-alias form (`type P = *T; P.M`).
						if pt, ok := rt.(*PointerType); ok {
							rt = pt.Elt
						}
						dt, ok := rt.(*DeclaredType)
						if !ok || dt.PkgPath != pn.PkgPath {
							break
						}
						addDep(dt.Name + "." + n.Sel)
					}
				}
			}
			return n, TRANS_CONTINUE
		}
		_ = TranscribeB(fn, decl, visit)

		if deps != nil {
			decl.SetAttribute(ATTR_DECL_DEPS, deps)
		}
	}
}

// resolveDeclDep resolves a dependency name (as stored in ATTR_DECL_DEPS) to
// the corresponding Decl in pn. Method dependencies are encoded as "Type.Method".
func resolveDeclDep(name Name, pn *PackageNode) Decl {
	id, sel, isMethod := strings.Cut(string(name), ".")
	if isMethod {
		li, found := pn.GetLocalIndex(Name(id))
		if !found || pn.NameSources[li].Type != NSTypeDecl {
			panic(fmt.Sprintf("type %s not found in package %s", id, pn.PkgName))
		}
		dt, ok := pn.Types[li].(*DeclaredType)
		if !ok {
			panic(fmt.Sprintf("type %s is not a *DeclaredType in package %s", id, pn.PkgName))
		}
		idx, ok := dt.lookupMethod(Name(sel))
		if !ok {
			panic(fmt.Sprintf("method %s not found in type %s", sel, id))
		}
		return dt.Canonical().Methods[idx].V.(*FuncValue).Source.(*FuncDecl)
	}
	li, found := pn.GetLocalIndex(name)
	if !found {
		panic(fmt.Sprintf("name %s not found in package %s", name, pn.PkgName))
	}
	return pn.NameSources[li].Origin.(Decl)
}

// resolveEffectiveDeps computes, for every Decl reachable from the given
// declarations, the set of *ValueDecl dependencies obtained by collapsing
// FuncDecl edges (FuncDecls are transparent pass-throughs).
//
// The result is a shared cache: cache[d] = list of *ValueDecl that d
// (transitively through FuncDecls) depends on. Each Decl is visited at most
// once across all calls, so total work is O(V+E).
//
// Circular variable dependencies are detected and cause a panic with a
// descriptive chain.
func resolveEffectiveDeps(decls []Decl, pn *PackageNode, fdeclared map[Name]struct{}) map[Decl][]*ValueDecl {
	cache := map[Decl][]*ValueDecl{} // fully resolved
	onStack := map[Decl]bool{}       // grey: currently in DFS path

	// inFDeclared reports whether all names declared by d are already in
	// fdeclared, meaning d has already been initialized.
	inFDeclared := func(d *ValueDecl) bool {
		for _, n := range d.GetDeclNames() {
			if _, ok := fdeclared[n]; !ok {
				return false
			}
		}
		return true
	}

	var walk func(d Decl, path []Name) []*ValueDecl
	walk = func(d Decl, path []Name) []*ValueDecl {
		if res, ok := cache[d]; ok {
			return res
		}
		onStack[d] = true
		m, _ := d.GetAttribute(ATTR_DECL_DEPS).(map[Name]struct{})
		// Sort dependency names for deterministic DFS traversal order.
		names := slices.Collect(maps.Keys(m))
		slices.Sort(names)

		var result []*ValueDecl
		for _, name := range names {
			dep := resolveDeclDep(name, pn)
			switch dep := dep.(type) {
			case *FuncDecl:
				if onStack[dep] {
					// Mutually recursive functions are fine; skip.
					continue
				}
				// Collapse: inherit effective deps from the FuncDecl.
				for _, vd := range walk(dep, append(path, name)) {
					if !slices.Contains(result, vd) {
						result = append(result, vd)
					}
				}
			case *ValueDecl:
				if onStack[dep] {
					bld := strings.Builder{}
					if fn, sourceDecl, ok := pn.FileSet.GetDeclForSafe(path[0]); ok {
						fmt.Fprintf(&bld, "%s/%s:%s: ", pn.PkgPath, fn.FileName, (*sourceDecl).GetSpan().Pos.String())
					}
					bld.WriteString("circular dependency: ")
					for _, n := range path {
						bld.WriteString(string(n))
						bld.WriteString(" -> ")
					}
					bld.WriteString(string(name))
					panic(bld.String())
				}
				// Skip already-initialized decls entirely.
				if len(fdeclared) > 0 && inFDeclared(dep) {
					continue
				}
				if !slices.Contains(result, dep) {
					result = append(result, dep)
				}
				// Recurse into ValueDecl deps to detect cycles and to
				// discover transitive deps through FuncDecl chains rooted
				// in this ValueDecl. Kahn's handles direct ValueDecl→ValueDecl
				// transitivity, but we still need to walk through for cycle
				// detection and for FuncDecl collapse.
				walk(dep, append(path, name))
			default:
				panic(fmt.Sprintf("unexpected gnolang.Decl: %#v", dep))
			}
		}
		delete(onStack, d)
		cache[d] = result
		return result
	}

	for _, d := range decls {
		if _, ok := cache[d]; ok {
			continue
		}
		rootNames := d.GetDeclNames()
		rootName := Name("_")
		if len(rootNames) > 0 {
			rootName = rootNames[0]
		}
		walk(d, []Name{rootName})
	}
	return cache
}

// A name is locally defined on a block node
// if the type is set to anything but nil.
// A predefined name will return false.
// NOTE: the value is not necessarily set statically,
// unless it refers to a type, package, or statically declared func value.
func isLocallyDefined(bn BlockNode, n Name) bool {
	idx, ok := bn.GetLocalIndex(n)
	if !ok {
		return false
	}
	t := bn.GetStaticBlock().Types[idx]
	return t != nil
}

// ----------------------------------------
// setNodeLines & setNodeLocations

func setNodeLines(nn Node) {
	var all Span // if nn has no span defined, derive one from its contents.
	Transcribe(nn, func(ns []Node, ftype TransField, index int, n Node, stage TransStage) (Node, TransCtrl) {
		switch stage {
		case TRANS_ENTER:
			nspan := n.GetSpan()
			if nspan.IsZero() {
				if len(ns) == 0 {
					// Handled by TRANS_LEAVE. Case A.
					return n, TRANS_CONTINUE
				}
				lastSpan := ns[len(ns)-1].GetSpan()
				if lastSpan.IsZero() {
					// Handled by TRANS_LEAVE too. Case B.
					return n, TRANS_CONTINUE
				} else {
					// Derive from parent with .Num++.
					nspan = lastSpan
					nspan.Num += 1
					n.SetSpan(nspan)
					return n, TRANS_CONTINUE
				}
			} else {
				// Expand all with nspan.
				all = all.Union(nspan)
				return n, TRANS_CONTINUE
			}
		case TRANS_LEAVE:
			// TODO: Validate that all spans of elements are
			// strictly contained.
			nspan := n.GetSpan()
			if nspan.IsZero() {
				// Case A: len(ns) == 0
				// Case b: len(ns) > 0.
				n.SetSpan(all)
			}
			return n, TRANS_CONTINUE
		}
		return n, TRANS_CONTINUE
	})
}

// Iterate over all nodes recursively and sets location information
// based on sparse expectations on block nodes, and ensures uniqueness of BlockNode.Locations.
// Ensures uniqueness of BlockNode.Locations.
func setNodeLocations(pkgPath string, fileName string, n Node) {
	if pkgPath == "" || fileName == "" {
		panic("missing package path or file name")
	}
	Transcribe(n, func(ns []Node, ftype TransField, index int, n Node, stage TransStage) (Node, TransCtrl) {
		if stage != TRANS_ENTER {
			return n, TRANS_CONTINUE
		}
		if bn, ok := n.(BlockNode); ok {
			// ensure unique location of blocknode.
			loc := Location{
				PkgPath: pkgPath,
				File:    fileName,
				Span:    bn.GetSpan(),
			}
			bn.SetLocation(loc)
		}
		return n, TRANS_CONTINUE
	})
}

// XXX check node lines, uniqueness of locations,
// and also check location pkgpath and filename.
// Even after this is implemented, locations should not be used for logic.
func checkNodeLinesLocations(pkgPath string, fileName string, n Node) {
	// TODO: XXX
}

// ----------------------------------------
// SaveBlockNodes

// Iterate over all block nodes recursively and saves them.
// Ensures uniqueness of BlockNode.Locations.
func SaveBlockNodes(store Store, fn *FileNode) {
	// First, get the package and file names.
	pn := packageOf(fn)
	pkgPath := pn.PkgPath
	fileName := fn.FileName
	if pkgPath == "" || fileName == "" {
		panic("missing package path or file name")
	}
	// Collect first and publish as one batch: the store seals a batch under a
	// single sealer, and sealing node by node would re-walk the package's type
	// graph once per node.
	// The same walk seals the types held on expressions rather than in a static
	// block; see sealExprTypes for why it belongs here and not at publication.
	sl := newSealer()
	bns := []BlockNode{pn}
	Transcribe(fn, func(ns []Node, ftype TransField, index int, n Node, stage TransStage) (Node, TransCtrl) {
		if stage != TRANS_ENTER {
			return n, TRANS_CONTINUE
		}
		sl.sealExprTypes(n)
		// save node to store if blocknode.
		if bn, ok := n.(BlockNode); ok {
			// Location must exist already.
			loc := bn.GetLocation()
			if loc.IsZero() {
				panic("unexpected zero block node location")
			}
			if loc.PkgPath != pkgPath {
				panic("unexpected pkg path in node location")
			}
			if loc.File != fileName {
				panic("unexpected file name in node location")
			}
			if loc.Line != bn.GetLine() {
				panic("wrong line in block node location")
			}
			if loc.Column != bn.GetColumn() {
				panic("wrong column in block node location")
			}
			// save blocknode.
			bns = append(bns, bn)
		}
		return n, TRANS_CONTINUE
	})
	store.SetBlockNodes(bns)
}

// namedCallee reports whether fx names a top-level function (F, or pkg.F
// marked where the selector resolves), a method expression (T.M), a builtin,
// or a /p/ or stdlib package-level variable (or an element or field of one),
// rather than reading a function value the caller was handed.
func namedCallee(store Store, last BlockNode, fx Expr) bool {
	switch fx := fx.(type) {
	case *ConstExpr:
		return true
	case *NameExpr:
		if fx.Path.Type != VPBlock {
			return fx.Path.Type == VPUverse
		}
		return isNamedAt(last.GetBlockNodeForPath(store, fx.Path), fx.Path.Index)
	case *SelectorExpr:
		if fx.GetAttribute(ATTR_NAMED_CALLEE) == true {
			return true
		}
		if _, ok := evalStaticTypeOf(store, last, fx.X).(*TypeType); ok {
			return true
		}
		return libVar(store, last, fx.X)
	case *IndexExpr:
		return libVar(store, last, fx.X)
	}
	return false
}

// libVar reports whether x reads a /p/ or stdlib package-level variable, or
// an element or field of one. Such a variable is fixed after the package's
// init, so a function read from it is as much named as a declared one.
func libVar(store Store, last BlockNode, x Expr) bool {
	switch x := x.(type) {
	case *NameExpr:
		return x.Path.Type == VPBlock &&
			isLibVarAt(last.GetBlockNodeForPath(store, x.Path), x.Path.Index)
	case *SelectorExpr:
		if x.GetAttribute(ATTR_NAMED_CALLEE) == true {
			return true // pkg.Var, marked where the selector resolved
		}
		return libVar(store, last, x.X)
	case *IndexExpr:
		return libVar(store, last, x.X)
	}
	return false
}

// markFuncHandle marks x, a declared function or method expression used as a
// value, to be wrapped in a FuncHandleExpr; a crossing one needs no handle.
func markFuncHandle(x Expr, t Type) {
	if ft, ok := t.(*FuncType); ok && !ft.IsCrossing() {
		x.SetAttribute(ATTR_FUNC_HANDLE, t)
	}
}

// wrapFuncHandles wraps each marked name in a FuncHandleExpr. It runs before
// codaPackageSelectors, which may replace the name inside the wrapper.
func wrapFuncHandles(n Node) Node {
	return Transcribe(n, func(ns []Node, ftype TransField, index int, n Node, stage TransStage) (Node, TransCtrl) {
		if stage != TRANS_ENTER {
			return n, TRANS_CONTINUE
		}
		if n.GetAttribute(ATTR_PREPROCESS_SKIPPED) == AttrPreprocessFuncLitExpr {
			return n, TRANS_SKIP
		}
		t, ok := n.GetAttribute(ATTR_FUNC_HANDLE).(Type)
		if !ok {
			return n, TRANS_CONTINUE
		}
		n.DelAttribute(ATTR_FUNC_HANDLE)
		hx := &FuncHandleExpr{X: n.(Expr)}
		hx.SetSpan(n.GetSpan())
		hx.SetAttribute(ATTR_TYPEOF_VALUE, t)
		setPreprocessed(hx)
		return hx, TRANS_SKIP
	})
}

// isNamedAt reports whether index in bn is a declared function or a /p/ or
// stdlib package-level variable.
func isNamedAt(bn BlockNode, index uint16) bool {
	return isDeclaredFuncAt(bn, index) || isLibVarAt(bn, index)
}

// isLibVarAt reports whether index in bn is a package-level variable of a /p/
// or stdlib package. A realm's variable does not count: the realm may store a
// function it was handed and call it later.
func isLibVarAt(bn BlockNode, index uint16) bool {
	pn, ok := bn.(*PackageNode)
	if !ok || IsRealmPath(pn.PkgPath) || IsEphemeralPath(pn.PkgPath) {
		return false
	}
	nss := pn.GetNameSources()
	return int(index) < len(nss) && nss[index].Type == NSValueDecl
}

func isDeclaredFuncAt(bn BlockNode, index uint16) bool {
	// A name declared inside a FuncDecl's own block is a receiver, parameter or
	// result (its source is that FuncDecl too), never a declared function.
	if _, ok := bn.(*FuncDecl); ok {
		return false
	}
	nss := bn.GetNameSources()
	if int(index) >= len(nss) {
		return false
	}
	_, ok := nss[index].Origin.(*FuncDecl)
	return ok
}
