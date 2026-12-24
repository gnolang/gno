package gnolang

import (
	"fmt"
	"strings"
)

// EnableInterrealmV3Check forces the Interrealm v3 static type checker and
// mut/scoped parser on for all packages (used only by tests exercising global
// checker-on mode; production packages opt in per-package via gno = "0.10" in
// gnomod.toml per ADR D2).
var EnableInterrealmV3Check = false

// shouldCheckInterrealmV3 reports whether fn/pn opted into Interrealm v3 static
// checking (either via gno = "0.10" in gnomod.toml, a // GNO: 0.10 file
// directive, or the test-only EnableInterrealmV3Check switch).
func shouldCheckInterrealmV3(pn *PackageNode, fn *FileNode) bool {
	if EnableInterrealmV3Check {
		return true
	}
	if fn != nil && fn.GetAttribute(ATTR_INTERREALM_V3) == true {
		return true
	}
	if pn != nil && pn.GetAttribute(ATTR_INTERREALM_V3) == true {
		return true
	}
	return false
}

// isPackageV3 reports whether pkgPath belongs to a package opted into Interrealm v3.
func isPackageV3(store Store, pkgPath string) bool {
	if EnableInterrealmV3Check {
		return true
	}
	if store == nil || pkgPath == "" {
		return false
	}
	pn, ok := store.GetBlockNodeSafe(PackageNodeLocation(pkgPath)).(*PackageNode)
	return ok && pn.GetAttribute(ATTR_INTERREALM_V3) == true
}

// isV3Call reports whether both the calling package and the callee function
// belong to Interrealm v3 (0.10) packages, allowing static `scoped func`
// checking to replace the legacy `byValueReadOnly` loan guard.
func isV3Call(store Store, caller *PackageValue, fv *FuncValue) bool {
	if EnableInterrealmV3Check {
		return true
	}
	if caller == nil || fv == nil {
		return false
	}
	return isPackageV3(store, caller.PkgPath) && isPackageV3(store, fv.PkgPath)
}

// gno 0.10 static & runtime diagnostic messages.
const (
	v3PlainIfaceHides            = "takes a mut/scoped parameter or returns a scoped value"
	refuseV3BoundaryMutParam     = "gno 0.10: exported realm function/crossing signature %s cannot take mut parameter %s"
	refuseV3BoundaryMutResult    = "gno 0.10: exported realm function/crossing signature %s cannot return mut type %s"
	refuseV3BoundaryMutRecv      = "gno 0.10: exported non-crossing realm method %s cannot have mut receiver %s (add cur realm to make it crossing)"
	refuseV3CrossMutRecvUnpinned = "gno 0.10: crossing method %s can have a mut receiver only when its type is a struct or array of this realm, not %s"
	refuseV3BoundaryScopedParam  = "gno 0.10: exported realm function/crossing signature %s cannot take scoped parameter %s"
	refuseV3BoundaryScopedRecv   = "gno 0.10: exported realm method or crossing method %s cannot have scoped receiver %s"
	refuseV3BoundaryScopedRes    = "gno 0.10: function/crossing signature %s cannot return scoped type %s"
	refuseV3ForeignRealmValue    = "gno 0.10: cannot construct, embed, or hold foreign realm %q value type %s outside its defining realm (use pointer *T instead)"
	refuseV3WriteReadOnly        = "gno 0.10: cannot mutate read-only reference %s (requires mut qualifier)"
	refuseV3CallMutMethodRO      = "gno 0.10: cannot call mut method %s on read-only %s (requires mut %s)"
	refuseV3BindMutMethodRO      = "gno 0.10: cannot take mut method value %s on read-only %s (requires mut %s)"
	refuseV3WriteGlobalRealmRO   = "gno 0.10: cannot mutate realm global %s in a read-only function (add cur realm parameter or pass mut data)"
	refuseV3WriteGlobalLitRO     = "gno 0.10: cannot mutate realm global %s here"
	refuseV3WriteGlobalLibRO     = "gno 0.10: cannot mutate /p/ package variable %s after init (/p/ packages are immutable post-init)"
	refuseV3WriteForeignGlobal   = "gno 0.10: cannot mutate another package's variable %s (only its owning realm can write its globals; /p/ packages are immutable after init)"
	refuseV3ROToMut              = "gno 0.10: cannot pass or assign read-only value of type %s where %s is required"
	refuseV3ROValueInIface       = "gno 0.10: cannot use %s as %s through a read-only reference: its value-receiver methods expect its mut fields (use pointer receivers, or pass a mut reference)"
	refuseV3LentToRealm          = "gno 0.10: %s.%s cannot be lent a callback: it is another realm's function (make the callback func(cur realm, ...), and let that realm call it with cross)"
	refuseV3LentToUnchecked      = "gno 0.10: %s.%s cannot be lent a callback: it is gno 0.9 code or declares that parameter without scoped"
	refuseV3ROValueFuncMut       = "gno 0.10: %s takes mut and runs read-only when called as a value, so it could write only fresh objects; call it by name, or pass a scoped func literal that calls it"
	refuseV3HelperValue          = "gno 0.10: %s takes cur and takes or returns mut; it can only be called by name with cur, not with cross or as a value"
	refuseV3LentRecvUnchecked    = "gno 0.10: %s.%s cannot take a scoped receiver: it is gno 0.9 code"
	refuseV3ScopedEscape         = "gno 0.10: scoped value of type %s cannot escape its lexical call frame (%s)"
	refuseV3MutAssertOnRO        = "gno 0.10: cannot perform mutable type assertion %s on read-only interface %s (requires mut any)"
	refuseV3MutAssertOnROIface   = "gno 0.10: cannot perform mutable type assertion %s on read-only interface %s (requires mut %s)"
	refuseV3ROSliceInnerMut      = "gno 0.10: cannot read mut element from read-only slice %s of type %s (mark the slice or variadic parameter mut, e.g. mut []mut T / mut ...mut T)"
	refuseV3MutAssertInRO        = "gno 0.10: cannot perform mutable type assertion %s in a read-only function (only allowed in a crossing function or /p/ library function)"
	refuseV3NonMutIfaceParam     = "gno 0.10: read-only interface method %s cannot take parameter %s (mark the method mut, or use a mut interface)"
	refuseV3NonMutIfaceResult    = "gno 0.10: read-only interface method %s cannot return %s (mark the method mut, or use a mut interface)"
	refuseV3BoundaryMutGlobal    = "gno 0.10: exported realm global %s cannot expose mut type %s"
	refuseV3BoundaryScopedGlobal = "gno 0.10: exported realm global %s cannot expose scoped type %s"
	refuseV3ROLitParam           = "gno 0.10: read-only func literal cannot take mut or scoped parameter %s (use scoped func, or mut func if it is stored or returned)"
	v3WhyLit                     = " (this func literal is read-only: it, or a func that uses it, is stored, returned, assigned again or passed to a parameter that is not `scoped func`)"
	refuseV3MutFuncLost          = "gno 0.10: cannot use %s as %s: calling it changes its own state, so its type must say mut func"
	refuseV3CallROMutFunc        = "gno 0.10: cannot call %s here: calling it changes its own state, and it is read-only here"
	refuseV3MutFuncParam         = "gno 0.10: a mut func cannot take realm or scoped parameter %s: it may be kept and called later"
	refuseV3MutFuncKind          = "gno 0.10: a crossing func type cannot be mut: it already writes its realm"
	refuseV3CrossIfaceMethodMut  = "gno 0.10: crossing interface method %s cannot be marked mut: it already writes its realm"
	v3WhyLitRealm                = " (this func literal is read-only: it, or a func that uses it, is stored, returned, assigned again or passed to a parameter that is not `scoped func`; to write from it, give it a cur realm parameter and call it with cross)"
	v3WhyCapture                 = " (a func that is stored, returned, assigned again or passed to a parameter that is not `scoped func` cannot write a variable declared outside it; to change its own state, give it the type `mut func`)"
	v3ErrMutAssertRO             = "gno 0.10: cannot assert mut %s in read-only mode"
	v3ErrMutAssertImmutable      = "gno 0.10: cannot assert mut %s: object belongs to an immutable package"
	v3ErrMutAssertOwner          = "gno 0.10: cannot assert mut %s: object is owned by another realm"
)

func mutAssertTargetName(t Type) string {
	return strings.TrimPrefix(qualTypeString(t), "mut ")
}

func formatParamDesc(name Name, t Type) string {
	if name == "" || strings.HasPrefix(string(name), ".") {
		return "of type " + qualTypeString(t)
	}
	return string(name) + " of type " + qualTypeString(t)
}

type v3WriteMode uint8

const (
	v3ModeRO   v3WriteMode = iota // Non-crossing realm func or escapable closure
	v3ModeRW                      // Crossing realm func/method, init(), or xfn
	v3ModePoly                    // Post-init /p/ or stdlib function
)

// checkInterrealmV3File runs the two-pass Interrealm v3 static checker on a
// preprocessed FileNode:
//   - Pass 1 (O(|Decls|)): Boundary Laws B1/B2 and R3 on package declarations.
//   - Pass 2 (O(|AST|)):   Intraprocedural body check per function.
func checkInterrealmV3File(store Store, pn *PackageNode, fn *FileNode) {
	if pn == nil || fn == nil {
		return
	}
	pkgPath := pn.PkgPath
	if pkgPath == "" || pkgPath == uversePkgPath || pkgPath == TestingBasePkgPath || strings.HasPrefix(pkgPath, ".") {
		return
	}

	var curNode Node = fn
	defer doRecoverV3([]BlockNode{pn, fn}, &curNode)

	// Pass 1: Package boundary laws (B1, B2) and R3 on declarations.
	checkInterrealmV3Decls(store, pn, fn, &curNode)

	// Pass 2: Intraprocedural body/initializer checks for every package-level
	// var initializer and function/method body in fn.
	for _, d := range fn.Decls {
		curNode = d
		switch decl := d.(type) {
		case *ValueDecl:
			checkInterrealmV3PkgValueDecl(store, pn, fn, decl, inferScopedLocals(store, pn, fn, decl), &curNode)
		case *FuncDecl:
			if decl.Body != nil {
				checkInterrealmV3Func(store, pn, fn, decl, inferScopedLocals(store, pn, fn, decl), &curNode)
			}
		}
	}
}

func doRecoverV3(stack []BlockNode, np *Node) {
	if r := recover(); r != nil {
		if _, ok := r.(*PreprocessError); ok {
			panic(r)
		}
		last := stack[len(stack)-1]
		loc := last.GetLocation()
		if np != nil && *np != nil && !(*np).GetSpan().IsZero() {
			loc.SetSpanOverride((*np).GetSpan())
		}
		var err error
		if rerr, ok := r.(error); ok {
			err = fmt.Errorf("%s: %w", loc.String(), rerr)
		} else {
			err = fmt.Errorf("%s: %v", loc.String(), r)
		}
		panic(&PreprocessError{
			err:   err,
			stack: stack,
		})
	}
}

func checkInterrealmV3PkgValueDecl(store Store, pn *PackageNode, fn *FileNode, vd *ValueDecl, scoped inferredScoped, curNode *Node) {
	if vd == nil || vd.Const || len(vd.Values) == 0 {
		return
	}
	*curNode = vd
	c := &v3Checker{
		store:   store,
		pn:      pn,
		fn:      fn,
		pkgPath: pn.PkgPath,
		blocks:  []BlockNode{pn, fn},
		curNode: curNode,
		scoped:  scoped,
	}
	c.pushScope()
	c.frames = append(c.frames, v3FuncFrame{
		scopeStart: 0,
		mode:       v3ModeRW,
	})

	var declType Type
	if vd.Type != nil {
		declType = evalStaticTypeSafe(store, fn, vd.Type)
		checkNonMutInterfaceTypes(declType, map[Type]bool{})
	}
	if len(vd.Values) == 1 && len(vd.NameExprs) > 1 {
		rhsTypes := c.checkMultiExpr(vd.Values[0])
		for i, nx := range vd.NameExprs {
			var rt Type
			if i < len(rhsTypes) {
				rt = rhsTypes[i]
			}
			if !IsEscapableType(rt) {
				panic(fmt.Sprintf(refuseV3ScopedEscape, qualTypeString(rt), "package variable "+string(nx.Name)))
			}
			vt := declType
			if vt == nil && nx.Name != blankIdentifier {
				vt = pn.GetStaticTypeOf(store, nx.Name)
			}
			if vt != nil {
				c.checkMutCompat(rt, vt)
			}
		}
		return
	}
	for i, val := range vd.Values {
		vt := declType
		varName := "_"
		if i < len(vd.NameExprs) {
			varName = string(vd.NameExprs[i].Name)
			if vt == nil && vd.NameExprs[i].Name != blankIdentifier {
				vt = pn.GetStaticTypeOf(store, vd.NameExprs[i].Name)
			}
		}
		rt := c.checkExpr(val, vt)
		if !IsEscapableType(rt) {
			panic(fmt.Sprintf(refuseV3ScopedEscape, qualTypeString(rt), "package variable "+varName))
		}
		if vt != nil {
			c.checkMutCompat(rt, vt)
		}
	}
}

// ---------------------------------------------------------------------------
// Pass 1: Package Boundary Laws (B1, B2) & R3 on Type/Var/Func Declarations
// ---------------------------------------------------------------------------

func checkInterrealmV3Decls(store Store, pn *PackageNode, fn *FileNode, curNode *Node) {
	pkgPath := pn.PkgPath
	isRealmPkg := IsRealmPath(pkgPath)

	for _, d := range fn.Decls {
		*curNode = d
		switch decl := d.(type) {
		case *TypeDecl:
			if decl.Name == blankIdentifier {
				continue
			}
			t := evalStaticTypeSafe(store, pn, decl.Type)
			if t == nil {
				continue
			}
			// R3: cannot define or alias a type containing a foreign realm struct/array by value.
			if bad, rpath := ForeignRealmPinnedType(t, pkgPath); bad {
				panic(fmt.Sprintf(refuseV3ForeignRealmValue, rpath, t.String()))
			}
			// Check crossing function types; allow top-level interface decls used via `mut I`.
			checkCrossingFuncTypesInType(t, pkgPath, string(decl.Name), map[Type]bool{})
			checkNonMutInterfaceDecl(t)

		case *ValueDecl:
			if decl.Const {
				continue
			}
			for _, nx := range decl.NameExprs {
				if nx.Name == blankIdentifier {
					continue
				}
				vt := pn.GetStaticTypeOf(store, nx.Name)
				if vt == nil {
					continue
				}
				// R3 on globals.
				if bad, rpath := ForeignRealmPinnedType(vt, pkgPath); bad {
					panic(fmt.Sprintf(refuseV3ForeignRealmValue, rpath, vt.String()))
				}
				// Scoped types (realm, scoped func) cannot live in globals.
				if !IsEscapableType(vt) {
					panic(fmt.Sprintf(refuseV3ScopedEscape, qualTypeString(vt), "package variable "+string(nx.Name)))
				}
				if isRealmPkg && isUpper(string(nx.Name)) {
					if ContainsBoundaryMutType(ROProject(vt)) {
						panic(fmt.Sprintf(refuseV3BoundaryMutGlobal, nx.Name, qualTypeString(vt)))
					}
					if ContainsBoundaryScopedType(vt) {
						panic(fmt.Sprintf(refuseV3BoundaryScopedGlobal, nx.Name, qualTypeString(vt)))
					}
				}
				checkCrossingFuncTypesInType(vt, pkgPath, string(nx.Name), map[Type]bool{})
				checkNonMutInterfaceTypes(vt, map[Type]bool{})
			}

		case *FuncDecl:
			ft, ok := evalStaticTypeSafe(store, fn, &decl.Type).(*FuncType)
			if !ok || ft == nil {
				continue
			}
			exported := isUpper(string(decl.Name))
			isBoundary := (isRealmPkg && exported) || ft.IsCrossing()
			// An unexported function that takes cur is reached only by name
			// from its own realm (checkExpr refuses any other use), so mut
			// may pass through its parameters and results.
			mutBoundary := isBoundary && (exported || !isRealmPkg)

			// Check method receiver if method.
			if decl.IsMethod {
				if rft, ok := getTypeSafe(&decl.Recv).(FieldType); ok && rft.Type != nil {
					rt := rft.Type
					if bad, rpath := ForeignRealmPinnedType(rt, pkgPath); bad {
						panic(fmt.Sprintf(refuseV3ForeignRealmValue, rpath, rt.String()))
					}
					// A non-crossing method of an unexported type (sort.Interface's
					// Swap) runs read-only when another realm reaches it (D1).
					// A struct or array value receiver with mut fields is a copy its
					// holder already writes through (D3); another realm reaches it read-only.
					valRecv := !IsMutType(rt) && (rt.Kind() == StructKind || rt.Kind() == ArrayKind)
					if isBoundary && ContainsBoundaryMutType(rt) && (ft.IsCrossing() || (!isUnexportedRecv(rt) && !valRecv)) {
						// Law B1 exception: crossing method on own realm's receiver type may have mut receiver.
						if !ft.IsCrossing() || recvNamedPkgPath(rt) != pkgPath {
							if rt.Kind() != PointerKind {
								panic(fmt.Sprintf(refuseV3BoundaryMutRecv+" (or use a read-only pointer receiver *T)", decl.Name, qualTypeString(rt)))
							}
							panic(fmt.Sprintf(refuseV3BoundaryMutRecv, decl.Name, qualTypeString(rt)))
						}
						// Only R3 keeps other realms from holding a value of the
						// type, which the caller's crossing call would then write.
						if pt, ok := rt.(*PointerType); !ok || !isOwnRealmPinned(pt.Elt, pkgPath) {
							panic(fmt.Sprintf(refuseV3CrossMutRecvUnpinned, decl.Name, qualTypeString(rt)))
						}
					}
					if isBoundary && ContainsBoundaryScopedType(rt) {
						panic(fmt.Sprintf(refuseV3BoundaryScopedRecv, decl.Name, qualTypeString(rt)))
					}
					checkNonMutInterfaceTypes(rt, map[Type]bool{})
				}
			}

			// Check parameters.
			start := 0
			if ft.IsCrossing() {
				start = 1 // param 0 is `cur realm`
			}
			for i := start; i < len(ft.Params); i++ {
				pt := ft.Params[i].Type
				if pt == nil {
					continue
				}
				if bad, rpath := ForeignRealmPinnedType(pt, pkgPath); bad {
					panic(fmt.Sprintf(refuseV3ForeignRealmValue, rpath, pt.String()))
				}
				if isBoundary {
					if mutBoundary && ContainsBoundaryMutType(pt) {
						panic(fmt.Sprintf(refuseV3BoundaryMutParam, decl.Name, formatParamDesc(ft.Params[i].Name, pt)))
					}
					checkNonMutInterfaceTypes(pt, map[Type]bool{})
					if ContainsBoundaryScopedType(pt) {
						panic(fmt.Sprintf(refuseV3BoundaryScopedParam, decl.Name, formatParamDesc(ft.Params[i].Name, pt)))
					}
				} else {
					checkNonMutInterfaceTypes(pt, map[Type]bool{})
				}
				checkCrossingFuncTypesInType(pt, pkgPath, string(decl.Name), map[Type]bool{})
			}

			// Check results.
			for _, rf := range ft.Results {
				rt := rf.Type
				if rt == nil {
					continue
				}
				if bad, rpath := ForeignRealmPinnedType(rt, pkgPath); bad {
					panic(fmt.Sprintf(refuseV3ForeignRealmValue, rpath, rt.String()))
				}
				// No function may return a scoped type (realm or scoped func).
				if !IsEscapableType(rt) || (isBoundary && ContainsBoundaryScopedType(rt)) {
					panic(fmt.Sprintf(refuseV3BoundaryScopedRes, decl.Name, qualTypeString(rt)))
				}
				if mutBoundary && ContainsBoundaryMutType(rt) {
					panic(fmt.Sprintf(refuseV3BoundaryMutResult, decl.Name, qualTypeString(rt)))
				}
				checkCrossingFuncTypesInType(rt, pkgPath, string(decl.Name), map[Type]bool{})
				checkNonMutInterfaceTypes(rt, map[Type]bool{})
			}
		}
	}
}

func checkCrossingFuncTypesInType(t Type, pkgPath, ctxName string, seen map[Type]bool) {
	if t == nil || seen[t] {
		return
	}
	seen[t] = true
	switch ct := t.(type) {
	case *FuncType:
		if ct.IsCrossing() {
			if ct.IsScoped() {
				panic("gno 0.10: crossing function type cannot be scoped")
			}
			for i := 1; i < len(ct.Params); i++ {
				pt := ct.Params[i].Type
				if ContainsBoundaryMutType(pt) {
					panic(fmt.Sprintf(refuseV3BoundaryMutParam, ctxName, formatParamDesc(ct.Params[i].Name, pt)))
				}
				if ContainsBoundaryScopedType(pt) {
					panic(fmt.Sprintf(refuseV3BoundaryScopedParam, ctxName, formatParamDesc(ct.Params[i].Name, pt)))
				}
				if bad, rpath := ForeignRealmPinnedType(pt, pkgPath); bad {
					panic(fmt.Sprintf(refuseV3ForeignRealmValue, rpath, pt.String()))
				}
			}
			for _, rf := range ct.Results {
				rt := rf.Type
				if ContainsBoundaryMutType(rt) {
					panic(fmt.Sprintf(refuseV3BoundaryMutResult, ctxName, qualTypeString(rt)))
				}
				if ContainsBoundaryScopedType(rt) {
					panic(fmt.Sprintf(refuseV3BoundaryScopedRes, ctxName, qualTypeString(rt)))
				}
				if bad, rpath := ForeignRealmPinnedType(rt, pkgPath); bad {
					panic(fmt.Sprintf(refuseV3ForeignRealmValue, rpath, rt.String()))
				}
			}
		}
		for i := range ct.Params {
			checkCrossingFuncTypesInType(ct.Params[i].Type, pkgPath, ctxName, seen)
		}
		for i := range ct.Results {
			checkCrossingFuncTypesInType(ct.Results[i].Type, pkgPath, ctxName, seen)
		}
	case *PointerType:
		checkCrossingFuncTypesInType(ct.Elt, pkgPath, ctxName, seen)
	case *SliceType:
		checkCrossingFuncTypesInType(ct.Elt, pkgPath, ctxName, seen)
	case *ArrayType:
		checkCrossingFuncTypesInType(ct.Elt, pkgPath, ctxName, seen)
	case *MapType:
		checkCrossingFuncTypesInType(ct.Key, pkgPath, ctxName, seen)
		checkCrossingFuncTypesInType(ct.Value, pkgPath, ctxName, seen)
	case *StructType:
		for i := range ct.Fields {
			checkCrossingFuncTypesInType(ct.Fields[i].Type, pkgPath, ctxName, seen)
		}
	case *InterfaceType:
		for i := range ct.Methods {
			checkCrossingFuncTypesInType(ct.Methods[i].Type, pkgPath, ctxName, seen)
		}
	case *DeclaredType:
		checkCrossingFuncTypesInType(ct.Base, pkgPath, ctxName, seen)
	}
}

// checkNonMutInterfaceDecl checks nested types inside a `type I ...` declaration
// while allowing `type I interface { ... }` itself so callers can form `mut I`.
func checkNonMutInterfaceDecl(t Type) {
	if it, ok := baseOf(t).(*InterfaceType); ok {
		seen := map[Type]bool{t: true, it: true}
		for i := range it.Methods {
			m := &it.Methods[i]
			if m.MutRecv == IfaceMethodMut {
				if mft, ok := baseOf(m.Type).(*FuncType); ok && mft.IsCrossing() {
					panic(fmt.Sprintf(refuseV3CrossIfaceMethodMut, m.Name))
				}
			}
			checkNonMutInterfaceTypes(m.Type, seen)
		}
		return
	}
	checkNonMutInterfaceTypes(t, map[Type]bool{})
}

func checkNonMutInterfaceTypes(t Type, seen map[Type]bool) {
	if t == nil || t == gRealmType || t == gRealmType.Base || seen[t] {
		return
	}
	seen[t] = true
	switch ct := t.(type) {
	case *InterfaceType:
		for i := range ct.Methods {
			m := &ct.Methods[i]
			if mft, ok := baseOf(m.Type).(*FuncType); ok {
				if m.MutRecv == IfaceMethodMut && mft.IsCrossing() {
					panic(fmt.Sprintf(refuseV3CrossIfaceMethodMut, m.Name))
				}
				if !ct.Mut && !ct.roFromMut && m.MutRecv != IfaceMethodMut && !mft.IsCrossing() {
					for j := range mft.Params {
						pt := mft.Params[j].Type
						if plainIfaceParamNeedsMut(pt) {
							panic(fmt.Sprintf(refuseV3NonMutIfaceParam, m.Name, formatParamDesc(mft.Params[j].Name, pt)))
						}
					}
					for j := range mft.Results {
						rt := mft.Results[j].Type
						if ContainsBoundaryMutType(rt) || !IsEscapableType(rt) {
							panic(fmt.Sprintf(refuseV3NonMutIfaceResult, m.Name, qualTypeString(rt)))
						}
					}
				}
			}
			checkNonMutInterfaceTypes(m.Type, seen)
		}
	case *FuncType:
		for i := range ct.Params {
			checkNonMutInterfaceTypes(ct.Params[i].Type, seen)
		}
		for i := range ct.Results {
			checkNonMutInterfaceTypes(ct.Results[i].Type, seen)
		}
	case *PointerType:
		checkNonMutInterfaceTypes(ct.Elt, seen)
	case *SliceType:
		checkNonMutInterfaceTypes(ct.Elt, seen)
	case *ArrayType:
		checkNonMutInterfaceTypes(ct.Elt, seen)
	case *MapType:
		checkNonMutInterfaceTypes(ct.Key, seen)
		checkNonMutInterfaceTypes(ct.Value, seen)
	case *StructType:
		for i := range ct.Fields {
			checkNonMutInterfaceTypes(ct.Fields[i].Type, seen)
		}
	case *DeclaredType:
		if ct.isMut {
			if it, ok := ct.Base.(*InterfaceType); ok {
				for i := range it.Methods {
					checkNonMutInterfaceTypes(it.Methods[i].Type, seen)
				}
				return
			}
		}
		checkNonMutInterfaceTypes(ct.Base, seen)
	}
}

func recvNamedPkgPath(rt Type) string {
	if pt, ok := rt.(*PointerType); ok {
		rt = pt.Elt
	}
	if dt, ok := rt.(*DeclaredType); ok {
		return dt.PkgPath
	}
	return ""
}

// isUnexportedRecv reports whether receiver type rt names an unexported type.
func isUnexportedRecv(rt Type) bool {
	if pt, ok := rt.(*PointerType); ok {
		rt = pt.Elt
	}
	dt, ok := rt.(*DeclaredType)
	return ok && !isUpper(string(dt.Name))
}

// isOwnRealmPinned reports whether R3 pins values of t to realm pkgPath.
func isOwnRealmPinned(t Type, pkgPath string) bool {
	pinned, rpath := IsRealmPinned(t)
	return pinned && rpath == pkgPath
}

// ---------------------------------------------------------------------------
// Pass 2: Intraprocedural Body Check
// ---------------------------------------------------------------------------

type v3VarBinding struct {
	typ               Type
	isLocal           bool
	autoPromotedSlice bool
	isCur             bool // the crossing function's cur parameter
	deferrable        bool // a local func a deferred call may hold (inferScopedLocals)
}

type v3FuncFrame struct {
	scopeStart int
	mode       v3WriteMode
	isScoped   bool // true for scoped func(...) closure body
	isCrossing bool // true for xfn crossing closure/func body
	isMut      bool // a `mut func` body: owns what it captures, as a struct its fields
	deferred   bool // a literal deferred in place: holds no scoped capture
	results    []FieldType
	body       []Stmt
	why        string // why this frame is read-only inside one that may write
}

type v3Checker struct {
	store   Store
	pn      *PackageNode
	fn      *FileNode
	pkgPath string
	scopes  []map[Name]v3VarBinding
	frames  []v3FuncFrame
	blocks  []BlockNode
	curNode *Node
	inPlace *FuncLitExpr // the literal a call is about to run where it is written
	deferIn bool         // that call is deferred
	scoped  inferredScoped
}

func (c *v3Checker) curFrame() *v3FuncFrame {
	return &c.frames[len(c.frames)-1]
}

// roReason explains a refused write: the note of the outermost read-only frame
// around the current one, or "" when the function itself may not write.
func (c *v3Checker) roReason() string {
	for i := range c.frames {
		if c.frames[i].why != "" {
			return c.frames[i].why
		}
	}
	return ""
}

// ownGlobalsWritable reports whether the current frame may write its own
// package variables: a crossing or init frame, or a standard library after
// init (its own state, as math/rand's globalRand); a /p/ package may not.
func (c *v3Checker) ownGlobalsWritable() bool {
	mode := c.curFrame().mode
	return mode == v3ModeRW || (mode == v3ModePoly && IsStdlib(c.pkgPath))
}

func (c *v3Checker) curBlock() BlockNode {
	return c.blocks[len(c.blocks)-1]
}

func (c *v3Checker) pushScope() {
	c.scopes = append(c.scopes, make(map[Name]v3VarBinding))
}

func (c *v3Checker) popScope() {
	c.scopes = c.scopes[:len(c.scopes)-1]
}

func (c *v3Checker) bindWith(name Name, t Type, autoPromoted bool) {
	if name == "" || name == blankIdentifier {
		return
	}
	c.scopes[len(c.scopes)-1][name] = v3VarBinding{
		typ:               t,
		isLocal:           true,
		autoPromotedSlice: autoPromoted,
	}
}

func (c *v3Checker) bind(name Name, t Type) {
	c.bindWith(name, t, false)
}

// defineWith handles one left side of `:=`, rhs being its value if known.
func (c *v3Checker) defineWith(lhs Expr, rt Type, rhs Expr) {
	nx, ok := lhs.(*NameExpr)
	if !ok || nx.Name == blankIdentifier {
		return
	}
	if _, bound := c.scopes[len(c.scopes)-1][nx.Name]; bound {
		c.checkAssignPair(lhs, rt)
		return
	}
	if rt == nil {
		// No checker type: bind the declared one, which carries no mut.
		rt = evalStaticTypeOfSafe(c.store, c.curBlock(), nx)
	}
	c.bindWith(nx.Name, rt, false)
	if fl, ok := rhs.(*FuncLitExpr); ok && c.scoped.lits[fl] {
		c.setDeferrable(nx.Name)
	}
}

func (c *v3Checker) setDeferrable(name Name) {
	if b, ok := c.scopes[len(c.scopes)-1][name]; ok {
		b.deferrable = true
		c.scopes[len(c.scopes)-1][name] = b
	}
}

// bindParams binds ft's parameters; a crossing function's first is its cur.
func (c *v3Checker) bindParams(ft *FuncType) {
	for i, p := range ft.Params {
		c.bind(p.Name, p.Type)
		if i == 0 && ft.IsCrossing() && p.Name != "" && p.Name != blankIdentifier {
			b := c.scopes[len(c.scopes)-1][p.Name]
			b.isCur = true
			c.scopes[len(c.scopes)-1][p.Name] = b
		}
	}
}

// bindResults binds named results. A slice result body sets only to fresh
// slices is a fresh local, mut like `var s []T`.
func (c *v3Checker) bindResults(results []FieldType, body []Stmt) {
	for _, r := range results {
		if r.Name == "" || strings.HasPrefix(string(r.Name), ".") {
			continue
		}
		if _, ok := baseOf(r.Type).(*SliceType); ok && !IsMutType(r.Type) && c.freshNamedSlice(r.Name, body) {
			c.bindWith(r.Name, WithMut(r.Type), true)
			continue
		}
		c.bind(r.Name, r.Type)
	}
}

// isNameExpr reports whether x is the bare name n.
func isNameExpr(x Expr, n Name) bool {
	nx, ok := x.(*NameExpr)
	return ok && nx.Name == n
}

// freshNamedSlice reports whether body sets name only to fresh slices; an
// address, method call or closure use of name answers false. A nested `:=`
// declares a new variable; later uses of it are judged as if they were name's.
func (c *v3Checker) freshNamedSlice(name Name, body []Stmt) bool {
	ok := true
	isName := func(x Expr) bool { return isNameExpr(x, name) }
	var top Stmt
	visit := func(_ []Node, _ TransField, _ int, n Node, stage TransStage) (Node, TransCtrl) {
		if !ok {
			return n, TRANS_EXIT
		}
		if stage != TRANS_ENTER {
			return n, TRANS_CONTINUE
		}
		switch x := n.(type) {
		case *FuncLitExpr:
			Transcribe(x, func(_ []Node, _ TransField, _ int, n Node, _ TransStage) (Node, TransCtrl) {
				if nx, is := n.(*NameExpr); is && nx.Name == name {
					ok = false
				}
				return n, TRANS_CONTINUE
			})
			return n, TRANS_SKIP
		case *RefExpr:
			ok = !isName(x.X)
		case *SelectorExpr:
			ok = !isName(x.X)
		case *RangeStmt:
			ok = x.Op == DEFINE || !isName(x.Key) && !isName(x.Value)
		case *AssignStmt:
			if x.Op == DEFINE && n != top {
				break // a new variable in a nested block
			}
			for i, lx := range x.Lhs {
				if isName(lx) {
					ok = ok && len(x.Lhs) == len(x.Rhs) && c.isFreshSlice(x.Rhs[i], name)
				}
			}
		}
		return n, TRANS_CONTINUE
	}
	for _, s := range body {
		if !ok {
			break
		}
		top = s
		Transcribe(s, visit)
	}
	return ok
}

// isFreshSlice reports whether x, set to named result self, is a new slice or
// self resliced or appended to.
func (c *v3Checker) isFreshSlice(x Expr, self Name) bool {
	if isNilLit(x) {
		return true
	}
	switch ex := x.(type) {
	case *ConstExpr:
		return ex.V == nil && ex.T != nil && ex.T.Kind() == SliceKind
	case *NameExpr:
		return ex.Name == self
	case *CompositeLitExpr:
		return true
	case *SliceExpr:
		return c.isFreshSlice(ex.X, self)
	case *CallExpr:
		switch uverseName(ex.Func) {
		case "":
		case "make":
			return true
		case "append":
			return len(ex.Args) > 0 && c.isFreshSlice(ex.Args[0], self)
		default:
			return false
		}
		if len(ex.Args) == 1 && isNilLit(ex.Args[0]) {
			if ft := c.namedType(ex.Func); ft != nil {
				_, ok := baseOf(ft).(*SliceType)
				return ok // []T(nil)
			}
		}
		return c.isStringToSliceConv(ex)
	}
	return false
}

// define handles one left side of `:=`. A name this block already declares
// is re-used by `:=`, so it is an assignment and keeps its first type.
func (c *v3Checker) define(lhs Expr, rt Type) {
	c.defineWith(lhs, rt, nil)
}

// lookupVar searches lexical scopes from innermost to outermost.
// Returns (binding, found, defScope).
func (c *v3Checker) lookupVar(name Name) (v3VarBinding, bool, int) {
	for i := len(c.scopes) - 1; i >= 0; i-- {
		if b, ok := c.scopes[i][name]; ok {
			return b, true, i
		}
	}
	return v3VarBinding{}, false, -1
}

// captureVarInfo inspects EVERY enclosing closure boundary between defScope
// and the current frame (closing F-G rn5 multi-frame scoped-inside-escaping
// capture).
func (c *v3Checker) captureVarInfo(name Name, b v3VarBinding, defScope int, checkEsc bool) (effType Type, fromOuter bool, canWriteVar bool) {
	effType = b.typ
	canWriteVar = true
	for f := 1; f < len(c.frames); f++ {
		fr := &c.frames[f]
		if fr.scopeStart <= defScope {
			continue
		}
		fromOuter = true
		if fr.deferred && checkEsc && !b.deferrable && !IsEscapableType(b.typ) {
			panic(fmt.Sprintf(refuseV3ScopedEscape, qualTypeString(b.typ), "deferred closure capture of "+string(name)))
		}
		if !fr.isScoped {
			if checkEsc && !IsEscapableType(b.typ) {
				panic(fmt.Sprintf(refuseV3ScopedEscape, qualTypeString(b.typ), "closure capture of "+string(name)))
			}
			if !fr.isCrossing && !fr.isMut {
				canWriteVar = false
				effType = ROProject(effType)
			}
		}
	}
	return effType, fromOuter, canWriteVar
}

func checkInterrealmV3Func(store Store, pn *PackageNode, fn *FileNode, fd *FuncDecl, scoped inferredScoped, curNode *Node) {
	*curNode = fd
	ft, ok := evalStaticTypeSafe(store, fn, &fd.Type).(*FuncType)
	if !ok || ft == nil {
		return
	}
	pkgPath := pn.PkgPath
	mode := v3ModeRO
	isInit := strings.HasPrefix(string(fd.Name), "init.")
	var hasMutRecv bool
	var recvType Type
	if fd.IsMethod {
		if rft, ok := getTypeSafe(&fd.Recv).(FieldType); ok {
			recvType = rft.Type
			// A value receiver carries write access through its mut fields,
			// and a scoped one is lent like a scoped parameter.
			hasMutRecv = ContainsBoundaryMutType(rft.Type) || !IsEscapableType(rft.Type)
		}
	}
	if hasMutRecv {
		fd.SetAttribute(ATTR_V3_MUT_RECV, true)
	}
	hasMutOrScopedParam := hasMutRecv
	if !hasMutOrScopedParam {
		for _, p := range ft.Params {
			if ContainsBoundaryMutType(p.Type) || !IsEscapableType(p.Type) {
				hasMutOrScopedParam = true
				break
			}
		}
	}
	switch {
	case isInit:
		// Both /r/ and /p/ init() run in RW(P).
		mode = v3ModeRW
	case ft.IsCrossing():
		mode = v3ModeRW
	case !IsRealmPath(pkgPath):
		// Post-init /p/ or stdlib function runs in Poly mode.
		mode = v3ModePoly
	default:
		// Non-crossing function in a realm runs in RO mode.
		mode = v3ModeRO
	}
	if mode == v3ModeRO {
		if hasMutOrScopedParam {
			fd.SetAttribute(ATTR_V3_RO_IF_VALUE, true)
		} else {
			fd.SetAttribute(ATTR_V3_READONLY, true)
		}
	}

	c := &v3Checker{
		store:   store,
		pn:      pn,
		fn:      fn,
		pkgPath: pkgPath,
		blocks:  []BlockNode{pn, fn, fd},
		curNode: curNode,
		scoped:  scoped,
	}
	c.pushScope()
	c.frames = append(c.frames, v3FuncFrame{
		scopeStart: 0,
		mode:       mode,
		isCrossing: ft.IsCrossing(),
		results:    ft.Results,
		body:       fd.Body,
	})

	// Bind receiver, params, named results.
	if fd.IsMethod && fd.Recv.Name != "" && recvType != nil {
		c.bind(fd.Recv.Name, recvType)
	}
	c.bindParams(ft)
	c.bindResults(ft.Results, fd.Body)

	c.checkBody(fd.Body)
}

func (c *v3Checker) checkBody(body []Stmt) {
	for _, s := range body {
		c.checkStmt(s)
	}
}

func (c *v3Checker) checkStmt(s Stmt) {
	if s == nil {
		return
	}
	prevNode := *c.curNode
	if !s.GetSpan().IsZero() {
		*c.curNode = s
	}
	c.checkStmtInner(s)
	*c.curNode = prevNode
}

func (c *v3Checker) checkStmtInner(s Stmt) {
	switch st := s.(type) {
	case *BlockStmt:
		c.blocks = append(c.blocks, st)
		c.pushScope()
		c.checkBody(st.Body)
		c.popScope()
		c.blocks = c.blocks[:len(c.blocks)-1]

	case *DeclStmt:
		for _, sub := range st.Body {
			c.checkStmt(sub)
		}

	case *ValueDecl:
		if st.Const {
			return
		}
		var declType Type
		if st.Type != nil {
			declType = evalStaticTypeSafe(c.store, c.curBlock(), st.Type)
			if bad, rpath := ForeignRealmPinnedType(declType, c.pkgPath); bad {
				panic(fmt.Sprintf(refuseV3ForeignRealmValue, rpath, declType.String()))
			}
			checkCrossingFuncTypesInType(declType, c.pkgPath, "var declaration", map[Type]bool{})
			checkNonMutInterfaceTypes(declType, map[Type]bool{})
		}
		if len(st.Values) == 1 && len(st.NameExprs) > 1 {
			rhsTypes := c.checkMultiExpr(st.Values[0])
			for i, nx := range st.NameExprs {
				var rt Type
				if i < len(rhsTypes) {
					rt = rhsTypes[i]
				}
				eff := rt
				if declType != nil {
					if IsEscapableType(declType) && !IsEscapableType(rt) {
						panic(fmt.Sprintf(refuseV3ScopedEscape, qualTypeString(rt), "var declaration "+string(nx.Name)))
					}
					c.checkMutCompat(rt, declType)
					eff = declType
				}
				c.bind(nx.Name, eff)
			}
		} else {
			for i, nx := range st.NameExprs {
				var rt Type
				var rhs Expr
				declType := c.scoped.varType(st, i, declType)
				if i < len(st.Values) {
					rhs = st.Values[i]
					rt = c.checkExpr(rhs, declType)
				}
				eff := rt
				autoPromoted := false
				if declType != nil {
					if i < len(st.Values) {
						if IsEscapableType(declType) && !IsEscapableType(rt) {
							panic(fmt.Sprintf(refuseV3ScopedEscape, qualTypeString(rt), "var declaration "+string(nx.Name)))
						}
						c.checkMutCompat(rt, declType)
						eff = declType
						if _, isSlice := baseOf(declType).(*SliceType); isSlice && isNilLit(st.Values[i]) {
							eff, autoPromoted = WithMut(declType), true // `var s []T = nil` is `var s []T`
						}
					} else if _, isSlice := baseOf(declType).(*SliceType); isSlice {
						// A local `var s []T` holds no array: append allocates a fresh
						// one, and a read-only slice assigned later is refused.
						eff = WithMut(declType)
						autoPromoted = true
					} else {
						eff = declType
					}
				} else if i < len(st.Values) {
					if it := nilIfaceConvType(st.Values[i]); it != nil {
						eff = it
					}
				}
				if eff == nil {
					eff = evalStaticTypeOfSafe(c.store, c.curBlock(), &st.NameExprs[i])
				}
				c.bindWith(nx.Name, eff, autoPromoted)
				if c.scoped.vars[scopedVarKey{st, i}] {
					c.setDeferrable(nx.Name)
				}
			}
		}

	case *TypeDecl:
		if st.Name != blankIdentifier {
			if t := evalStaticTypeSafe(c.store, c.curBlock(), st.Type); t != nil {
				if bad, rpath := ForeignRealmPinnedType(t, c.pkgPath); bad {
					panic(fmt.Sprintf(refuseV3ForeignRealmValue, rpath, t.String()))
				}
				checkCrossingFuncTypesInType(t, c.pkgPath, string(st.Name), map[Type]bool{})
				checkNonMutInterfaceDecl(t)
			}
		}

	case *AssignStmt:
		if st.Op == DEFINE {
			if len(st.Rhs) == 1 && len(st.Lhs) > 1 {
				rhsTypes := c.checkMultiExpr(st.Rhs[0])
				for i, lx := range st.Lhs {
					if i < len(rhsTypes) {
						c.define(lx, rhsTypes[i])
					}
				}
			} else {
				rts := make([]Type, len(st.Lhs))
				for i := range st.Lhs {
					if i < len(st.Rhs) {
						rts[i] = c.checkExpr(st.Rhs[i], nil)
						// `x := I(nil)` declares x as I, like `var x I`.
						if it := nilIfaceConvType(st.Rhs[i]); it != nil {
							rts[i] = it
						}
					}
				}
				for i, lx := range st.Lhs {
					var rhs Expr
					if i < len(st.Rhs) {
						rhs = st.Rhs[i]
					}
					c.defineWith(lx, rts[i], rhs)
				}
			}
			return
		}
		// Non-DEFINE assignment (=, +=, -=, etc.): check writability of every LHS.
		if len(st.Rhs) == 1 && len(st.Lhs) > 1 {
			rhsTypes := c.checkMultiExpr(st.Rhs[0])
			for i, lx := range st.Lhs {
				var rt Type
				if i < len(rhsTypes) {
					rt = rhsTypes[i]
				}
				c.checkAssignPair(lx, rt)
			}
		} else {
			for i, lx := range st.Lhs {
				lhsType := c.lhsExpectedType(lx)
				var rt Type
				var rhs Expr
				if i < len(st.Rhs) {
					rhs = st.Rhs[i]
					rt = c.checkExpr(rhs, lhsType)
				}
				c.checkAssignPair(lx, rt)
			}
		}

	case *IncDecStmt:
		c.checkWritableLHS(st.X)

	case *ExprStmt:
		c.checkExpr(st.X, nil)

	case *ReturnStmt:
		results := c.curFrame().results
		if len(st.Results) == 1 && len(results) > 1 {
			rhsTypes := c.checkMultiExpr(st.Results[0])
			for i, rt := range rhsTypes {
				if !IsEscapableType(rt) {
					panic(fmt.Sprintf(refuseV3ScopedEscape, qualTypeString(rt), "return statement"))
				}
				if i < len(results) {
					c.checkMutCompat(rt, results[i].Type)
				}
			}
		} else {
			for i, rx := range st.Results {
				var exp Type
				if i < len(results) {
					exp = results[i].Type
				}
				rt := c.checkExpr(rx, exp)
				if !IsEscapableType(rt) {
					panic(fmt.Sprintf(refuseV3ScopedEscape, qualTypeString(rt), "return statement"))
				}
				if exp != nil {
					c.checkMutCompat(rt, exp)
				}
			}
		}

	case *DeferStmt:
		// ADR §3.2: check deferred call receivers/args and forbid scoped escapes.
		c.checkCall(&st.Call, true)

	case *IfStmt:
		c.blocks = append(c.blocks, st)
		c.pushScope()
		if st.Init != nil {
			c.checkStmt(st.Init)
		}
		if st.Cond != nil {
			c.checkExpr(st.Cond, nil)
		}
		c.blocks = append(c.blocks, &st.Then)
		c.pushScope()
		c.checkBody(st.Then.Body)
		c.popScope()
		c.blocks = c.blocks[:len(c.blocks)-1]
		if len(st.Else.Body) > 0 {
			c.blocks = append(c.blocks, &st.Else)
			c.pushScope()
			c.checkBody(st.Else.Body)
			c.popScope()
			c.blocks = c.blocks[:len(c.blocks)-1]
		}
		c.popScope()
		c.blocks = c.blocks[:len(c.blocks)-1]

	case *ForStmt:
		c.blocks = append(c.blocks, st)
		c.pushScope()
		if st.Init != nil {
			c.checkStmt(st.Init)
		}
		if st.Cond != nil {
			c.checkExpr(st.Cond, nil)
		}
		if st.Post != nil {
			c.checkStmt(st.Post)
		}
		c.pushScope()
		c.checkBody(st.Body)
		c.popScope()
		c.popScope()
		c.blocks = c.blocks[:len(c.blocks)-1]

	case *RangeStmt:
		c.blocks = append(c.blocks, st)
		c.pushScope()
		xt := c.checkExpr(st.X, nil)
		kt, vt := rangeKeyValueTypes(xt)
		if xt != nil {
			kt, vt = viewThrough(xt, kt), viewThrough(xt, vt)
		}
		if st.Op == DEFINE {
			if nx, ok := st.Key.(*NameExpr); ok && kt != nil {
				c.bind(nx.Name, kt)
			}
			if nx, ok := st.Value.(*NameExpr); ok && vt != nil {
				c.bind(nx.Name, vt)
			}
		} else {
			if st.Key != nil {
				c.checkAssignPair(st.Key, kt)
			}
			if st.Value != nil {
				c.checkAssignPair(st.Value, vt)
			}
		}
		c.pushScope()
		c.checkBody(st.Body)
		c.popScope()
		c.popScope()
		c.blocks = c.blocks[:len(c.blocks)-1]

	case *SwitchStmt:
		c.blocks = append(c.blocks, st)
		c.pushScope()
		if st.Init != nil {
			c.checkStmt(st.Init)
		}
		var tagType Type
		if st.X != nil {
			tagType = c.checkExpr(st.X, nil)
			if it := nilIfaceConvType(st.X); it != nil {
				tagType = it
			}
		}
		for i := range st.Clauses {
			cl := &st.Clauses[i]
			c.blocks = append(c.blocks, cl)
			c.pushScope()
			if st.IsTypeSwitch {
				c.checkTypeSwitchMutCases(st, cl, tagType)
			}
			if st.IsTypeSwitch && st.VarName != "" {
				if len(cl.Cases) == 1 {
					if ct, ok := cl.Cases[0].(*constTypeExpr); ok && ct.Type != nil {
						caseT := ct.Type
						*c.curNode = ct
						checkAssertNoEscape(tagType, caseT)
						// Only a top-level mut case is owner-checked at run time;
						// mut below it is stripped, as `a.([1]mut *T)` does.
						if !IsMutType(tagType) || !IsMutType(caseT) {
							caseT = ROProject(caseT)
						}
						c.bind(st.VarName, caseT)
					} else {
						c.bind(st.VarName, tagType)
					}
				} else {
					c.bind(st.VarName, tagType)
				}
			} else {
				for _, cx := range cl.Cases {
					c.checkExpr(cx, nil)
				}
			}
			c.checkBody(cl.Body)
			c.popScope()
			c.blocks = c.blocks[:len(c.blocks)-1]
		}
		c.popScope()
		c.blocks = c.blocks[:len(c.blocks)-1]
	}
}

func (c *v3Checker) checkAssignPair(lhs Expr, rhsType Type) {
	if nx, ok := lhs.(*NameExpr); ok && nx.Name == blankIdentifier {
		return
	}
	isHeapOrOuter := c.checkWritableLHS(lhs)
	if isHeapOrOuter && !IsEscapableType(rhsType) {
		panic(fmt.Sprintf(refuseV3ScopedEscape, qualTypeString(rhsType), "assignment to heap, global, or outer variable"))
	}
	lhsType := c.lhsExpectedType(lhs)
	if lhsType != nil {
		// Assigning a scoped value into any escapable slot (e.g. `func()`, `any`,
		// or non-scoped interface) strips `scoped` and is an escape!
		if IsEscapableType(lhsType) && !IsEscapableType(rhsType) {
			panic(fmt.Sprintf(refuseV3ScopedEscape, qualTypeString(rhsType), "assignment to "+qualTypeString(lhsType)))
		}
		if nx, ok := lhs.(*NameExpr); ok && IsMutType(lhsType) && !IsMutType(rhsType) {
			if b, found, _ := c.lookupVar(nx.Name); found && b.autoPromotedSlice {
				srcType := lhsType.String()
				panic(fmt.Sprintf(refuseV3ROToMut+" (local var %s %s defaults to mut; declare it as %s := ... or var %s %s = ... for a read-only view)",
					qualTypeString(rhsType), qualTypeString(lhsType), nx.Name, srcType, nx.Name, nx.Name, srcType))
			}
		}
		c.checkMutCompat(rhsType, lhsType)
	}
}

func (c *v3Checker) refuseWriteOwnGlobal(name string) {
	if !IsRealmPath(c.pkgPath) && !IsEphemeralPath(c.pkgPath) {
		panic(fmt.Sprintf(refuseV3WriteGlobalLibRO, name))
	}
	if why := c.roReason(); why != "" {
		panic(fmt.Sprintf(refuseV3WriteGlobalLitRO, name) + why)
	}
	panic(fmt.Sprintf(refuseV3WriteGlobalRealmRO, name))
}

func (c *v3Checker) refuseMutMethodRO(sx *SelectorExpr, recvT Type, isCall bool) {
	var recvStr string
	if recvT == nil {
		recvStr = userExprString(sx.X, c.pkgPath)
	} else {
		recvStr = qualTypeString(recvT)
	}
	clean := strings.TrimPrefix(recvStr, "read-only ")
	if after, ok := strings.CutPrefix(clean, "*read-only "); ok {
		clean = "*" + after
	}
	if isCall {
		panic(fmt.Sprintf(refuseV3CallMutMethodRO, sx.Sel, clean, clean))
	}
	panic(fmt.Sprintf(refuseV3BindMutMethodRO, sx.Sel, clean, clean))
}

// isNilLit reports whether x is the untyped nil, as written; a parameter or
// variable named nil is not.
func isNilLit(x Expr) bool {
	if cx, ok := x.(*ConstExpr); ok {
		nx, ok := cx.Source.(*NameExpr)
		return ok && nx.Name == "nil"
	}
	nx, ok := x.(*NameExpr)
	return ok && nx.Name == "nil" && nx.Path.Type == VPUverse
}

// checkWritableLHS verifies that lhs is a legal write target and returns true
// if the target resides on the heap, in a package global, or in an outer
// function's frame (which forbids storing non-escapable scoped values).
func (c *v3Checker) checkWritableLHS(lhs Expr) bool {
	if lhs != nil && !lhs.GetSpan().IsZero() {
		*c.curNode = lhs
	}
	switch lx := lhs.(type) {
	case *NameExpr:
		if lx.Name == blankIdentifier {
			return false
		}
		if b, found, defScope := c.lookupVar(lx.Name); found {
			if b.isCur {
				panic("cannot reassign the crossing `cur` parameter")
			}
			_, fromOuter, canWriteVar := c.captureVarInfo(lx.Name, b, defScope, true)
			if fromOuter {
				if !canWriteVar {
					// fn_esc cannot mutate outer captured variables (even inside nested scoped literals).
					why := c.roReason()
					if why == "" || why == v3WhyLit || why == v3WhyLitRealm {
						why = v3WhyCapture
					}
					panic(fmt.Sprintf(refuseV3WriteReadOnly, lx.Name) + why)
				}
				return true
			}
			return false
		}
		// Package-level global variable.
		if !c.ownGlobalsWritable() {
			c.refuseWriteOwnGlobal(string(lx.Name))
		}
		return true

	case *StarExpr:
		pt := c.checkExpr(lx.X, nil)
		if !IsMutType(pt) {
			panic(fmt.Sprintf(refuseV3WriteReadOnly, userExprString(lx, c.pkgPath)))
		}
		return true

	case *IndexExpr:
		xt := c.checkExpr(lx.X, nil)
		kt := c.checkExpr(lx.Index, nil)
		switch bt := baseOf(xt).(type) {
		case *MapType:
			if !IsMutType(xt) {
				panic(fmt.Sprintf(refuseV3WriteReadOnly, userExprString(lx, c.pkgPath)))
			}
			if bt.Key != nil {
				if !IsEscapableType(kt) {
					panic(fmt.Sprintf(refuseV3ScopedEscape, qualTypeString(kt), "map key"))
				}
				c.checkMutCompat(kt, bt.Key)
			}
			return true
		case *SliceType, *PointerType:
			if !IsMutType(xt) {
				panic(fmt.Sprintf(refuseV3WriteReadOnly, userExprString(lx, c.pkgPath)))
			}
			return true
		case *ArrayType:
			return c.checkWritableLHS(lx.X)
		}
		return true

	case *SelectorExpr:
		if lx.Path.Type == VPBlock {
			if c.isForeignPkgSel(lx) { // through any path; preprocess refuses only `pkg.X = v`
				panic(fmt.Sprintf(refuseV3WriteForeignGlobal, userExprString(lx, c.pkgPath)))
			}
			if !c.ownGlobalsWritable() {
				c.refuseWriteOwnGlobal(userExprString(lx, c.pkgPath))
			}
			return true
		}
		xt := c.checkExpr(lx.X, nil)
		if xt != nil && xt.Kind() == PointerKind {
			if !IsMutType(xt) {
				panic(fmt.Sprintf(refuseV3WriteReadOnly, userExprString(lx, c.pkgPath)))
			}
			return true
		}
		// Value struct field write: base struct must itself be writable.
		return c.checkWritableLHS(lx.X)

	default:
		return false
	}
}

func (c *v3Checker) lhsExpectedType(lhs Expr) Type {
	switch lx := lhs.(type) {
	case *NameExpr:
		if lx.Name == blankIdentifier {
			return nil
		}
		if b, found, _ := c.lookupVar(lx.Name); found && b.typ != nil {
			return b.typ
		} else if gt := c.pn.GetStaticTypeOf(c.store, lx.Name); gt != nil {
			return c.ownGlobalType(lx.Name, gt)
		}
	case *IndexExpr:
		if xt := c.checkExpr(lx.X, nil); xt != nil {
			return indexElemType(xt)
		}
	case *StarExpr:
		if pt := c.checkExpr(lx.X, nil); pt != nil && pt.Kind() == PointerKind {
			return pt.Elem()
		}
	case *SelectorExpr:
		if lx.Path.Type == VPBlock {
			if !c.isForeignPkgSel(lx) {
				if gt := c.pn.GetStaticTypeOf(c.store, lx.Sel); gt != nil {
					return c.ownGlobalType(lx.Sel, gt)
				}
			}
		} else {
			if xt := c.checkExpr(lx.X, nil); xt != nil {
				if pt, ok := baseOf(xt).(*PointerType); ok {
					xt = pt.Elem()
				}
				if st, ok := baseOf(xt).(*StructType); ok {
					for i := range st.Fields {
						if st.Fields[i].Name == lx.Sel {
							return st.Fields[i].Type
						}
					}
				}
			}
		}
	}
	return evalStaticTypeOfSafe(c.store, c.curBlock(), lhs)
}

func (c *v3Checker) checkMultiExpr(x Expr) []Type {
	switch ex := x.(type) {
	case *CallExpr:
		return c.checkCallMulti(ex)
	case *TypeAssertExpr:
		t := c.checkTypeAssert(ex)
		return []Type{t, BoolType}
	case *IndexExpr:
		t := c.checkExpr(ex, nil)
		return []Type{t, BoolType}
	default:
		return []Type{c.checkExpr(ex, nil)}
	}
}

func (c *v3Checker) checkExpr(x Expr, expected Type) Type {
	return c.checkExprAs(x, expected, false)
}

// checkExprAs checks x; callee says x is the function of a call, the one
// place a private cur helper may appear (checkCall judges that use).
func (c *v3Checker) checkExprAs(x Expr, expected Type, callee bool) Type {
	if x == nil {
		return nil
	}
	prevNode := *c.curNode
	if !x.GetSpan().IsZero() {
		*c.curNode = x
	}
	t := c.checkExprInner(x, expected)
	if !callee && isMutCurFuncType(t) {
		panic(fmt.Sprintf(refuseV3HelperValue, userExprString(x, c.pkgPath)))
	}
	if _, isHandle := x.(*FuncHandleExpr); !callee || isHandle {
		c.checkROValueFunc(x, t)
	}
	*c.curNode = prevNode
	return t
}

// checkROValueFunc refuses x as a value of a realm function or method that
// takes mut: called as a value it runs read-only (D1), so it could write
// nothing it is given but fresh objects. A realm function or non-mut method
// taking only scoped callbacks is allowed as a value because call-time
// assertLentParams and ifaceOwn preserve the caller's mode for it.
func (c *v3Checker) checkROValueFunc(x Expr, t Type) {
	ft, ok := baseOf(t).(*FuncType)
	if !ok || ft.Scoped || ft.IsCrossing() {
		return
	}
	takesMut := false
	for i := range ft.Params {
		if ContainsBoundaryMutType(ft.Params[i].Type) {
			takesMut = true
			break
		}
	}
	if takesMut && IsRealmPath(c.declaredFuncPkg(x)) {
		panic(fmt.Sprintf(refuseV3ROValueFuncMut, userExprString(x, c.pkgPath)))
	}
}

// declaredFuncPkg returns the package of the declared function or method x
// names (a function, method value or method expression), or "".
func (c *v3Checker) declaredFuncPkg(x Expr) string {
	switch ex := x.(type) {
	case *NameExpr:
		if c.isPkgFuncName(ex) {
			return c.pkgPath
		}
	case *SelectorExpr:
		if ex.Path.Type == VPBlock {
			if c.isForeignPkgSel(ex) {
				return "" // another realm's exported functions take no mut (Law B1)
			}
			if _, d, ok := c.pn.FileSet.GetDeclForSafe(ex.Sel); ok {
				if fd, ok := (*d).(*FuncDecl); ok && !fd.IsMethod {
					return c.pkgPath
				}
			}
			return ""
		}
		xt := evalStaticTypeOfSafe(c.store, c.curBlock(), ex.X)
		if xt != nil && xt.Kind() == TypeKind { // a method expression
			xt = evalStaticTypeSafe(c.store, c.curBlock(), ex.X)
		}
		return methodPkg(xt, ex.Sel)
	case *FuncHandleExpr:
		return c.declaredFuncPkg(ex.X)
	}
	return ""
}

// methodPkg returns the package that declares method sel of t, or "".
func methodPkg(t Type, sel Name) string {
	if dt := unwrapDeclaredType(t); dt != nil {
		if _, ok := dt.lookupMethod(sel); ok {
			return dt.PkgPath
		}
	}
	return ""
}

// isMutCurFuncType reports whether t is a crossing func type that takes or
// returns mut: the type of a private helper, which must never be a value.
func isMutCurFuncType(t Type) bool {
	return mutCurFuncAt(t, 0)
}

// mutCurFuncAt is isMutCurFuncType with cur at parameter at: 1 for a method
// expression, whose first parameter is the receiver.
func mutCurFuncAt(t Type, at int) bool {
	ft, ok := baseOf(t).(*FuncType)
	if !ok || len(ft.Params) <= at || ft.Params[at].Type != gRealmType {
		return false
	}
	for i := at + 1; i < len(ft.Params); i++ {
		if ContainsBoundaryMutType(ft.Params[i].Type) {
			return true
		}
	}
	for i := range ft.Results {
		if ContainsBoundaryMutType(ft.Results[i].Type) {
			return true
		}
	}
	return false
}

func (c *v3Checker) checkExprInner(x Expr, expected Type) Type {
	switch ex := x.(type) {
	case *ConstExpr:
		if it := nilIfaceConvType(ex); it != nil {
			// Holding nothing, `I(nil)` fits a mut I too.
			return WithMut(it)
		}
		if ex.V == nil && ex.T != nil {
			switch baseOf(ex.T).(type) {
			case *PointerType, *SliceType, *MapType:
				return WithMut(ex.T)
			}
		}
		return ex.T
	case *constTypeExpr:
		return gTypeType
	case *BasicLitExpr:
		return evalStaticTypeOfSafe(c.store, c.curBlock(), ex)

	case *NameExpr:
		if ex.Name == blankIdentifier || isNilLit(ex) {
			return nil
		}
		if b, found, defScope := c.lookupVar(ex.Name); found {
			effType, _, _ := c.captureVarInfo(ex.Name, b, defScope, true)
			return effType
		}
		// Package-level variable or function.
		if gt := c.pn.GetStaticTypeOf(c.store, ex.Name); gt != nil {
			if c.ownGlobalsWritable() {
				return c.ownGlobalType(ex.Name, gt)
			}
			// In RO or Poly, package globals project to read-only.
			return ROProject(gt)
		}
		return evalStaticTypeOfSafe(c.store, c.curBlock(), ex)

	case *RefExpr:
		xt := c.checkExpr(ex.X, nil)
		if !IsEscapableType(xt) {
			panic(fmt.Sprintf(refuseV3ScopedEscape, qualTypeString(xt), "address-of (&)"))
		}
		// Fresh composite literal `&T{...}` is always `mut *T` (even in RO mode).
		if _, isComp := ex.X.(*CompositeLitExpr); isComp {
			if xt != nil && !containsROClonedDeclared(xt) {
				ex.SetAttribute(ATTR_REF_ELEM_TYPE, xt)
			}
			return &PointerType{Elt: xt, Mut: true}
		}
		// Taking address of a local variable or writable place yields `mut *T`;
		// taking address of a read-only place yields read-only `*T`.
		if c.isPlaceMutable(ex.X) {
			// doOpRef builds the pointer's run-time type from this attribute:
			// give it the marks inferred for a variable (`p := &T{}`), also
			// when reached through a pointer (`&(*r)`), never stamping an
			// ROProject-cloned *DeclaredType into runtime TypedValue.T.
			if xt != nil && !containsROClonedDeclared(xt) {
				ex.SetAttribute(ATTR_REF_ELEM_TYPE, xt)
			}
			return &PointerType{Elt: xt, Mut: true}
		}
		roXt := ROProject(xt)
		if roXt != nil && !containsROClonedDeclared(roXt) {
			ex.SetAttribute(ATTR_REF_ELEM_TYPE, roXt)
		}
		return &PointerType{Elt: roXt, Mut: false}

	case *CompositeLitExpr:
		clt := evalStaticTypeSafe(c.store, c.curBlock(), ex.Type)
		if clt == nil && expected != nil {
			clt = expected
			if clt.Kind() == PointerKind {
				clt = clt.Elem()
			}
		}
		if clt != nil {
			if bad, rpath := ForeignRealmPinnedType(clt, c.pkgPath); bad {
				panic(fmt.Sprintf(refuseV3ForeignRealmValue, rpath, clt.String()))
			}
			checkNonMutInterfaceTypes(clt, map[Type]bool{})
		}
		for i := range ex.Elts {
			elt := &ex.Elts[i]
			var valExp Type
			if clt != nil {
				switch bt := baseOf(clt).(type) {
				case *StructType:
					if elt.Key != nil {
						if knx, ok := elt.Key.(*NameExpr); ok {
							for j := range bt.Fields {
								if bt.Fields[j].Name == knx.Name {
									valExp = bt.Fields[j].Type
									break
								}
							}
						}
					} else if i < len(bt.Fields) {
						valExp = bt.Fields[i].Type
					}
				case *SliceType:
					valExp = bt.Elt
				case *ArrayType:
					valExp = bt.Elt
				case *MapType:
					kt := c.checkExpr(elt.Key, bt.Key)
					if !IsEscapableType(kt) {
						panic(fmt.Sprintf(refuseV3ScopedEscape, qualTypeString(kt), "map literal key"))
					}
					if bt.Key != nil {
						c.checkMutCompat(kt, bt.Key)
					}
					valExp = bt.Value
				}
			} else if elt.Key != nil {
				c.checkExpr(elt.Key, nil)
			}
			vt := c.checkExpr(elt.Value, valExp)
			if !IsEscapableType(vt) {
				panic(fmt.Sprintf(refuseV3ScopedEscape, qualTypeString(vt), "composite literal"))
			}
			if valExp != nil {
				if isAnyInterface(valExp) && !IsEscapableType(vt) {
					panic(fmt.Sprintf(refuseV3ScopedEscape, qualTypeString(vt), "composite literal any element"))
				}
				c.checkMutCompat(vt, valExp)
			}
		}
		if clt == nil {
			return nil
		}
		// Fresh slice and map literals are mutable (`mut []T`, `mut map[K]V`).
		switch baseOf(clt).(type) {
		case *SliceType, *MapType:
			return WithMut(clt)
		}
		return clt

	case *StarExpr:
		pt := c.checkExpr(ex.X, nil)
		if pt == nil || pt.Kind() != PointerKind {
			return evalStaticTypeOfSafe(c.store, c.curBlock(), ex)
		}
		elem := pt.Elem()
		if !IsMutType(pt) {
			return ROProject(elem)
		}
		return elem

	case *IndexExpr:
		xt := c.checkExpr(ex.X, nil)
		c.checkExpr(ex.Index, nil)
		if xt == nil {
			return nil
		}
		return viewThrough(xt, indexElemType(xt))

	case *SliceExpr:
		xt := c.checkExpr(ex.X, nil)
		c.checkExpr(ex.Low, nil)
		c.checkExpr(ex.High, nil)
		c.checkExpr(ex.Max, nil)
		if xt == nil {
			return nil
		}
		if xt.Kind() == StringKind {
			return xt
		}
		if xt.Kind() == ArrayKind {
			return &SliceType{Elt: xt.Elem(), Mut: c.isPlaceMutable(ex.X)}
		}
		if xt.Kind() == PointerKind && xt.Elem().Kind() == ArrayKind {
			return &SliceType{Elt: xt.Elem().Elem(), Mut: IsMutType(xt)}
		}
		return xt

	case *SelectorExpr:
		t, _ := c.checkSelector(ex, false)
		return t

	case *TypeAssertExpr:
		return c.checkTypeAssert(ex)

	case *BinaryExpr:
		c.checkExpr(ex.Left, nil)
		c.checkExpr(ex.Right, nil)
		return evalStaticTypeOfSafe(c.store, c.curBlock(), ex)

	case *UnaryExpr:
		c.checkExpr(ex.X, nil)
		return evalStaticTypeOfSafe(c.store, c.curBlock(), ex)

	case *FuncLitExpr:
		return c.checkFuncLit(ex, expected)

	case *FuncHandleExpr:
		// A function or method expression wrapped as a value handle: check the
		// inner expression directly so VPBlock selectors and D6 rules apply.
		return c.checkExprInner(ex.X, expected)

	case *CallExpr:
		res := c.checkCallMulti(ex)
		if len(res) == 1 {
			return res[0]
		}
		if len(res) > 1 {
			return &tupleType{Elts: res}
		}
		return nil

	default:
		return evalStaticTypeOfSafe(c.store, c.curBlock(), ex)
	}
}

func (c *v3Checker) checkSelector(sx *SelectorExpr, isCallCallee bool) (Type, Type) {
	// Package selector (`pkg.Sym` or coda-rewritten own package symbol).
	if sx.Path.Type == VPBlock {
		if !c.isForeignPkgSel(sx) {
			if gt := c.pn.GetStaticTypeOf(c.store, sx.Sel); gt != nil {
				if isCallCallee || c.ownGlobalsWritable() {
					return c.ownGlobalType(sx.Sel, gt), nil
				}
				return ROProject(gt), nil
			}
		}
		st := evalStaticTypeOfSafe(c.store, c.curBlock(), sx)
		if isCallCallee {
			return st, nil
		}
		if pn := c.selectorPackageNode(sx); pn != nil && IsStdlib(pn.PkgPath) && !strings.HasSuffix(pn.PkgPath, "_test") {
			if _, isIface := baseOf(st).(*InterfaceType); isIface && IsMutType(st) {
				return st, nil
			}
		}
		return ROProject(st), nil // foreign package globals always project to read-only
	}

	xt := c.checkExpr(sx.X, nil)
	if xt == nil {
		return evalStaticTypeOfSafe(c.store, c.curBlock(), sx), nil
	}
	// A method expression T.helper: its first parameter is the receiver.
	if xt.Kind() == TypeKind && mutCurFuncAt(evalStaticTypeOfSafe(c.store, c.curBlock(), sx), 1) {
		panic(fmt.Sprintf(refuseV3HelperValue, userExprString(sx, c.pkgPath)))
	}

	switch sx.Path.Type {
	case VPValMethod, VPPtrMethod, VPDerefValMethod, VPDerefPtrMethod, VPInterface, VPDerefInterface:
		ft := evalStaticTypeOfSafe(c.store, c.curBlock(), sx)
		bft, ok := baseOf(ft).(*FuncType)
		var mft *FuncType // the declared method, receiver first
		if sx.Path.Type != VPInterface && sx.Path.Type != VPDerefInterface {
			if dt := unwrapDeclaredType(xt); dt != nil {
				if idx, ok2 := dt.lookupMethod(sx.Sel); ok2 {
					fv := dt.Canonical().Methods[idx].V.(*FuncValue)
					if mft = v3MethodFuncType(c.store, fv); mft != nil {
						bft, ok = mft.BoundType(), true
					}
				}
			}
		}
		if !ok || bft == nil {
			return ft, xt
		}
		c.checkMethodRecvBind(xt, sx, mft)
		// A receiver that holds a scoped value is lent to the method: only
		// checked code may take it, and the bound method value keeps it.
		isIface := sx.Path.Type == VPInterface || sx.Path.Type == VPDerefInterface
		scopedRecv := !IsEscapableType(xt)
		lentRecv := !isIface && scopedRecv
		if lentRecv {
			if dt := unwrapDeclaredType(xt); dt == nil || !isPackageV3(c.store, dt.PkgPath) {
				panic(fmt.Sprintf(refuseV3LentRecvUnchecked, qualTypeString(xt), sx.Sel))
			}
		}
		// Determine whether this method requires a mutable receiver.
		needsMutRecv := c.methodRequiresMutReceiver(xt, sx, isCallCallee)
		if !isCallCallee {
			if needsMutRecv && !bft.IsCrossing() && !c.receiverIsMutable(sx, sx.X, xt) {
				c.refuseMutMethodRO(sx, xt, false)
			}
			if scopedRecv {
				if lentRecv || needsMutRecv {
					sx.SetAttribute(ATTR_V3_SCOPED_BMV, true) // keeps its caller's mode, as a lent callback
				}
				cp := *bft
				cp.Scoped = true
				return &cp, xt
			}
			// Method value `x.M` (ADR §6.2 rule 4):
			// - Crossing method -> xfn (escapable)
			// - Mut-receiver method -> scoped func (non-escaping! Solves PR #6495 Limit #4)
			// - Read-only method -> fn_esc (escapable)
			if bft.IsCrossing() {
				return bft, xt
			}
			if needsMutRecv {
				sx.SetAttribute(ATTR_V3_SCOPED_BMV, true)
				cp := *bft
				cp.Scoped = true
				return &cp, xt
			}
			return bft, xt
		}
		return bft, xt

	default:
		// Struct field access.
		ft := evalStaticTypeOfSafe(c.store, c.curBlock(), sx)
		if ft == nil {
			return nil, xt
		}
		// Deep read-only projection: reading a field through a read-only pointer strips `mut`.
		if xt.Kind() == PointerKind && !IsMutType(xt) {
			return ROProject(ft), xt
		}
		// The holder's effective type decides: a read-only view of a struct
		// value has already lost `mut` on its fields.
		if eft := effectiveFieldType(xt, sx.Sel); eft != nil {
			return eft, xt
		}
		return ft, xt
	}
}

// checkTypeSwitchMutCases checks every type-switch case type (non-mut interface
// and crossing-func signature rules) and gives each `case mut T` the rules of `x.(mut T)`.
func (c *v3Checker) checkTypeSwitchMutCases(st *SwitchStmt, cl *SwitchClauseStmt, tagType Type) {
	for _, cx := range cl.Cases {
		ct, ok := cx.(*constTypeExpr)
		if !ok || ct.Type == nil {
			continue
		}
		*c.curNode = cx
		checkCrossingFuncTypesInType(ct.Type, c.pkgPath, "type switch case", map[Type]bool{})
		checkNonMutInterfaceTypes(ct.Type, map[Type]bool{})
		if !IsMutType(ct.Type) {
			continue
		}
		desc := fmt.Sprintf("%s.(%s)", userExprString(st.X, c.pkgPath), qualTypeString(ct.Type))
		if !IsMutType(tagType) || tagType == nil || baseOf(tagType).Kind() != InterfaceKind {
			xstr := qualTypeString(tagType)
			if tagType == nil || isAnyInterface(tagType) || baseOf(tagType).Kind() != InterfaceKind {
				panic(fmt.Sprintf(refuseV3MutAssertOnRO, desc, xstr))
			}
			panic(fmt.Sprintf(refuseV3MutAssertOnROIface, desc, xstr, strings.TrimPrefix(xstr, "read-only ")))
		}
		if c.curFrame().mode == v3ModeRO {
			panic(fmt.Sprintf(refuseV3MutAssertInRO, desc))
		}
	}
}

// checkAssertNoEscape refuses asserting a realm or scoped value to a type
// that may escape (`cur.(any)`), as the conversion `any(cur)` is refused.
func checkAssertNoEscape(xt, tt Type) {
	if xt != nil && !IsEscapableType(xt) && IsEscapableType(tt) {
		panic(fmt.Sprintf(refuseV3ScopedEscape, qualTypeString(xt), "type assertion to "+qualTypeString(tt)))
	}
}

func (c *v3Checker) checkTypeAssert(ta *TypeAssertExpr) Type {
	xt := c.checkExpr(ta.X, nil)
	tt := evalStaticTypeSafe(c.store, c.curBlock(), ta.Type)
	if tt == nil {
		return nil
	}
	checkCrossingFuncTypesInType(tt, c.pkgPath, "type assertion", map[Type]bool{})
	checkNonMutInterfaceTypes(tt, map[Type]bool{})
	checkAssertNoEscape(xt, tt)
	// A named or alias type of `mut *T` asserts as `mut *T` does.
	if !ta.IsMut() && IsMutType(tt) {
		ta.SetMut(true)
	}
	if ta.IsMut() {
		taStr := userExprString(ta, c.pkgPath)
		// Bucket B: `v.(mut T)` requires `v : mut I` (including `mut any`) and mode ∈ {RW, Poly}.
		if !IsMutType(xt) || xt == nil || baseOf(xt).Kind() != InterfaceKind {
			xstr := qualTypeString(xt)
			if xt == nil || isAnyInterface(xt) || baseOf(xt).Kind() != InterfaceKind {
				panic(fmt.Sprintf(refuseV3MutAssertOnRO, taStr, xstr))
			}
			panic(fmt.Sprintf(refuseV3MutAssertOnROIface, taStr, xstr, strings.TrimPrefix(xstr, "read-only ")))
		}
		if c.curFrame().mode == v3ModeRO {
			panic(fmt.Sprintf(refuseV3MutAssertInRO, taStr))
		}
		return WithMut(tt)
	}
	// Plain `v.(T)` is always read-only.
	return ROProject(tt)
}

func (c *v3Checker) checkFuncLit(fl *FuncLitExpr, expected Type) Type {
	ft, ok := evalStaticTypeSafe(c.store, c.curBlock(), &fl.Type).(*FuncType)
	if !ok || ft == nil {
		return nil
	}

	isCrossing := ft.IsCrossing()
	if ft.IsScoped() && isCrossing {
		panic("gno 0.10: crossing function literal cannot be scoped")
	}
	// A literal called where it is written runs in this frame, as a lent one.
	inPlace := c.inPlace == fl && !isCrossing
	held, inferred := c.scoped.lits[fl]
	deferred := inPlace && c.deferIn || held
	c.inPlace = nil
	isScoped := ft.IsScoped() || inPlace || inferred || (!isCrossing && expected != nil && IsScopedType(expected))

	isMut := !isScoped && !isCrossing && (ft.Mut || isMutFuncType(expected) && IsMutType(expected))

	// Check R3, non-mut interfaces, and return escapability on closure signature.
	for i := range ft.Params {
		pt := ft.Params[i].Type
		if bad, rpath := ForeignRealmPinnedType(pt, c.pkgPath); bad {
			panic(fmt.Sprintf(refuseV3ForeignRealmValue, rpath, pt.String()))
		}
		checkNonMutInterfaceTypes(pt, map[Type]bool{})
	}
	for i := range ft.Results {
		rt := ft.Results[i].Type
		if bad, rpath := ForeignRealmPinnedType(rt, c.pkgPath); bad {
			panic(fmt.Sprintf(refuseV3ForeignRealmValue, rpath, rt.String()))
		}
		if !IsEscapableType(rt) {
			panic(fmt.Sprintf(refuseV3BoundaryScopedRes, "func literal", qualTypeString(rt)))
		}
		checkNonMutInterfaceTypes(rt, map[Type]bool{})
	}
	if isCrossing {
		checkCrossingFuncTypesInType(ft, c.pkgPath, "func literal", map[Type]bool{})
	}

	// Determine write mode for the closure body.
	var bodyMode v3WriteMode
	switch {
	case isCrossing:
		bodyMode = v3ModeRW
	case isScoped:
		bodyMode = c.curFrame().mode
	case isMut && !IsRealmPath(c.pkgPath):
		bodyMode = v3ModePoly // as a library method
	default:
		bodyMode = v3ModeRO
	}
	if !isScoped && !isCrossing {
		for i := range ft.Params {
			pt := ft.Params[i].Type
			if !isMut && ContainsBoundaryMutType(pt) || !IsEscapableType(pt) {
				if isMut {
					panic(fmt.Sprintf(refuseV3MutFuncParam, formatParamDesc(ft.Params[i].Name, pt)))
				}
				panic(fmt.Sprintf(refuseV3ROLitParam, formatParamDesc(ft.Params[i].Name, pt)))
			}
		}
		if isMut {
			fl.SetAttribute(ATTR_V3_MUT_LIT, true)
			fl.Type.SetMut(true)
			fl.Type.SetAttribute(ATTR_TYPE_VALUE, WithMut(ft))
		} else {
			fl.SetAttribute(ATTR_V3_READONLY, true)
		}
	}

	why := ""
	if bodyMode == v3ModeRO && c.curFrame().mode != v3ModeRO {
		why = v3WhyLit
		if IsRealmPath(c.pkgPath) {
			why = v3WhyLitRealm
		}
	}

	c.blocks = append(c.blocks, fl)
	scopeStart := len(c.scopes)
	c.pushScope()
	c.frames = append(c.frames, v3FuncFrame{
		scopeStart: scopeStart,
		mode:       bodyMode,
		isScoped:   isScoped,
		isCrossing: isCrossing,
		isMut:      isMut,
		deferred:   deferred,
		results:    ft.Results,
		body:       fl.Body,
		why:        why,
	})
	c.bindParams(ft)
	c.bindResults(ft.Results, fl.Body)
	c.checkBody(fl.Body)
	c.frames = c.frames[:len(c.frames)-1]
	c.popScope()
	c.blocks = c.blocks[:len(c.blocks)-1]

	if isScoped && !ft.Scoped {
		cp := *ft
		cp.Scoped, cp.Mut = true, false
		return &cp
	}
	if isMut {
		return WithMut(ft)
	}
	return ft
}

// isPkgFuncName reports whether nx names a function declared at package level.
func (c *v3Checker) isPkgFuncName(fx *NameExpr) bool {
	if fx.Name == "" || fx.Name == blankIdentifier || fx.Path.Type != VPBlock {
		return false
	}
	// Path.Depth of a package-level name from the current block;
	// IfCaseStmt and SwitchClauseStmt blocks are not counted.
	d := len(c.blocks)
	for _, b := range c.blocks[1:] {
		if fauxChildBlockNode(b) {
			d--
		}
	}
	names := c.pn.GetBlockNames()
	pkgLevel := int(fx.Path.Depth) == d &&
		int(fx.Path.Index) < len(names) && names[fx.Path.Index] == fx.Name
	if !pkgLevel {
		return false
	}
	_, isLocal, _ := c.lookupVar(fx.Name)
	return !isLocal && isDeclaredFuncAt(c.pn, fx.Path.Index)
}

func (c *v3Checker) markDirectCall(cx *CallExpr) {
	switch fx := cx.Func.(type) {
	case *NameExpr:
		if c.isPkgFuncName(fx) {
			cx.SetAttribute(ATTR_V3_DIRECT_CALL, true)
		}
	case *SelectorExpr:
		if fx.Path.Type == VPBlock {
			if !c.isForeignPkgSel(fx) && isDeclaredFuncAt(c.pn, fx.Path.Index) {
				cx.SetAttribute(ATTR_V3_DIRECT_CALL, true)
			}
		} else if fx.Path.IsMethod() && fx.Path.Type != VPInterface && fx.Path.Type != VPDerefInterface {
			cx.SetAttribute(ATTR_V3_DIRECT_CALL, true)
		} else if c.isConcreteMethodExpr(fx) {
			cx.SetAttribute(ATTR_V3_DIRECT_CALL, true) // (*T).m(x, ...) names its method
		}
	}
}

// namedType returns the type x names, or nil when x is not a type.
func (c *v3Checker) namedType(x Expr) Type {
	if t := evalStaticTypeOfSafe(c.store, c.curBlock(), x); t == nil || t.Kind() != TypeKind {
		return nil
	}
	return evalStaticTypeSafe(c.store, c.curBlock(), x)
}

// isConcreteMethodExpr reports whether sx is a method expression T.m or
// (*T).m of a concrete type T.
func (c *v3Checker) isConcreteMethodExpr(sx *SelectorExpr) bool {
	t := c.namedType(sx.X)
	if pt, ok := baseOf(t).(*PointerType); ok {
		t = pt.Elt
	}
	_, isIface := baseOf(t).(*InterfaceType)
	return t != nil && !isIface
}

func (c *v3Checker) checkCallMulti(cx *CallExpr) []Type {
	return c.checkCall(cx, false)
}

// convYieldsMut reports whether T(x) is writable: it allocates (string to slice,
// or nil), or it aliases a writable x and neither type has mut below its top,
// since a writable alias must keep its element types.
func convYieldsMut(ct, at Type, x Expr) bool {
	switch baseOf(ct).(type) {
	case *SliceType, *PointerType, *MapType:
	default:
		return false
	}
	switch {
	case at == nil: // untyped nil
		nx, ok := x.(*ConstExpr)
		return ok && nx.IsUndefined()
	case at.Kind() == StringKind: // string to []byte or []rune
		return true
	}
	return IsMutType(at) && !innerHasMut(at) && !innerHasMut(ct)
}

// innerHasMut reports whether a pointer, slice or map type has mut below its top.
func innerHasMut(t Type) bool {
	switch bt := baseOf(t).(type) {
	case *PointerType, *SliceType:
		return ContainsMutType(bt.Elem())
	case *MapType:
		return ContainsMutType(bt.Key) || ContainsMutType(bt.Value)
	}
	return false
}

func (c *v3Checker) checkCall(cx *CallExpr, isDefer bool) []Type {
	// Type conversion `T(x)`.
	if ct := c.namedType(cx.Func); ct != nil {
		if bad, rpath := ForeignRealmPinnedType(ct, c.pkgPath); bad {
			panic(fmt.Sprintf(refuseV3ForeignRealmValue, rpath, ct.String()))
		}
		checkNonMutInterfaceTypes(ct, map[Type]bool{})
		if len(cx.Args) == 1 {
			at := c.checkExpr(cx.Args[0], ct)
			if IsEscapableType(ct) && !IsEscapableType(at) {
				panic(fmt.Sprintf(refuseV3ScopedEscape, qualTypeString(at), "conversion to "+qualTypeString(ct)))
			}
			if convYieldsMut(ct, at, cx.Args[0]) {
				return []Type{WithMut(ct)}
			}
			// Non-mut pointer/slice/map conversions that fail convYieldsMut project
			// to read-only; if ct declares inner `mut` (e.g. `[]mut *int` or
			// `*MutBox`), runtime ConvertTo stamps ct onto tv.T, so refuse when
			// at does not already carry matching inner mutability.
			switch baseOf(ct).(type) {
			case *SliceType, *PointerType, *MapType:
				if !IsMutType(ct) {
					if at != nil && innerHasMut(ct) {
						c.checkMutCompat(WithMut(at), WithMut(ct))
					}
					roCt := ROProject(ct)
					c.checkMutCompat(at, roCt)
					return []Type{roCt}
				}
			}
			c.checkMutCompat(at, ct)
		}
		return []Type{ct}
	}

	// Check uverse builtins (new, make, append, copy, delete, panic, cross, revive).
	if k, ok := cx.Func.(*ConstExpr); ok {
		if fv := k.GetFunc(); fv != nil && fv.PkgPath == uversePkgPath {
			checkDeferEsc := func(t Type) {
				if isDefer && !IsEscapableType(t) {
					panic(fmt.Sprintf(refuseV3ScopedEscape, qualTypeString(t), "defer argument"))
				}
			}
			switch fv.Name {
			case "new":
				if len(cx.Args) == 1 {
					et := evalStaticTypeSafe(c.store, c.curBlock(), cx.Args[0])
					if bad, rpath := ForeignRealmPinnedType(et, c.pkgPath); bad {
						panic(fmt.Sprintf(refuseV3ForeignRealmValue, rpath, et.String()))
					}
					checkNonMutInterfaceTypes(et, map[Type]bool{})
					return []Type{&PointerType{Elt: et, Mut: true}}
				}
			case "make":
				if len(cx.Args) >= 1 {
					mt := evalStaticTypeSafe(c.store, c.curBlock(), cx.Args[0])
					if bad, rpath := ForeignRealmPinnedType(mt, c.pkgPath); bad {
						panic(fmt.Sprintf(refuseV3ForeignRealmValue, rpath, mt.String()))
					}
					checkNonMutInterfaceTypes(mt, map[Type]bool{})
					for _, a := range cx.Args[1:] {
						checkDeferEsc(c.checkExpr(a, nil))
					}
					return []Type{WithMut(mt)}
				}
			case "panic":
				if len(cx.Args) == 1 {
					at := c.checkExpr(cx.Args[0], nil)
					if !IsEscapableType(at) {
						panic(fmt.Sprintf(refuseV3ScopedEscape, qualTypeString(at), "panic argument"))
					}
				}
				return nil
			case "delete":
				if ats := c.checkArgTypes(cx); len(ats) == 2 {
					checkDeferEsc(ats[0])
					checkDeferEsc(ats[1])
					mt := ats[0]
					if mt != nil && !IsMutType(mt) {
						panic(fmt.Sprintf(refuseV3WriteReadOnly, userExprString(cx.Args[0], c.pkgPath)))
					}
				}
				return nil
			case "copy":
				if ats := c.checkArgTypes(cx); len(ats) == 2 {
					checkDeferEsc(ats[0])
					checkDeferEsc(ats[1])
					dt, st := ats[0], ats[1]
					if dt != nil && !IsMutType(dt) {
						panic(fmt.Sprintf(refuseV3WriteReadOnly, userExprString(cx.Args[0], c.pkgPath)))
					}
					if dt != nil && st != nil && st.Kind() == SliceKind {
						srcElem := st.Elem()
						if !IsEscapableType(srcElem) {
							panic(fmt.Sprintf(refuseV3ScopedEscape, qualTypeString(srcElem), "copy element"))
						}
						if !IsMutType(st) {
							if IsMutType(srcElem) && IsMutType(dt.Elem()) {
								panic(fmt.Sprintf(refuseV3ROSliceInnerMut, userExprString(cx.Args[1], c.pkgPath), qualTypeString(st)))
							}
							srcElem = ROProject(srcElem)
						}
						c.checkMutCompat(srcElem, dt.Elem())
					}
				}
				return []Type{IntType}
			case "append":
				if len(cx.Args) >= 1 {
					st := c.checkExpr(cx.Args[0], nil)
					checkDeferEsc(st)
					if st != nil && !IsMutType(st) {
						panic(fmt.Sprintf(refuseV3WriteReadOnly, userExprString(cx.Args[0], c.pkgPath)))
					}
					var eltExp Type
					if st != nil {
						eltExp = st.Elem()
					}
					for _, a := range cx.Args[1:] {
						argExp := eltExp
						if cx.Varg {
							argExp = nil
						}
						at := c.checkExpr(a, argExp)
						if !IsEscapableType(at) {
							panic(fmt.Sprintf(refuseV3ScopedEscape, qualTypeString(at), "append element"))
						}
						if eltExp != nil {
							if cx.Varg {
								if at != nil && at.Kind() == SliceKind {
									srcElem := at.Elem()
									if !IsMutType(at) {
										srcElem = ROProject(srcElem)
									}
									c.checkMutCompat(srcElem, eltExp)
								}
							} else {
								c.checkMutCompat(at, eltExp)
							}
						}
					}
					return []Type{WithMut(st)}
				}
			case "cross":
				// `cross(cur)` is valid as arg 0 of a crossing call; check `cur`
				// so non-scoped closures cannot capture `cur` via `cross(cur)`.
				if len(cx.Args) == 1 {
					checkDeferEsc(c.checkExpr(cx.Args[0], gRealmType))
				}
				return []Type{gRealmType}
			case "revive":
				// `revive(fn)` invokes `fn` synchronously and never stores it;
				// `defer revive(fn)` holds fn: a literal written there runs in place,
				// as `defer func(){...}()` does; any other fn must be escapable.
				if len(cx.Args) == 1 {
					var exp Type = &FuncType{Scoped: true}
					fl, isLit := cx.Args[0].(*FuncLitExpr)
					if isDefer && isLit {
						c.inPlace, c.deferIn = fl, true
					} else if isDefer {
						exp = nil
					}
					at := c.checkExpr(cx.Args[0], exp)
					c.inPlace = nil
					if !isLit {
						checkDeferEsc(at)
					}
				}
				return []Type{&InterfaceType{}}
			}
		}
	}

	// Regular, method, or interface call.
	var calleeRawFT, recvT Type
	var calleeFT *FuncType
	c.markDirectCall(cx)
	if sx, ok := cx.Func.(*SelectorExpr); ok {
		calleeRawFT, recvT = c.checkSelector(sx, true)
		calleeFT, _ = baseOf(calleeRawFT).(*FuncType)
		if sx.Path.Type == VPInterface || sx.Path.Type == VPDerefInterface {
			roMethod := c.isIfaceMethodReadOnly(recvT, sx)
			if isMutIfaceRecv(recvT, sx) && !roMethod {
				cx.SetAttribute(ATTR_V3_MUT_IFACE_CALL, true)
			} else if roMethod {
				cx.SetAttribute(ATTR_V3_RO_IFACE_CALL, true)
			}
		}
		// If this is a non-crossing method call requiring a mut receiver, verify receiver mutability.
		if calleeFT != nil && !cx.WithCross && c.methodRequiresMutReceiver(recvT, sx, true) {
			if !c.receiverIsMutable(sx, sx.X, recvT) {
				if isDefer && !cx.GetSpan().IsZero() {
					*c.curNode = cx
				}
				c.refuseMutMethodRO(sx, recvT, true)
			}
		}
	} else {
		if fl, ok := cx.Func.(*FuncLitExpr); ok {
			c.inPlace, c.deferIn = fl, isDefer
		}
		calleeRawFT = c.checkExprAs(cx.Func, nil, true)
		calleeFT, _ = baseOf(calleeRawFT).(*FuncType)
		c.inPlace = nil
	}
	// The literal is no value: its frame holds it, deferred or not.
	_, inPlaceLit := cx.Func.(*FuncLitExpr)
	inPlaceLit = inPlaceLit && calleeFT != nil && !calleeFT.IsCrossing()
	// A private cur helper is called by name with cur, and nothing else.
	if isMutCurFuncType(calleeRawFT) && (cx.WithCross || cx.GetAttribute(ATTR_V3_DIRECT_CALL) != true) {
		panic(fmt.Sprintf(refuseV3HelperValue, userExprString(cx.Func, c.pkgPath)))
	}
	deferrable := false
	if nx, ok := cx.Func.(*NameExpr); ok {
		b, _, _ := c.lookupVar(nx.Name)
		deferrable = b.deferrable
	}
	if isDefer && !inPlaceLit && !deferrable && !IsEscapableType(calleeRawFT) {
		panic(fmt.Sprintf(refuseV3ScopedEscape, qualTypeString(calleeRawFT), "defer statement"))
	}
	// The deferred call holds its receiver as it holds its arguments.
	if sx, ok := cx.Func.(*SelectorExpr); ok && isDefer && sx.Path.IsMethod() && !IsEscapableType(recvT) {
		panic(fmt.Sprintf(refuseV3ScopedEscape, qualTypeString(recvT), "defer receiver"))
	}

	if calleeFT == nil {
		for _, a := range cx.Args {
			at := c.checkExpr(a, nil)
			if isDefer && !IsEscapableType(at) {
				panic(fmt.Sprintf(refuseV3ScopedEscape, qualTypeString(at), "defer argument"))
			}
		}
		return nil
	}
	if calleeFT.roFromMut {
		panic(fmt.Sprintf(refuseV3CallROMutFunc, userExprString(cx.Func, c.pkgPath)))
	}
	if !inPlaceLit && !calleeFT.IsCrossing() {
		cx.valueFT = calleeFT // see mutErasedCall
	}

	// Check call arguments against parameter types.
	hasVarg := calleeFT.HasVarg()
	paramAt := func(i int) Type {
		if hasVarg && !cx.Varg && i >= len(calleeFT.Params)-1 {
			return calleeFT.Params[len(calleeFT.Params)-1].Type.Elem()
		} else if i < len(calleeFT.Params) {
			return calleeFT.Params[i].Type
		}
		return nil
	}
	// pure stays true while every value the callee is given holds no
	// reference it could hand back read-only (see results09).
	pure := true
	if sx, ok := cx.Func.(*SelectorExpr); ok && sx.Path.IsMethod() {
		pure = pure09Arg(recvT)
	}
	// checkArg applies the argument rules to one value bound to a parameter of type paramT.
	checkArg := func(at, paramT Type, deferScoped bool) {
		if isDefer && !deferScoped && !IsEscapableType(at) {
			panic(fmt.Sprintf(refuseV3ScopedEscape, qualTypeString(at), "defer argument"))
		}
		if paramT != nil {
			// Escapable parameter cannot accept a scoped value (a non-escapable
			// parameter such as `realm`, `scoped func`, or `struct{ f scoped func }`,
			// may receive one).
			if IsEscapableType(paramT) && !IsEscapableType(at) {
				panic(fmt.Sprintf(refuseV3ScopedEscape, qualTypeString(at), "call argument to "+userExprString(cx.Func, c.pkgPath)))
			}
			// Passing a read-only value where mut is required is refused.
			if isDefer && !cx.GetSpan().IsZero() {
				*c.curNode = cx
			}
			c.checkMutCompat(at, paramT)
		}
	}
	// lent lists the parameters that receive a scoped value; the function
	// entered at run time must be checked code that declares them scoped.
	var lent []int
	noteLent := func(i int, paramT Type) {
		at := min(i, len(calleeFT.Params)-1)
		if paramT != nil && paramT != gRealmType && !IsEscapableType(paramT) &&
			(len(lent) == 0 || lent[len(lent)-1] != at) {
			lent = append(lent, at)
		}
	}
	setLent := func() {
		if lent != nil {
			if pkg := c.knownCalleePkg(cx, recvT); pkg != "" && !isPackageV3(c.store, pkg) {
				callee := userExprString(cx.Func, c.pkgPath)
				if sx, ok := cx.Func.(*SelectorExpr); ok {
					callee = string(sx.Sel)
				}
				panic(fmt.Sprintf(refuseV3LentToUnchecked, pkg, callee))
			}
		}
		cx.lentParams = lent
	}
	// `f(g())`: each result of g binds to its own parameter.
	if inner, ok := soleCallArg(cx); ok {
		if tt, _ := evalStaticTypeOfSafe(c.store, c.curBlock(), inner).(*tupleType); tt != nil && len(tt.Elts) > 1 {
			for i, at := range c.checkCallMulti(inner) {
				noteLent(i, paramAt(i))
				if i == 0 && calleeFT.IsCrossing() {
					continue
				}
				pure = pure && pure09Arg(at)
				checkArg(at, paramAt(i), false)
			}
			setLent()
			return c.results09(cx, recvT, calleeFT, pure)
		}
	}
	for i, arg := range cx.Args {
		paramT := paramAt(i)
		noteLent(i, paramT)
		// Crossing arg 0 (`cur` or `cross(cur)`): check capture safety on `cur`, then continue.
		if i == 0 && calleeFT.IsCrossing() {
			at := c.checkExpr(arg, gRealmType)
			if isDefer && !IsEscapableType(at) {
				panic(fmt.Sprintf(refuseV3ScopedEscape, qualTypeString(at), "defer argument"))
			}
			continue
		}
		deferScoped := false
		if isDefer && paramT != nil && paramT != gRealmType && IsScopedType(paramT) {
			var fl *FuncLitExpr
			if fl, deferScoped = c.deferScopedArg(arg); fl != nil {
				c.inPlace, c.deferIn = fl, true
			}
		}
		at := c.checkExpr(arg, paramT)
		c.inPlace = nil
		pure = pure && (pure09Arg(at) || at == nil && isNilLit(arg))
		checkArg(at, paramT, deferScoped)
	}
	setLent()
	return c.results09(cx, recvT, calleeFT, pure)
}

// deferScopedArg reports whether arg is a non-crossing func literal or a
// deferrable local func (possibly wrapped in named scoped func conversions
// such as `lib.Cb(arg)`), which a deferred call may hold for a scoped func
// parameter without capturing `cur` or any outer scoped value.
func (c *v3Checker) deferScopedArg(arg Expr) (*FuncLitExpr, bool) {
	for {
		switch a := arg.(type) {
		case *FuncLitExpr:
			ft, _ := a.Type.GetAttribute(ATTR_TYPE_VALUE).(*FuncType)
			if ft != nil && !ft.IsCrossing() {
				return a, true
			}
			return nil, false
		case *NameExpr:
			if b, found, _ := c.lookupVar(a.Name); found && b.deferrable {
				return nil, true
			}
			return nil, false
		case *CallExpr:
			ct := c.namedType(a.Func)
			if ct == nil || ct == gRealmType || !IsScopedType(ct) || len(a.Args) != 1 {
				return nil, false
			}
			arg = a.Args[0]
		default:
			return nil, false
		}
	}
}

// results09 returns the result types of call cx. A gno 0.9 function or method
// called by name with pure arguments returns only what it made, its package's
// data or another realm's: a reference result is mut (the run-time realm
// rules still guard data that is not the caller's).
func (c *v3Checker) results09(cx *CallExpr, recvT Type, ft *FuncType, pure bool) []Type {
	rts := FieldTypeList(ft.Results).Types()
	if !pure || cx.WithCross || ft.IsCrossing() {
		return rts
	}
	if pkg := c.knownCalleePkg(cx, recvT); pkg == "" || IsRealmPath(pkg) || isPackageV3(c.store, pkg) {
		return rts
	}
	for i, rt := range rts {
		switch bt := baseOf(rt).(type) {
		case *InterfaceType:
			if bt.IsEmptyInterface() || rt.TypeID() == gErrorType.TypeID() {
				continue
			}
		case *PointerType, *SliceType, *MapType:
		default:
			continue
		}
		if !IsMutType(rt) && IsEscapableType(rt) {
			rts[i] = WithMut(rt)
		}
	}
	return rts
}

// pure09Arg reports whether a value of type t given to 0.9 code lets it hand
// back nothing read-only: every reference reachable in t is mut (0.9 fields
// never are), or t holds none; a realm counts as pure.
func pure09Arg(t Type) bool { return pure09Type(t, map[Type]bool{}) }

func pure09Type(t Type, seen map[Type]bool) bool {
	if t == nil {
		return false
	}
	if t == gRealmType {
		return true
	}
	if dt, ok := t.(*DeclaredType); ok {
		if seen[dt] {
			return true // a cycle adds no new reference
		}
		seen[dt] = true
	}
	switch bt := baseOf(t).(type) {
	case PrimitiveType:
		return true
	case *ArrayType:
		return pure09Type(bt.Elt, seen)
	case *StructType:
		for _, f := range bt.Fields {
			if !pure09Type(f.Type, seen) {
				return false
			}
		}
		return true
	case *PointerType:
		return bt.Mut && pure09Type(bt.Elt, seen)
	case *SliceType:
		return bt.Mut && pure09Type(bt.Elt, seen)
	case *MapType:
		return bt.Mut && pure09Type(bt.Key, seen) && pure09Type(bt.Value, seen)
	}
	return false // an interface may hold anything
}

// nilIfaceConvType returns I for x the constant `I(nil)`, a nil interface
// value: its value carries no type, so take the conversion's.
func nilIfaceConvType(x Expr) Type {
	cx, ok := x.(*ConstExpr)
	if !ok || cx.T != nil {
		return nil
	}
	if _, isConv := cx.Source.(*CallExpr); !isConv {
		return nil
	}
	return cachedStaticTypeOf(cx)
}

// checkArgTypes checks cx's arguments and returns their types, spreading a
// sole multi-result call `f(g())` into one type per result.
func (c *v3Checker) checkArgTypes(cx *CallExpr) []Type {
	ats := make([]Type, len(cx.Args))
	for i, a := range cx.Args {
		ats[i] = c.checkExpr(a, nil)
	}
	if len(ats) == 1 {
		if tt, ok := ats[0].(*tupleType); ok {
			return tt.Elts
		}
	}
	return ats
}

// soleCallArg returns the call that is cx's only argument, if it is one.
func soleCallArg(cx *CallExpr) (*CallExpr, bool) {
	if len(cx.Args) != 1 {
		return nil, false
	}
	inner, ok := cx.Args[0].(*CallExpr)
	return inner, ok
}

// knownCalleePkg returns the package of the declared function or concrete
// method that cx calls, or "" when only run time knows the function entered.
func (c *v3Checker) knownCalleePkg(cx *CallExpr, recvT Type) string {
	sx, ok := cx.Func.(*SelectorExpr)
	if !ok {
		return ""
	}
	switch sx.Path.Type {
	case VPBlock:
		if pn := c.selectorPackageNode(sx); pn != nil && isDeclaredFuncAt(pn, sx.Path.Index) {
			return pn.PkgPath
		}
	case VPValMethod, VPPtrMethod, VPDerefValMethod, VPDerefPtrMethod:
		if dt := unwrapDeclaredType(recvT); dt != nil {
			return dt.PkgPath
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func (c *v3Checker) selectorPackageNode(sx *SelectorExpr) *PackageNode {
	switch x := sx.X.(type) {
	case *ConstExpr:
		switch v := x.V.(type) {
		case *PackageValue:
			pn, _ := v.GetBlock(c.store).GetSource(c.store).(*PackageNode)
			return pn
		case RefValue:
			if v.PkgPath != "" && c.store != nil {
				pn, _ := c.store.GetBlockNodeSafe(PackageNodeLocation(v.PkgPath)).(*PackageNode)
				return pn
			}
		case *PackageNode:
			return v
		}
	case *NameExpr:
		if p, ok := x.GetAttribute(ATTR_PACKAGE_PATH).(string); ok && c.store != nil {
			pn, _ := c.store.GetBlockNodeSafe(PackageNodeLocation(p)).(*PackageNode)
			return pn
		}
	}
	return nil
}

func isROFromMutIface(t Type) bool {
	if it, ok := baseOf(t).(*InterfaceType); ok {
		return it.roFromMut
	}
	return false
}

func (c *v3Checker) checkMutCompat(actual, expected Type) {
	if actual == nil || expected == nil {
		return
	}
	it, isIface := baseOf(expected).(*InterfaceType)
	if isIface {
		if _, actIface := baseOf(actual).(*InterfaceType); !actIface && valueViewLosesMut(c.store, actual) {
			panic(fmt.Sprintf(refuseV3ROValueInIface, qualTypeString(actual), qualTypeString(expected)))
		}
	}
	if isMutFuncType(actual) && !isMutFuncType(expected) && !isIface {
		panic(fmt.Sprintf(refuseV3MutFuncLost, qualTypeString(actual), qualTypeString(expected)))
	}
	if IsMutType(expected) && !IsMutType(actual) && (!isIface || cannotEnterMutIface(c.store, actual)) {
		panic(fmt.Sprintf(refuseV3ROToMut, qualTypeString(actual), qualTypeString(expected)))
	}
	// Option A interface satisfaction (F-G Route 1) + method signature mut/scoped check.
	if isIface && len(it.Methods) > 0 {
		if _, actIface := baseOf(actual).(*InterfaceType); !actIface {
			if mname, reason, bad := ifaceMethodMutMismatch(c.store, it, actual, IsMutType(expected), IsMutType(actual)); bad {
				if !IsMutType(expected) && reason == v3PlainIfaceHides {
					expStr := qualTypeString(expected)
					panic(fmt.Sprintf(
						"gno 0.10: cannot satisfy non-mut interface %s with %s because method %s %s (use mut %s)",
						expStr, qualTypeString(actual), mname, reason, strings.TrimPrefix(expStr, "read-only ")))
				}
				panic(fmt.Sprintf(
					"gno 0.10: cannot satisfy interface %s with %s because method %s %s",
					qualTypeString(expected), qualTypeString(actual), mname, reason))
			}
		}
	}
	if !v3TypeMutCompat(c.store, actual, expected, false, nil) {
		panic(fmt.Sprintf(
			"gno 0.10: incompatible mut/scoped qualifiers assigning %s to %s",
			qualTypeString(actual), qualTypeString(expected)))
	}
}

// isROProjectedPlace reports whether place x holds a read-only-projected copy
// of a mut-bearing type (e.g. `cp := *ro` on `*Box`, `*avl.Tree`, `*[1]mut *int`,
// `a.(Holder)`, or `MutSlice`). Taking `&cp`, slicing `cp[:]`, or calling mut
// pointer-receiver methods on such a place must stay read-only.
func (c *v3Checker) isROProjectedPlace(x Expr, eff Type) bool {
	if eff == nil {
		return false
	}
	if containsROClonedDeclared(eff) {
		return true
	}
	canon := evalStaticTypeOfSafe(c.store, c.curBlock(), x)
	if canon != nil && ContainsMutType(canon) && !v3TypeMutCompat(c.store, eff, canon, false, nil) {
		return true
	}
	return false
}

func (c *v3Checker) isPlaceMutable(x Expr) bool {
	switch ex := x.(type) {
	case *NameExpr:
		if b, found, defScope := c.lookupVar(ex.Name); found {
			effType, fromOuter, canWriteVar := c.captureVarInfo(ex.Name, b, defScope, false)
			if fromOuter && !canWriteVar {
				return false
			}
			if c.isROProjectedPlace(ex, effType) {
				return false
			}
			return true
		}
		return c.ownGlobalsWritable()
	case *StarExpr:
		pt := c.exprReceiverType(ex.X)
		return IsMutType(pt)
	case *IndexExpr:
		xt := c.exprReceiverType(ex.X)
		if xt != nil && xt.Kind() == ArrayKind {
			return c.isPlaceMutable(ex.X)
		}
		return IsMutType(xt)
	case *SelectorExpr:
		if ex.Path.Type == VPBlock {
			if c.isForeignPkgSel(ex) {
				return false
			}
			return c.ownGlobalsWritable()
		}
		xt := c.exprReceiverType(ex.X)
		if xt != nil && xt.Kind() == PointerKind {
			return IsMutType(xt)
		}
		return c.isPlaceMutable(ex.X)
	case *CompositeLitExpr:
		return true
	default:
		return false
	}
}

// isForeignPkgSel reports whether sx (a VPBlock selector) names another
// package's member; an own global in a closure preprocessed early (a range
// or switch header) arrives as `pkg.X` too.
// effectiveFieldType returns field name's type as xt (a struct, or a pointer
// to one) declares it, or nil if xt has no such direct field.
func effectiveFieldType(xt Type, name Name) Type {
	if pt, ok := baseOf(xt).(*PointerType); ok {
		xt = pt.Elt
	}
	st, ok := baseOf(xt).(*StructType)
	if !ok {
		return nil
	}
	for i := range st.Fields {
		if st.Fields[i].Name == name {
			return st.Fields[i].Type
		}
	}
	return nil
}

func (c *v3Checker) isForeignPkgSel(sx *SelectorExpr) bool {
	cx, ok := sx.X.(*ConstExpr)
	if !ok {
		return true
	}
	ref, ok := cx.V.(RefValue)
	return !ok || ref.PkgPath != c.pkgPath
}

func (c *v3Checker) receiverIsMutable(sx *SelectorExpr, recvExpr Expr, recvType Type) bool {
	if sx != nil {
		switch sx.Path.Type {
		case VPValMethod:
			// Value receiver mutability (mut fields / mut func receiver) is
			// validated by checkMethodRecvBind against the declared receiver.
			return true
		case VPDerefValMethod:
			return IsMutType(recvType)
		case VPDerefInterface:
			if pt, ok := baseOf(recvType).(*PointerType); ok {
				return pt.Mut && IsMutType(pt.Elt)
			}
			return false
		}
	}
	if IsMutType(recvType) {
		return true
	}
	// Auto-addressed `&localVar` synthesized by preprocess for pointer-receiver methods.
	if rx, ok := recvExpr.(*RefExpr); ok {
		return c.isPlaceMutable(rx.X)
	}
	return false
}

func (c *v3Checker) exprReceiverType(x Expr) Type {
	if nx, ok := x.(*NameExpr); ok {
		if b, found, defScope := c.lookupVar(nx.Name); found {
			effType, _, _ := c.captureVarInfo(nx.Name, b, defScope, false)
			return effType
		}
		if gt := c.pn.GetStaticTypeOf(c.store, nx.Name); gt != nil {
			if c.ownGlobalsWritable() {
				return c.ownGlobalType(nx.Name, gt)
			}
			return ROProject(gt)
		}
	}
	if rx, ok := x.(*RefExpr); ok {
		et := c.exprReceiverType(rx.X)
		return &PointerType{Elt: et, Mut: c.isPlaceMutable(rx.X)}
	}
	// The effective type, not the declared one: a place reached through a
	// read-only holder is read-only whatever its fields declare.
	return c.checkExpr(x, nil)
}

// checkMethodRecvBind checks receiver qualifier compatibility for both value-
// and pointer-receiver concrete methods: a read-only holder or RO-projected
// copy (`cp := *ro`) cannot feed a receiver expecting declared `mut` fields.
func (c *v3Checker) checkMethodRecvBind(xt Type, sx *SelectorExpr, mft *FuncType) {
	if mft == nil || len(mft.Params) == 0 {
		return
	}
	recvDecl := mft.Params[0].Type
	switch sx.Path.Type {
	case VPValMethod, VPDerefValMethod:
		held := xt
		if pt, ok := baseOf(xt).(*PointerType); ok {
			held = pointeeView(pt)
		}
		if !IsMutType(recvDecl) && (recvDecl.Kind() == StructKind || recvDecl.Kind() == ArrayKind) &&
			ContainsMutType(recvDecl) && !v3TypeMutCompat(c.store, held, recvDecl, false, nil) {
			panic(fmt.Sprintf(
				"gno 0.10: cannot use value-receiver method %s on %s: type %s has mut fields (use a pointer receiver or a mut value)",
				sx.Sel, qualTypeString(held), qualTypeString(recvDecl)))
		}
		c.checkMutCompat(held, recvDecl)
	case VPPtrMethod, VPDerefPtrMethod:
		held := xt
		if _, isPtr := baseOf(held).(*PointerType); !isPtr {
			held = &PointerType{Elt: held, Mut: c.isPlaceMutable(sx.X)}
		}
		// If a mut pointer receiver is called on a non-mut pointer, defer to
		// receiverIsMutable / refuseV3WriteReadOnly for the standard diagnostic;
		// check inner qualifiers whenever held is mut or recvDecl is non-mut.
		if IsMutType(recvDecl) && !IsMutType(held) {
			return
		}
		c.checkMutCompat(held, recvDecl)
	}
}

// valueViewLosesMut reports whether t is a read-only view of a type whose
// value-receiver methods expect its declared `mut` fields. An interface
// forgets the view, so such a value cannot be put in one.
func valueViewLosesMut(store Store, t Type) bool {
	return valueViewLosesMutSeen(store, t, map[Type]bool{})
}

func valueViewLosesMutSeen(store Store, t Type, seen map[Type]bool) bool {
	if seen[t] {
		return false
	}
	switch ct := t.(type) {
	case *PointerType:
		return valueViewLosesMutSeen(store, pointeeView(ct), seen)
	case *DeclaredType:
		seen[t] = true
		canon := ct.Canonical()
		if !ct.isMut && canon != ct && !v3TypeMutCompat(store, ct, canon, false, nil) {
			for i := range canon.Methods {
				fv, _ := canon.Methods[i].V.(*FuncValue)
				mft := v3MethodFuncType(store, fv)
				if mft != nil && !isUnboundCrossing(mft) && len(mft.Params) > 0 && mft.Params[0].Type.Kind() != PointerKind {
					return true
				}
			}
		}
		// Promoted methods reach the embedded fields.
		return valueViewLosesMutSeen(store, ct.Base, seen)
	case *StructType:
		for i := range ct.Fields {
			if ct.Fields[i].Embedded && valueViewLosesMutSeen(store, ct.Fields[i].Type, seen) {
				return true
			}
		}
	}
	return false
}

// isMutIfaceRecv reports whether the interface receiver of sx is writable
// (requiring both pointer and interface layers to be mut for VPDerefInterface).
func isMutIfaceRecv(recvType Type, sx *SelectorExpr) bool {
	if sx.Path.Type == VPDerefInterface {
		if pt, ok := baseOf(recvType).(*PointerType); ok {
			return pt.Mut && IsMutType(pt.Elt)
		}
		return false
	}
	return IsMutType(recvType)
}

// isIfaceMethodReadOnly reports whether sx selects a 0.10 non-crossing
// read-only interface method (IfaceMethodRead) on recvType.
func (c *v3Checker) isIfaceMethodReadOnly(recvType Type, sx *SelectorExpr) bool {
	itType := recvType
	if sx.Path.Type == VPDerefInterface {
		if pt, ok := baseOf(recvType).(*PointerType); ok {
			itType = pt.Elt
		}
	}
	if it, ok := baseOf(itType).(*InterfaceType); ok {
		for i := range it.Methods {
			im := &it.Methods[i]
			if im.Name == sx.Sel && !isRestrictedName(im.Name, im.originPkg(it.PkgPath), c.pkgPath) {
				if im.MutRecv != IfaceMethodRead {
					return false
				}
				if mft, ok := baseOf(im.Type).(*FuncType); ok && mft.IsCrossing() {
					return false
				}
				return true
			}
		}
	}
	return false
}

// methodRequiresMutReceiver reports whether calling (call) or binding method
// sx of recvType needs a writable receiver.
func (c *v3Checker) methodRequiresMutReceiver(recvType Type, sx *SelectorExpr, call bool) bool {
	if recvType == nil {
		return false
	}
	switch sx.Path.Type {
	case VPInterface, VPDerefInterface:
		// Per-method `mut` on 0.10 interfaces: any `mut M(...)` method (or a
		// method a plain interface could not declare) requires a `mut I`
		// receiver. Read-only methods may be called on plain `I` or `mut I`;
		// method values taken from `mut I` stay scoped.
		itType := recvType
		if sx.Path.Type == VPDerefInterface {
			if pt, ok := baseOf(recvType).(*PointerType); ok {
				itType = pt.Elt
			}
		}
		if it, ok := baseOf(itType).(*InterfaceType); ok {
			for i := range it.Methods {
				im := &it.Methods[i]
				if im.Name == sx.Sel && !isRestrictedName(im.Name, im.originPkg(it.PkgPath), c.pkgPath) {
					mft, ok := baseOf(im.Type).(*FuncType)
					if ok && mft.IsCrossing() {
						return false
					}
					if im.MutRecv == IfaceMethodMut {
						return true
					}
					fromMut := IsMutType(itType) || isROFromMutIface(itType)
					if !call && fromMut && im.MutRecv != IfaceMethodRead {
						return true
					}
					if ok {
						for j := range mft.Params {
							if plainIfaceParamNeedsMut(mft.Params[j].Type) {
								return true
							}
						}
						// A plain interface declares no mut or scoped result.
						for j := 0; fromMut && j < len(mft.Results); j++ {
							rt := mft.Results[j].Type
							if ContainsBoundaryMutType(rt) || !IsEscapableType(rt) {
								return true
							}
						}
					}
					return false
				}
			}
		}
		return IsMutType(itType) || isROFromMutIface(itType)
	case VPValMethod, VPPtrMethod, VPDerefValMethod, VPDerefPtrMethod:
		// Look up the method's declared receiver type on the *DeclaredType.
		dt := unwrapDeclaredType(recvType)
		if dt == nil {
			return false
		}
		if idx, ok := dt.lookupMethod(sx.Sel); ok {
			fv := dt.Canonical().Methods[idx].V.(*FuncValue)
			if mft := v3MethodFuncType(c.store, fv); mft != nil && len(mft.Params) > 0 {
				return ContainsBoundaryMutType(mft.Params[0].Type)
			}
		}
	}
	return false
}

func unwrapDeclaredType(t Type) *DeclaredType {
	if pt, ok := t.(*PointerType); ok {
		t = pt.Elt
	}
	if dt, ok := t.(*DeclaredType); ok {
		return dt
	}
	return nil
}

// ownGlobalType returns the type of own package variable name (static type
// gt) where it is writable: its declared type, or `mut` when it is declared
// without a type from a fresh value (`&T{}`, `T{}`, make, new), as a local is.
func (c *v3Checker) ownGlobalType(name Name, gt Type) Type {
	if IsMutType(gt) || c.pn.FileSet == nil {
		return gt
	}
	switch baseOf(gt).(type) {
	case *PointerType, *SliceType, *MapType:
	default:
		return gt
	}
	_, d, ok := c.pn.FileSet.GetDeclForSafe(name)
	if !ok {
		return gt
	}
	vd, ok := (*d).(*ValueDecl)
	if !ok || vd.Type != nil {
		return gt
	}
	if len(vd.Values) == 1 && c.isPure09Call(vd.Values[0]) {
		return WithMut(gt) // `var a, b = lib09.New()` too
	}
	if len(vd.Values) != len(vd.NameExprs) {
		return gt
	}
	for i := range vd.NameExprs {
		if vd.NameExprs[i].Name == name && c.isFreshInit(vd.Values[i]) {
			if rx, ok := vd.Values[i].(*RefExpr); ok {
				if _, isComp := rx.X.(*CompositeLitExpr); isComp {
					if pt, ok := baseOf(gt).(*PointerType); ok {
						switch baseOf(pt.Elt).(type) {
						case *SliceType, *MapType:
							return &PointerType{Elt: WithMut(pt.Elt), Mut: true}
						}
					}
				}
			}
			return WithMut(gt)
		}
	}
	return gt
}

// isFreshInit reports whether package initializer x, as written (it may not
// be preprocessed yet), allocates a new value.
func (c *v3Checker) isFreshInit(x Expr) bool {
	switch ex := x.(type) {
	case *CompositeLitExpr:
		return true
	case *RefExpr:
		_, ok := ex.X.(*CompositeLitExpr)
		return ok
	case *CallExpr:
		switch fx := ex.Func.(type) {
		case *NameExpr: // not preprocessed yet
			if fx.Name == "make" || fx.Name == "new" {
				_, _, shadowed := c.pn.FileSet.GetDeclForSafe(fx.Name)
				return !shadowed
			}
		case *ConstExpr:
			if n := uverseName(fx); n != "" {
				return n == "make" || n == "new"
			}
		}
		return c.isStringToSliceConv(ex)
	}
	return false
}

// isPure09Call reports whether preprocessed package initializer x calls a gno
// 0.9 function by name with pure arguments: its results are mut (results09).
func (c *v3Checker) isPure09Call(x Expr) bool {
	cx, ok := x.(*CallExpr)
	if !ok || cx.WithCross {
		return false
	}
	pkg := c.knownCalleePkg(cx, nil) // a function named in its package
	if pkg == "" || IsRealmPath(pkg) || isPackageV3(c.store, pkg) {
		return false
	}
	if ft, ok := baseOf(evalStaticTypeOfSafe(c.store, c.pn, cx.Func)).(*FuncType); !ok || ft.IsCrossing() {
		return false
	}
	for _, a := range cx.Args {
		at := evalStaticTypeOfSafe(c.store, c.pn, a)
		// A fresh value is pure only if what it holds is (see pure09Arg).
		if !isNilLit(a) && !(c.isFreshInit(a) && pure09Arg(WithMut(at))) &&
			!c.isPure09Call(a) && !pure09Arg(at) {
			return false
		}
	}
	return true
}

// isStringToSliceConv reports whether cx is `[]byte(s)` or `[]rune(s)` (any
// slice type) of a string, which copies into a new array.
func (c *v3Checker) isStringToSliceConv(cx *CallExpr) bool {
	if len(cx.Args) != 1 {
		return false
	}
	var ct Type
	switch fx := cx.Func.(type) {
	case *SliceTypeExpr:
		return c.isStringExpr(cx.Args[0])
	case *NameExpr, *SelectorExpr:
		ct = c.namedType(fx)
	default:
		ct = convType(fx)
	}
	if _, ok := baseOf(ct).(*SliceType); !ok {
		return false
	}
	return c.isStringExpr(cx.Args[0])
}

func (c *v3Checker) isStringExpr(x Expr) bool {
	if bl, ok := x.(*BasicLitExpr); ok {
		return bl.Kind == STRING
	}
	t := evalStaticTypeOfSafe(c.store, c.curBlock(), x)
	return t != nil && t.Kind() == StringKind
}

// viewThrough returns inner as read through holder. An array value is its own
// holder, like a struct value: a read-only view of it has already lost `mut`
// on its elements. Anything else gives a read-only view unless it is `mut`.
func viewThrough(holder, inner Type) Type {
	if _, isArr := baseOf(holder).(*ArrayType); isArr || IsMutType(holder) {
		return inner
	}
	return ROProject(inner)
}

// pointeeView returns what a pointer of type pt lets its holder see.
func pointeeView(pt *PointerType) Type {
	if pt.Mut {
		return pt.Elt
	}
	return ROProject(pt.Elt)
}

func isAnyInterface(t Type) bool {
	if t == nil {
		return false
	}
	it, ok := baseOf(t).(*InterfaceType)
	return ok && it.IsEmptyInterface()
}

func indexElemType(xt Type) Type {
	if xt == nil {
		return nil
	}
	if xt.Kind() == PointerKind {
		xt = xt.Elem()
	}
	switch bt := baseOf(xt).(type) {
	case *SliceType:
		return bt.Elt
	case *ArrayType:
		return bt.Elt
	case *MapType:
		return bt.Value
	case PrimitiveType:
		if bt.Kind() == StringKind {
			return Uint8Type
		}
	}
	return nil
}

func evalStaticTypeSafe(store Store, bn BlockNode, x Expr) (res Type) {
	if x == nil {
		return nil
	}
	defer func() { _ = recover() }()
	return evalStaticType(store, bn, x)
}

func evalStaticTypeOfSafe(store Store, bn BlockNode, x Expr) (res Type) {
	if x == nil {
		return nil
	}
	defer func() { _ = recover() }()
	return evalStaticTypeOf(store, bn, x)
}

func getTypeSafe(x Expr) (res Type) {
	if x == nil {
		return nil
	}
	defer func() { _ = recover() }()
	return getType(x)
}
