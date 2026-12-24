package gnolang

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path"
	"slices"
	"strings"
	"sync"

	"go.uber.org/multierr"
	"golang.org/x/tools/go/ast/astutil"

	gnoparser "github.com/gnolang/gno/gnovm/pkg/parser"
	"github.com/gnolang/gno/tm2/pkg/std"
)

/*
	Type-checking (using go/types).
	Refer to the [Lint and Transpile ADR](./adr/pr4264_lint_transpile.md).
	XXX move to pkg/gnolang/importer.go.
*/

// While makeGnoBuiltins() returns a *std.MemFile to inject into each package,
// they may need to import a central package if they declare any types,
// otherwise each .gnobuiltins.gno would be declaring their own types.
// The map must not be mutated afterwards: it is read concurrently by parallel
// type-checks.
var gnoBuiltinsCache = sync.OnceValue(func() map[string]*std.MemPackage {
	return map[string]*std.MemPackage{
		"gnobuiltins/gno0p9": gnoBuiltinsGno0p9(),
	}
})

func gnoBuiltinsGno0p9() *std.MemPackage { // 0.9
	mpkg := &std.MemPackage{Type: MPStdlibProd, Name: "gno0p9", Path: "gnobuiltins/gno0p9"}
	mpkg.SetFile("gno0p9.gno", `package gno0p9
type realm interface {
    Address() address
    PkgPath() string
    Previous() realm
    IsCode() bool
    IsUser() bool
    IsUserCall() bool
    IsUserRun() bool
    IsEphemeral() bool
    IsCurrent() bool
    Sub(subpath string) realm
    Subpath() string
    String() string
    // seal mirrors the VM's undeclarable .seal marker so go/types rejects
    // structural forgeries that reproduce only realm's public methods.
    seal()
}
type Realm = realm

type address string
func (a address) String() string { return string(a) }
func (a address) IsValid() bool { return false } // shim
type Address = address
`)
	return mpkg
}

func gnoBuiltinsMemPackage(pkgPath string) *std.MemPackage {
	if !strings.HasPrefix(pkgPath, "gnobuiltins/") {
		panic("expected pkgPath to start with gnobuiltins/")
	}
	mpkg, ok := gnoBuiltinsCache()[pkgPath]
	if !ok {
		panic("unrecognized gnobuiltins pkgpath")
	}
	return mpkg
}

func makeGnoBuiltins(pkgName string, gnoVersion string) *std.MemFile {
	if !IsSupportedGnoVersion(gnoVersion) {
		panic("unsupported gno.mod version " + gnoVersion)
	}
	const gnoBuiltins = `package %s
import "gnobuiltins/gno0p9"

func istypednil(x any) bool { return false } // shim
func cross(rlm realm) realm { return rlm } // shim — explicit cross-call form. See gnovm/adr/pr5669_cross_explicit.md
func revive[F any](fn F) any { return nil } // shim
type realm = gno0p9.Realm
type address = gno0p9.Address
`
	return &std.MemFile{
		Name: ".gnobuiltins.gno", // because GoParseMemPackage expects .gno.
		Body: fmt.Sprintf(gnoBuiltins, pkgName),
	}
}

// MemPackageGetter implements the GetMemPackage() method. It is a subset of
// [Store], separated for ease of testing.
type MemPackageGetter interface {
	GetMemPackage(pkgPath string) *std.MemPackage
}

// Wrap the getter and intercept "gnobuiltins/*" paths, which is only used for
// type-checking. Also intercept mpkg namely for integration
// xxx_test *_test.gno files to import the target package.
type gimpGetterWrapper struct {
	mpkg   *std.MemPackage
	getter MemPackageGetter
}

func (gw gimpGetterWrapper) GetMemPackage(pkgPath string) *std.MemPackage {
	if strings.HasPrefix(pkgPath, "gnobuiltins/") {
		return gnoBuiltinsMemPackage(pkgPath)
	} else if gw.mpkg != nil && gw.mpkg.Type != MPFiletests && gw.mpkg.Path == pkgPath {
		return gw.mpkg
	} else if gw.getter == nil {
		// Reached only if a pass needs an import but no getter was supplied.
		// The chain leaves TestGetter nil because ProdOnly means the passes
		// that consult it never run; if ProdOnly were dropped there, say so
		// here rather than nil-dereferencing into an opaque "internal error".
		panic(fmt.Sprintf("gotypecheck: no getter configured to import %q "+
			"(set Getter/TestGetter, or set ProdOnly to skip the test passes)",
			pkgPath))
	} else {
		return gw.getter.GetMemPackage(pkgPath)
	}
}

// mode for both mpkg to type-check, as well as all imports.
type TypeCheckMode int

const (
	TCLatestStrict  TypeCheckMode = iota // require latest gnomod.toml gno version, forbid drafts
	TCGenesisStrict                      // require latest gnomod.toml gno version, allow drafts
	TCLatestRelaxed                      // generate latest gnomod.toml if missing
)

// RequiresLatestGnoMod returns true if the type check mode requires latest gno.mod version
func (m TypeCheckMode) RequiresLatestGnoMod() bool {
	return m == TCLatestStrict || m == TCGenesisStrict
}

// TypeCheckCache is a permanent cache for packages imported using MPFProd,
// excluding tests.
type TypeCheckCache map[string]*types.Package

type TypeCheckOptions struct {
	// Getter is the normal package import getter, without test stdlibs.
	Getter MemPackageGetter
	// TestGetter is the package import getter for test stdlibs with overrides
	// when importing from *_test.gno|*_filetest.gno.
	TestGetter MemPackageGetter
	// Mode is the [TypeCheckMode]. Refer to the type documentation.
	Mode TypeCheckMode

	// Cache is an optional permanent cache of already imported standard
	// libraries. Packages found in the Cache won't need to be type checked
	// again.
	Cache TypeCheckCache

	// Fset, if non-nil, is used for Go parsing instead of creating a new one.
	// After TypeCheckMemPackage returns, it contains the file position
	// information from the parsed package.
	Fset *token.FileSet

	// ProdOnly stops after type-checking production files, skipping the
	// with-tests, xxx_test and _filetest passes.
	//
	// Every file is still PARSED (see GoParseMemPackage below), so a syntax
	// error anywhere — including in a _test.gno — still fails. Only the
	// type-checking of test files is skipped.
	//
	// Set by the chain at AddPackage. Test files can never execute on chain
	// (runMemPackage demotes MP*All to MP*Prod, and importers filter MPFProd),
	// so their type-check verdict has no on-chain meaning. It does, however,
	// have a cost: resolving a test file's stdlib imports goes through
	// TestGetter, which reads a test-stdlib overlay from the node's local
	// filesystem — putting node-local state into a gas-metered consensus
	// computation. That forked topaz-1 at block 301381. See
	// gno.land/adr/pr6025_prod_only_typecheck_at_addpackage.md.
	//
	// Defaults false, so `gno test`, `gno lint` and the gnovm test harness
	// keep checking test files.
	ProdOnly bool

	// LintInfo, if set, is called with the package's production go/types
	// package, files and Info (uses/selections filled). It is a `gno lint`
	// hook; the chain never sets it, so the consensus path is unchanged.
	LintInfo func(pkg *types.Package, files []*ast.File, info *types.Info)

	// AlreadyOnChain marks source the chain has ALREADY admitted: re-read
	// from the store (node start re-checks every stored stdlib), or replayed
	// from genesis (every tx InitChain delivers, including the history a
	// hardfork carries). A rule added since would refuse a package the chain
	// has been running, and the node would not start.
	//
	// Rules that gate ADMISSION are therefore skipped here: they ran when the
	// source was admitted, under whatever binary admitted it. Everything the
	// type-checker does to decide what a package MEANS still runs.
	//
	// Defaults false. AddPackage, Run and EnablePackage set it from
	// auth.IsGenesisReplay, so a live deploy is always checked.
	AlreadyOnChain bool

	// LegacyCopies skips the checkCopies bound on the checked package, for
	// genesis replay of packages accepted before the bound existed.
	LegacyCopies bool
}

// TypeCheckMemPackage performs type validation and checking on the given
// mpkg. To retrieve dependencies, it uses getter.
//
// The syntax checking is performed entirely using Go's go/types package.
//
// Args:
//   - tcmode: TypeCheckMode, see comments above.
//   - getter: the normal package import getter without test stdlibs.
//   - tgetter: getter for test stdlibs with overrides when gimp.testing (importing from *_test.gno|*_filetest.gno).
func TypeCheckMemPackage(mpkg *std.MemPackage, opts TypeCheckOptions) (
	pkg *types.Package, errs error,
) {
	var gimp *gnoImporter
	gimp = &gnoImporter{
		pkgPath:   mpkg.Path,
		tcmode:    opts.Mode,
		testing:   false, // only true for imports from testing files.
		getter:    gimpGetterWrapper{nil, opts.Getter},
		tgetter:   gimpGetterWrapper{mpkg, opts.TestGetter},
		cache:     map[string]*gnoImporterResult{},
		onChain:   opts.AlreadyOnChain,
		permCache: opts.Cache,
		fset:      opts.Fset,
		lintInfo:  opts.LintInfo,
		cfg: &types.Config{
			// Pin the accepted Go language version. Left empty, go/types gates
			// syntax at whatever version the validator binary was built with,
			// so the accept/reject verdict (and its error text) becomes a
			// function of the build, not the package — a consensus fork. This
			// is a syntax-acceptance floor only, NOT Gno's runtime semantics:
			// Gno matches no single Go version (no generics, like <go1.18, yet
			// go1.22 per-iteration loopvars, implemented in the interpreter
			// regardless of this value). go1.18 is the minimum the injected
			// .gnobuiltins shim needs (it uses any/type params) and rejects
			// features Gno can't run (min/max, range-over-int/func) here rather
			// than downstream.
			GoVersion: "go1.18",
			Error: func(err error) {
				gimp.Error(err)
			},
		},
		errors: nil,
	}
	gimp.cfg.Importer = gimp

	// wtests is three-state and must NOT be collapsed to !opts.ProdOnly:
	// nil stops nowhere (prod, w/ tests, xxx_test and _filetest all run),
	// a pointer to false stops after the production pass (see ProdOnly),
	// and a pointer to TRUE stops after the with-tests pass — which would
	// silently drop the xxx_test and _filetest passes for `gno test`,
	// `gno lint` and the gnovm test harness.
	var wtests *bool
	if opts.ProdOnly {
		wtests = new(bool)
	}
	pkg, errs = gimp.typeCheckMemPackage(mpkg, wtests, !opts.LegacyCopies)
	return
}

type gnoImporterResult struct {
	pkg     *types.Package
	err     error
	pending bool // for cyclic import detection
}

// gimp.
// gimp type checks.
// gimp remembers.
// gimp.
type gnoImporter struct {
	// when importing self (from xxx_test package) include *_test.gno.
	pkgPath   string
	tcmode    TypeCheckMode
	testing   bool             // if true, use tgetter for stdlibs.
	getter    MemPackageGetter // used for stdlibs if !.testing, and everything else.
	tgetter   MemPackageGetter // used for stdlibs if .testing
	cache     map[string]*gnoImporterResult
	onChain   bool // see TypeCheckOptions.AlreadyOnChain
	permCache TypeCheckCache
	fset      *token.FileSet // if non-nil, used for Go parsing instead of creating a new one.
	cfg       *types.Config
	errors    []error                                                       // there may be many for a single import
	stack     []string                                                      // stack of pkgpaths for cyclic import detection
	lintInfo  func(pkg *types.Package, files []*ast.File, info *types.Info) // optional prod-pass hook
}

// Unused, but satisfies the Importer interface.
func (gimp *gnoImporter) Import(path string) (*types.Package, error) {
	return gimp.ImportFrom(path, "", 0)
}

// Pass through to cfg.Error for collecting all type-checking errors.
func (gimp *gnoImporter) Error(err error) {
	gimp.errors = append(gimp.errors, err)
}

func cacheKey(pkgPath string, testing bool) string {
	if testing {
		return pkgPath + ":testing"
	} else {
		return pkgPath
	}
}

// ImportFrom returns the imported package for the given import
// pkgPath when imported by a package file located in dir.
func (gimp *gnoImporter) ImportFrom(pkgPath, _ string, _ types.ImportMode) (gopkg *types.Package, err error) {
	ck := cacheKey(pkgPath, gimp.testing)
	if result, ok := gimp.cache[ck]; ok {
		if result.pending {
			idx := slices.Index(gimp.stack, pkgPath)
			cycle := gimp.stack[idx:]
			err := ImportCycleError{Cycle: cycle}
			// NOTE: see comment below for ImportNotFoundError.
			// gimp.importErrors = append(gimp.importErrors, err)
			result.err = err
			return nil, err
		} else {
			return result.pkg, result.err
		}
	}
	result := &gnoImporterResult{pending: true}
	gimp.cache[ck] = result
	gimp.stack = append(gimp.stack, pkgPath)
	defer func() {
		gimp.stack = gimp.stack[:len(gimp.stack)-1]
	}()
	// In a vast majority of cases, we can use the permCache if it is set.
	canPerm := gimp.permCache != nil &&
		((!gimp.testing && pkgPath != gimp.pkgPath) || (IsStdlib(pkgPath) && !IsStdlib(gimp.pkgPath)))
	if canPerm {
		pkg := gimp.permCache[ck]
		if pkg != nil {
			result.pkg = pkg
			result.err = nil
			result.pending = false
			return pkg, nil
		}
	}
	var mpkg *std.MemPackage
	if gimp.testing && (IsStdlib(pkgPath) || pkgPath == gimp.pkgPath) {
		mpkg = gimp.tgetter.GetMemPackage(pkgPath)
	} else {
		mpkg = gimp.getter.GetMemPackage(pkgPath)
	}
	if gimp.pkgPath == pkgPath {
		if gimp.testing {
			// xxx_test importing xxx for integration testing
			mpkg = MPFTest.FilterMemPackage(mpkg)
		} else {
			// This happens when type-checking from
			// pkg/test.runFiletest().  Normally when
			// gno.TypeCheckMemPackage() is called for a normal
			// user package which happens to include *_filetest.go
			// file tests gimp.testing will be set to true, but
			// when running the filetests each filetest is run as
			// its own mempackage (with no other files).
			// Furthermore, gnovm internal test/files filetests are
			// type-checked individually (since these testfiles are
			// not part of any package) each as a prod file, so
			// gimp.testing is false, but with gimp.getter and
			// gimp.tgetter set to the same teststore except only
			// tgetter is injected with mpkg being tested.  In
			// order to allow testfiles to have stdlib package
			// paths without overwriting existing stdlibs, in this
			// case we simply fetch it from gimp.getter above.
			mpkg = MPFProd.FilterMemPackage(mpkg)
		}
	} else {
		mpkg = MPFProd.FilterMemPackage(mpkg)
	}
	if mpkg == nil {
		err := ImportNotFoundError{PkgPath: pkgPath}
		// NOTE: When returning an err, Go will strip type information.
		// When panic'd, the type information will be preserved, but
		// the file location information will be lost.  Therefore,
		// return the error but later in printError() parse the message
		// and recast to a gnoImportError.
		// TODO: For completeness we could append to a separate slice
		// and check presence in gimp.importErrors before converting.
		// gimp.importErrors = append(gimp.importErrors, err)
		result.err = err
		result.pending = false
		return nil, err
	}
	// ensure import is not a draft package.
	mod, err := ParseCheckGnoMod(mpkg)
	if err != nil {
		result.err = err
	}
	if gimp.tcmode == TCLatestStrict && mod != nil && mod.Draft {
		// cannot import draft packages after genesis.
		// NOTE: see comment below for ImportNotFoundError.
		err = ImportDraftError{PkgPath: pkgPath}
		result.err = err
		result.pending = false
		return nil, err
	}
	wtests := gimp.testing && gimp.pkgPath == pkgPath
	if mod != nil && mod.Private && !wtests {
		// If the package is private, we cannot import it.
		// Exception: a package's own tests and filetests may import it,
		// directly or through a helper they import.
		err := ImportPrivateError{PkgPath: pkgPath}
		// NOTE: see comment above for ImportNotFoundError.
		result.err = err
		result.pending = false
		return nil, err
	}

	pkg, errs := gimp.typeCheckMemPackage(mpkg, &wtests, false)
	if errs != nil {
		result.err = errs
		result.pending = false
		return nil, errs
	}
	if canPerm {
		gimp.permCache[ck] = pkg
	}
	result.pkg = pkg
	result.err = nil
	result.pending = false
	return pkg, errs
}

// Minimal AST mutation(s) for Go.
// Supports init(cur realm), main(cur realm) by removing the param and
// inserting `var cur realm; _ = cur` so go/types sees the cur variable.
// prep records what was invented and what was removed, for checkDeclNames.
func prepareGoGno0p9(f *ast.File, prep *goPrep) (err error) {
	astutil.Apply(f, nil, func(c *astutil.Cursor) bool { // leaving...
		switch gon := c.Node().(type) {
		case *ast.FuncDecl:
			name := gon.Name.String()
			if gon.Recv == nil && (name == "main" || name == "init") {
				// Strip any single parameter, never fewer shapes: this also
				// runs on imports and replayed source, where a stored
				// `init(_ realm)` must still check. go/types never sees the
				// stripped names, so checkDeclNames judges them itself.
				if len(gon.Type.Params.List) != 1 {
					return true
				}
				insert := gon.Type.End()
				// var cur realm
				curName := &ast.Ident{Name: "cur", NamePos: insert}
				prep.synthetic[curName] = struct{}{}
				prep.stripped[f] = append(prep.stripped[f], gon.Type.Params.List[0])
				gon.Type.Params.List = nil
				if gon.Body == nil {
					return true // go/types reports the missing body
				}
				decl := &ast.DeclStmt{Decl: &ast.GenDecl{
					Tok:    token.VAR,
					TokPos: insert,
					Specs: []ast.Spec{&ast.ValueSpec{
						Names: []*ast.Ident{curName},
						Type:  &ast.Ident{Name: "realm", NamePos: insert},
					}},
				}}
				// _ = cur
				use := &ast.AssignStmt{
					Lhs:    []ast.Expr{&ast.Ident{Name: "_", NamePos: insert}},
					Tok:    token.ASSIGN,
					TokPos: insert,
					Rhs:    []ast.Expr{&ast.Ident{Name: "cur", NamePos: insert}},
				}
				gon.Body.List = append([]ast.Stmt{decl, use}, gon.Body.List...)
			}
		}
		return true
	})
	return err
}

// goPrep is what prepareGoGno0p9 hides from go/types.
type goPrep struct {
	// The `cur` identifiers it invents; not source bindings.
	synthetic map[*ast.Ident]struct{}
	// The main/init parameter it removes, per file; a source binding
	// that go/types never records.
	stripped map[*ast.File][]*ast.Field
}

// Assumes that the code is Gno 0.9.
// If not, first use `gno lint` to transpile the code.
// Returns parsed *types.Package, *token.FileSet, []*ast.File.
//   - wtests: if nil, type check all, including filetests; otherwise returns early.
//   - bound: run checkCopies on every file, for new code but not its imports.
func (gimp *gnoImporter) typeCheckMemPackage(mpkg *std.MemPackage, wtests *bool, bound bool) (
	pkg *types.Package, errs error,
) {
	// See adr/pr4264_lint_transpile.md
	// STEP 2: Check gno.mod version.
	var gnoVersion string
	mod, err := ParseCheckGnoMod(mpkg)
	if err != nil {
		return nil, err
	}
	if gimp.tcmode.RequiresLatestGnoMod() {
		if mod == nil {
			panic(fmt.Sprintf("gnomod.toml not found for package %q", mpkg.Path))
		}
		if !IsSupportedGnoVersion(mod.GetGno()) {
			panic(fmt.Sprintf("expected gnomod.toml gno version %v or %v but got %v",
				GnoVerLatest, GnoVerInterrealmV3, mod.GetGno()))
		}
		gnoVersion = mod.GetGno()
	} else {
		// tcmode is TCLatestRelaxed: missing gnomod.toml → latest.
		if mod == nil {
			// cannot be stdlib; ParseCheckGnoMod auto-generates one.
			if IsStdlib(mpkg.Path) {
				panic("expected ParseCheckGnoMod() to auto-generate a gno.mod for stdlibs")
			}
			gnoVersion = GnoVerLatest
		} else {
			gnoVersion = mod.GetGno()
		}
	}

	// STEP 3: Parse the mem package to Go AST.
	gofset, allgofs, gofs, _gofs, tgofs, errs := GoParseMemPackage(mpkg, gimp.fset)
	if errs != nil {
		return nil, errs
	}
	// Bound before go/types, and before ParseFile runs Go2Gno unchecked.
	if bound {
		for _, gof := range allgofs {
			if err := checkCopies(gof, gofset.File(gof.Pos()).Size()); err != nil {
				return nil, err
			}
		}
	}

	// STEP 3: Prepare for Go type-checking.
	prep := &goPrep{
		synthetic: map[*ast.Ident]struct{}{},
		stripped:  map[*ast.File][]*ast.Field{},
	}
	for _, gof := range allgofs {
		err := prepareGoGno0p9(gof, prep)
		if err != nil {
			panic(fmt.Sprintf("unexpected error: %v", err))
		}
	}

	// STEP 3: Add and Parse .gnobuiltins.go file.
	file := makeGnoBuiltins(mpkg.Name, gnoVersion)
	const parseOpts = parser.ParseComments |
		parser.DeclarationErrors |
		parser.SkipObjectResolution
	gmgof, err := parser.ParseFile(
		gofset,
		path.Join(mpkg.Path, file.Name),
		file.Body,
		parseOpts)
	if err != nil {
		panic(fmt.Errorf("error parsing gotypecheck .gnobuiltins.gno file: %w", err))
	}

	// STEP 4: Type-check Gno0.9 AST in Go (normal/production only).
	if !strings.HasPrefix(mpkg.Path, "gnobuiltins/") {
		gofs = append(gofs, gmgof)
	}
	// NOTE: .Check doesn't return an err, it appends to .errors.  also,
	// gimp.errors may already be populated. For example, even after an
	// import failure the Go type checker will continue to try to import
	// more imports, to collect more errors for the user to see.
	numErrs := len(gimp.errors)
	origTesting := gimp.testing
	defer func() { gimp.testing = origTesting }() // reset after.
	// Preserve gimp.testing, sub-imports are under the same context.
	// gimp.testing = false <-- incorrect!
	pgofs := filterTests(gofset, gofs) // prod gofs.
	// Only the target package's Info is read; imports skip recording one.
	var info *types.Info
	if mpkg.Path == gimp.pkgPath {
		info = newRealmValueInfo()
	}
	if info != nil && gimp.lintInfo != nil {
		info.Selections = map[*ast.SelectorExpr]*types.Selection{}
	}
	pkg, _ = gimp.cfg.Check(mpkg.Path, gofset, pgofs, info)
	if len(gimp.errors) == numErrs && mpkg.Path == gimp.pkgPath && !gimp.onChain {
		gimp.errors = append(gimp.errors, checkRealmValues(gofset, pgofs, info, pkg, mpkg.Path)...)
		gimp.errors = append(gimp.errors, checkLitRealmResults(gofset, pgofs, info, pkg)...)
	}
	if gimp.lintInfo != nil && mpkg.Path == gimp.pkgPath && len(gimp.errors) == numErrs {
		gimp.lintInfo(pkg, pgofs, info)
	}
	// Fail early: there's no point checking the others.
	if len(gimp.errors) != numErrs {
		errs = multierr.Combine(gimp.errors[numErrs:]...)
		return
	}
	// Only the package being admitted: an import is already on chain, and
	// this rule may not retroactively refuse it. Nor may it refuse source
	// the store is merely handing back (AlreadyOnChain), nor a stdlib,
	// which LoadStdlib type-checks without admitting anything. By type,
	// since IsStdlib(path) is also true of a filetest's `main`.
	if mpkg.Path == gimp.pkgPath && !gimp.onChain && !mpkg.Type.(MemPackageType).IsStdlib() {
		err := checkDeclNames(pkg, gofset, pgofs, gmgof, info, prep)
		if err == nil && memPackageReadsQualifiers(mpkg) {
			err = checkQualifierNames(gofset, pgofs, gmgof, prep)
			if err == nil {
				err = checkMutOnValues(gofset, pgofs, info, mpkg)
			}
		}
		if err != nil {
			gimp.Error(err)
			errs = multierr.Combine(gimp.errors[numErrs:]...)
			return
		}
	}
	if wtests != nil && !*wtests {
		errs = multierr.Combine(gimp.errors[numErrs:]...)
		if errs != nil {
			pkg = nil
		}
		return
	}

	// STEP 4: Type-check Gno0.9 AST in Go (w/ tests, but not xxx_tests).
	if len(pgofs) < len(gofs) {
		gimp.testing = true // use tgetter for stdlibs, default to getter.
		var info *types.Info
		if mpkg.Path == gimp.pkgPath {
			info = newRealmValueInfo()
		}
		pkg, _ = gimp.cfg.Check(mpkg.Path, gofset, gofs, info)
		if len(gimp.errors) == numErrs && mpkg.Path == gimp.pkgPath && !gimp.onChain {
			gimp.errors = append(gimp.errors, checkRealmValues(gofset, gofs, info, pkg, mpkg.Path)...)
			gimp.errors = append(gimp.errors, checkLitRealmResults(gofset, gofs, info, pkg)...)
		}
		// Fail early: there's no point checking the others.
		if len(gimp.errors) != numErrs {
			errs = multierr.Combine(gimp.errors[numErrs:]...)
			return
		}
	}
	if wtests != nil { // *wtests is true.
		errs = multierr.Combine(gimp.errors[numErrs:]...)
		if errs != nil {
			pkg = nil
		}
		return
	}

	// STEP 4: Type-check Gno0.9 AST in Go (xxx_test package).
	if strings.HasSuffix(mpkg.Name, "_test") {
		// e.g. When running a filetest // PKGPATH: xxx_test.
	} else if !strings.HasPrefix(mpkg.Path, "gnobuiltins/") {
		gmgof.Name = ast.NewIdent(mpkg.Name + "_test")
		defer func() { gmgof.Name = ast.NewIdent(mpkg.Name) }() // revert
	}
	_gofs2 := _gofs
	if !strings.HasPrefix(mpkg.Path, "gnobuiltins/") {
		_gofs2 = append(_gofs, gmgof)
	}
	gimp.testing = true // use tgetter for stdlibs, default to getter.
	if len(_gofs) > 0 {
		tinfo := newRealmValueInfo()
		tnumErrs := len(gimp.errors)
		tpkg, _ := gimp.cfg.Check(mpkg.Path+"_test", gofset, _gofs2, tinfo)
		if len(gimp.errors) == tnumErrs && mpkg.Path == gimp.pkgPath && !gimp.onChain {
			gimp.errors = append(gimp.errors, checkRealmValues(gofset, _gofs2, tinfo, tpkg, mpkg.Path+"_test")...)
			gimp.errors = append(gimp.errors, checkLitRealmResults(gofset, _gofs2, tinfo, tpkg)...)
		}
	} else {
		_, _ = gimp.cfg.Check(mpkg.Path+"_test", gofset, _gofs2, nil)
	}
	/* NOTE: Uncomment to fail earlier.
	if len(gimp.errors) != numErrs {
		errs = multierr.Combine(gimp.errors[numErrs:]...)
		return
	}
	*/

	// STEP 4: Type-check Gno0.9 AST in Go (_filetest.gno).
	for _, tgof := range tgofs {
		// Each filetest is its own package.
		tpname := tgof.Name.String()
		gmgof.Name = ast.NewIdent(tpname)
		tgofs2 := []*ast.File{gmgof, tgof}
		gimp.testing = true // use tgetter for stdlibs, default to tgetter.
		info := newRealmValueInfo()
		tnumErrs := len(gimp.errors)
		tpkg, _ := gimp.cfg.Check(mpkg.Path, gofset, tgofs2, info)
		if len(gimp.errors) == tnumErrs && !gimp.onChain { // a type error leaves info incomplete
			gimp.errors = append(gimp.errors, checkRealmValues(gofset, tgofs2, info, tpkg, filetestPkgPath(tgof, mpkg.Path))...)
			gimp.errors = append(gimp.errors, checkLitRealmResults(gofset, tgofs2, info, tpkg)...)
		}
		/* NOTE: Uncomment to fail earlier.
		if len(gimp.errors) != numErrs {
			errs = multierr.Combine(gimp.errors[numErrs:]...)
			return
		}
		*/
	}
	return pkg, multierr.Combine(gimp.errors[numErrs:]...)
}

// Ensure uniqueness of declarations,
// e.g. test/stdlibs overriding stdlibs.
func uniqueDecls(decls map[string]struct{}, gof *ast.File) {
	// Single pass, filtering in place: names are registered as they are
	// visited, so no auxiliary set of duplicates to remove afterwards.
	kept := gof.Decls[:0]
	for _, decl := range gof.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		// ignore methods, init and blank functions
		if ok &&
			fd.Recv == nil &&
			fd.Name.Name != "init" &&
			fd.Name.Name != "_" {
			// if declaration is duplicate, delete this one. doesn't
			// matter which one (whether Go native or gno) for
			// type-checking.
			if _, exists := decls[fd.Name.Name]; exists {
				continue
			}
			decls[fd.Name.Name] = struct{}{}
		}
		kept = append(kept, decl)
	}
	clear(gof.Decls[len(kept):]) // zero out the obsolete elements, for GC
	gof.Decls = kept
}

// memPackageReadsQualifiers reports that mpkg's files read `mut` and `scoped`
// as type qualifiers: a gno 0.10 package, or any package under -v3-check.
func memPackageReadsQualifiers(mpkg *std.MemPackage) bool {
	return EnableInterrealmV3Check || MemPackageIsInterrealmV3(mpkg)
}

// ========================================
// Go parse the Gno source in mpkg to Go's *token.FileSet and
// []ast.File with `go/parser`.
//
// Every returned file has its GoVersion cleared, so the ASTs do not carry the
// //go:build go1.N line the source may have declared.
//
// Results:
//   - gofs: all normal .gno files (and _test.gno files if wtests).
//   - _gofs: all xxx_test package _test.gno files if wtests.
//   - tgofs: all _testfile.gno test files.
func GoParseMemPackage(mpkg *std.MemPackage, fset *token.FileSet) (
	gofset *token.FileSet, allgofs, gofs, _gofs, tgofs []*ast.File, errs error,
) {
	if fset != nil {
		gofset = fset
	} else {
		gofset = token.NewFileSet()
	}

	// This map is used to allow for Go native overrides/redeclarations.
	decls := make(map[string]struct{}) // (func) decl name

	// Go parse and collect files from mpkg.
	for _, file := range mpkg.Files {
		// Ignore non-gno files.
		if !strings.HasSuffix(file.Name, ".gno") {
			continue
		}
		// Ignore _test/_filetest.gno files depending.
		switch mpkg.Type {
		case MPAnyAll:
			panic("undefined MPAnyAll")
		case MPUserAll, MPStdlibAll, MPFiletests:
			// parse all.
		case MPUserProd, MPStdlibProd:
			// ignore test files.
			if strings.HasSuffix(file.Name, "_test.gno") ||
				strings.HasSuffix(file.Name, "_filetest.gno") {
				continue
			}
		case MPUserTest, MPStdlibTest:
			// TODO: rename to MPIntegration?
			if strings.HasSuffix(file.Name, "_filetest.gno") {
				continue
			}
		case MPUserIntegration, MPStdlibIntegration:
			// parse all integration test files
		default:
			panic("should not happen")
		}

		// Go parse file.
		const parseOpts = parser.ParseComments |
			parser.DeclarationErrors |
			parser.SkipObjectResolution
		var src any = file.Body
		if memPackageReadsQualifiers(mpkg) ||
			(mpkg.Type == MPFiletests && HasInterrealmV3Directive(file.Body)) {
			src = gnoparser.StripTypeQualifiers([]byte(file.Body))
		}
		gof, err := parser.ParseFile(
			gofset, path.Join(mpkg.Path, file.Name),
			src,
			parseOpts)
		if err != nil {
			errs = multierr.Append(errs, err)
			continue
		}
		// Build constraints have no meaning in Gno. A //go:build go1.N line
		// otherwise sets this file's language version in go/types, overriding
		// the pinned Config.GoVersion, so the accept/reject verdict would
		// depend on the submitter's tag and on the toolchain each validator
		// binary was built with. Blank it so the pin is the sole authority.
		gof.GoVersion = ""
		// The *ast.File passed all filters.
		if strings.HasSuffix(file.Name, "_filetest.gno") ||
			mpkg.Type == MPFiletests {
			tgofs = append(tgofs, gof)
			allgofs = append(allgofs, gof)
		} else if strings.HasSuffix(file.Name, "_test.gno") &&
			strings.HasSuffix(gof.Name.String(), "_test") {
			switch mpkg.Type {
			case MPAnyAll:
				panic("undefined MPAnyAll")
			case MPUserProd, MPStdlibProd:
				panic("should not happen")
			case MPUserTest, MPStdlibTest:
				// Do not include xxx_test.
				// xxx_test imports normal and only
				// non-xxx_test *test.go files from xxx.
			case MPUserAll, MPStdlibAll, MPFiletests:
				_gofs = append(_gofs, gof)
				allgofs = append(allgofs, gof)
			default:
				panic("should not happen")
			}
		} else if strings.HasSuffix(file.Name, "_test.gno") {
			// !strings.HasSuffix(gof.Name.String(), "_test")
			// + non-xxx_test *_test.gno here for integration testing.
			gofs = append(gofs, gof)
			allgofs = append(allgofs, gof)
		} else { // prod files
			uniqueDecls(decls, gof)
			gofs = append(gofs, gof)
			allgofs = append(allgofs, gof)
		}
	}
	if errs != nil {
		return gofset, allgofs, gofs, _gofs, tgofs, errs
	}
	// END processing all files.
	// Sanity check before returning.
	if mpkg.Type.(MemPackageType).IsProd() && (len(_gofs) > 0 || len(tgofs) > 0) {
		panic("unexpected test files from GoParseMemPackage()")
	}
	if mpkg.Type.(MemPackageType).IsTest() && (len(_gofs) > 0 || len(tgofs) > 0) {
		// same as above, because the non-xxx_test *_test.gno files are
		// part of gofs, not _gofs; for testing purposes those test
		// files extend the original package when imported by xxx_test
		// *_test.gno files.
		panic("unexpected xxx_test and *_filetest.gno tests")
	}
	return
}

func filterTests(gofset *token.FileSet, gofs []*ast.File) []*ast.File {
	pgofs := make([]*ast.File, 0, len(gofs))
	for _, gof := range gofs {
		gofname := gofset.File(gof.Pos()).Name()
		if strings.HasSuffix(gofname, "_test.gno") {
			continue
		} else {
			pgofs = append(pgofs, gof)
		}
	}
	return pgofs
}

//----------------------------------------
// Errors

// ImportError is an interface type.
type ImportError interface {
	assertImportError()
	error
	GetLocation() string
	GetMsg() string
}

func (e ImportNotFoundError) assertImportError() {}
func (e ImportPrivateError) assertImportError()  {}
func (e ImportDraftError) assertImportError()    {}
func (e ImportCycleError) assertImportError()    {}

var (
	_ ImportError = ImportNotFoundError{}
	_ ImportError = ImportPrivateError{}
	_ ImportError = ImportDraftError{}
	_ ImportError = ImportCycleError{}
)

// ImportNotFoundError implements ImportError
type ImportNotFoundError struct {
	Location string
	PkgPath  string
}

func (e ImportNotFoundError) GetLocation() string { return e.Location }

func (e ImportNotFoundError) GetMsg() string { return fmt.Sprintf("unknown import path %q", e.PkgPath) }

func (e ImportNotFoundError) Error() string { return importErrorString(e) }

// ImportDraftError implements ImportError
type ImportDraftError struct {
	Location string
	PkgPath  string
}

func (e ImportDraftError) GetLocation() string { return e.Location }

func (e ImportDraftError) GetMsg() string {
	return fmt.Sprintf("import path %q is a draft package and can only be imported at genesis", e.PkgPath)
}

func (e ImportDraftError) Error() string { return importErrorString(e) }

// ImportPrivateError implements ImportError
type ImportPrivateError struct {
	Location string
	PkgPath  string
}

func (e ImportPrivateError) GetLocation() string { return e.Location }

func (e ImportPrivateError) GetMsg() string {
	return fmt.Sprintf("import path %q is private and cannot be imported", e.PkgPath)
}

func (e ImportPrivateError) Error() string { return importErrorString(e) }

// ImportCycleError implements ImportError
type ImportCycleError struct {
	Location string
	Cycle    []string
}

func (e ImportCycleError) GetLocation() string { return e.Location }

func (e ImportCycleError) GetMsg() string {
	return fmt.Sprintf("cyclic import detected: %s -> %s", strings.Join(e.Cycle, " -> "), e.Cycle[0])
}

func (e ImportCycleError) Error() string { return importErrorString(e) }

// helper
func importErrorString(err ImportError) string {
	loc := err.GetLocation()
	msg := err.GetMsg()
	if loc != "" {
		return loc + ": " + msg
	} else {
		return msg
	}
}

// filetestPkgPath is the realm a filetest runs as (its PKGPATH directive).
func filetestPkgPath(f *ast.File, def string) string {
	for _, cg := range f.Comments {
		for _, c := range cg.List {
			if rest, ok := strings.CutPrefix(c.Text, "// PKGPATH:"); ok {
				return strings.TrimSpace(rest)
			}
		}
	}
	return def
}

//----------------------------------------
// Reserved declaration names.
//
// A binding may not shadow a builtin, and `cur` may only name a crossing
// function's first parameter. The rule protects readers, not the VM: in
// contract code a reviewer reads `panic`, `cross`, `len` as VM semantics,
// and Go lets any of them be rebound.
//
// It lives HERE, in the deploy gate, and not in preprocess, because
// preprocess re-runs every stored package at node boot
// (PreprocessAllFilesAndSaveBlockNodes). A rejection added there refuses
// source the chain already accepted, so an upgraded node fails to start on
// a package it has been serving for months. The gate sees only source being
// admitted: not stdlibs, not imports, not a genesis replay.
//
// go/types' Defs is its own record of every defining identifier, so no
// binding form — parameter, result, receiver, range, type switch, for-init,
// local type, closure parameter — can be missed here or added later without
// being covered.

// checkDeclNames reports the first offending binding in files, skipping the
// synthetic .gnobuiltins file, which declares the builtins themselves.
func checkDeclNames(pkg *types.Package, fset *token.FileSet, files []*ast.File, builtins *ast.File, info *types.Info, prep *goPrep) error {
	// `realm` is an alias declared in the injected .gnobuiltins.gno;
	// types.Identical sees through it, so an alias of the alias counts too.
	var realmType types.Type
	if tn, _ := pkg.Scope().Lookup("realm").(*types.TypeName); tn != nil {
		realmType = tn.Type()
	}
	var skip *token.File
	if builtins != nil {
		skip = fset.File(builtins.Pos())
	}
	firstParam := firstParamIdents(files, builtins)
	type binding struct {
		pos  token.Pos
		name string
	}
	var bad []binding
	judge := func(pos token.Pos, name string) {
		if declNameRefused(Name(name)) {
			bad = append(bad, binding{pos, name})
		}
	}
	add := func(obj types.Object) {
		if obj == nil || fset.File(obj.Pos()) == skip || !shadowsAName(obj) {
			return
		}
		judge(obj.Pos(), obj.Name())
	}
	// The parameter stripped from main/init: same rule, read from the AST,
	// including names nested in its type (`_ func(len int)`).
	judgeField := func(field *ast.Field, first bool) {
		for i, id := range field.Names {
			if id.Name == "cur" && first && i == 0 && isRealmTypeExpr(fset, pkg, field.Type, realmType) {
				continue
			}
			judge(id.Pos(), id.Name)
		}
	}
	for _, f := range files {
		for _, field := range prep.stripped[f] {
			judgeField(field, true)
			ast.Inspect(field.Type, func(n ast.Node) bool {
				ft, ok := n.(*ast.FuncType)
				if !ok {
					return true
				}
				for _, fl := range []*ast.FieldList{ft.Params, ft.Results} {
					if fl == nil {
						continue
					}
					for j, nested := range fl.List {
						judgeField(nested, fl == ft.Params && j == 0)
					}
				}
				return true
			})
		}
	}
	for id, obj := range info.Defs {
		if _, ok := prep.synthetic[id]; ok {
			continue
		}
		// The one legal `cur`: a crossing function's first parameter. Both
		// halves are needed — position alone admits `func(x int, cur realm)`,
		// type alone admits `func(cur int)` — and the type is read from
		// go/types, so an alias for realm is held to the same rule.
		if id.Name == "cur" {
			if _, ok := firstParam[id]; ok && obj != nil && realmType != nil &&
				types.Identical(obj.Type(), realmType) {
				continue
			}
		}
		add(obj)
	}
	for node, obj := range info.Implicits {
		// The type-switch guard, and an import's implicit package name:
		// `import ".../cur"` binds `cur` in file scope exactly as an alias
		// would, so `cur.Previous()` would call whatever that package defines.
		switch node.(type) {
		case *ast.CaseClause, *ast.ImportSpec:
			add(obj)
		}
	}
	if err := checkCurRebind(fset, files, builtins, info, realmType); err != nil {
		return err
	}
	if len(bad) == 0 {
		return nil
	}
	// Both maps are maps; order the report so two nodes word it identically.
	slices.SortFunc(bad, func(a, b binding) int { return int(a.pos) - int(b.pos) })
	first := bad[0]
	if isContextualKeyword(Name(first.name)) {
		return fmt.Errorf("%s: %s", fset.Position(first.pos), curReservedMsg)
	}
	return fmt.Errorf("%s: builtin identifiers cannot be shadowed: %s", fset.Position(first.pos), first.name)
}

// checkQualifierNames treats `mut` and `scoped` as keywords: the scanner
// blanked every qualifier use, so an identifier still spelled so is a name
// (declared, imported or referenced), and the first one is refused.
func checkQualifierNames(fset *token.FileSet, files []*ast.File, builtins *ast.File, prep *goPrep) error {
	var bad *ast.Ident
	visit := func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && gnoparser.IsTypeQualifierWord(id.Name) && (bad == nil || id.Pos() < bad.Pos()) {
			bad = id
		}
		return true
	}
	for _, f := range files {
		if f == builtins {
			continue
		}
		ast.Inspect(f, visit)
		for _, field := range prep.stripped[f] { // main/init's parameter
			ast.Inspect(field, visit)
		}
	}
	if bad == nil {
		return nil
	}
	return fmt.Errorf("%s: `%s` %s", fset.Position(bad.Pos()), bad.Name, qualifierNameMsg)
}

const qualifierNameMsg = "is a gno 0.10 type qualifier: it cannot be used as a name"

// checkMutOnValues refuses `mut` before a name or selector that is a value
// (`x := mut h.B`): the same nodes go2gno turns into a *MutTypeExpr, which
// preprocess refuses too.
func checkMutOnValues(fset *token.FileSet, files []*ast.File, info *types.Info, mpkg *std.MemPackage) error {
	if info == nil {
		return nil
	}
	for _, f := range files {
		tf := fset.File(f.Pos())
		if tf == nil {
			continue
		}
		mf := mpkg.GetFile(path.Base(tf.Name()))
		if mf == nil {
			continue
		}
		_, quals := gnoparser.ScanTypeQualifiers([]byte(mf.Body))
		ifaceMethodNames := map[int]bool{}
		var badEmbed ast.Expr
		ast.Inspect(f, func(n ast.Node) bool {
			if badEmbed != nil {
				return false
			}
			it, ok := n.(*ast.InterfaceType)
			if !ok || it.Methods == nil {
				return true
			}
			for _, fd := range it.Methods.List {
				if len(fd.Names) == 1 {
					if _, isFunc := fd.Type.(*ast.FuncType); isFunc {
						ifaceMethodNames[tf.Offset(fd.Names[0].Pos())] = true
					}
				} else if len(fd.Names) == 0 && fd.Type != nil {
					for cur := fd.Type; cur != nil; {
						if quals[tf.Offset(cur.Pos())] == gnoparser.TypeQualMut {
							badEmbed = cur
							return false
						}
						if pe, ok := cur.(*ast.ParenExpr); ok {
							cur = pe.X
						} else {
							break
						}
					}
				}
			}
			return true
		})
		if badEmbed != nil {
			return fmt.Errorf("%s: embedded interface %s cannot be marked mut (mark mut on methods or on the interface value)",
				fset.Position(badEmbed.Pos()), types.ExprString(badEmbed))
		}
		var bad ast.Expr
		var stack []int
		suppress := -1 // a selector's own offset, as go2gno's suppressOffset
		ast.Inspect(f, func(n ast.Node) bool {
			if n == nil {
				suppress, stack = stack[len(stack)-1], stack[:len(stack)-1]
				return false
			}
			if bad != nil {
				return false
			}
			stack = append(stack, suppress)
			switch x := n.(type) {
			case *ast.Ident, *ast.SelectorExpr:
				if sx, ok := x.(*ast.SelectorExpr); ok && !gnoparser.QualBindsSelector(sx) {
					break // as go2gno: the qualifier belongs to the operand
				}
				off := tf.Offset(x.Pos())
				if off == suppress || quals[off] != gnoparser.TypeQualMut || ifaceMethodNames[off] {
					break
				}
				if tv, ok := info.Types[x.(ast.Expr)]; !ok || !tv.IsType() {
					bad = x.(ast.Expr)
					return false
				}
				suppress = off
			}
			return true
		})
		if bad != nil {
			return fmt.Errorf("%s: mut %s is not a type: mut qualifies a type, not a value",
				fset.Position(bad.Pos()), types.ExprString(bad))
		}
	}
	return nil
}

// isRealmTypeExpr resolves a type expression go/types did not see (a
// stripped main/init parameter) at package scope, so an alias of realm
// counts as it does for every other first parameter.
func isRealmTypeExpr(fset *token.FileSet, pkg *types.Package, expr ast.Expr, realmType types.Type) bool {
	if realmType == nil {
		return false
	}
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}}
	if err := types.CheckExpr(fset, pkg, expr.Pos(), expr, info); err != nil {
		return false
	}
	tv := info.Types[expr]
	return tv.IsType() && types.Identical(tv.Type, realmType)
}

func declNameRefused(n Name) bool {
	if n == "" || n == blankIdentifier || strings.HasPrefix(string(n), ".") {
		return false
	}
	return isUverseName(n) || isContextualKeyword(n)
}

// firstParamIdents collects the first parameter name of every function type,
// the only position where `cur` may be bound.
func firstParamIdents(files []*ast.File, builtins *ast.File) map[*ast.Ident]struct{} {
	out := map[*ast.Ident]struct{}{}
	for _, f := range files {
		if f == builtins {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			ft, ok := n.(*ast.FuncType)
			if !ok || ft.Params == nil || len(ft.Params.List) == 0 {
				return true
			}
			if p := ft.Params.List[0]; len(p.Names) > 0 {
				out[p.Names[0]] = struct{}{}
			}
			return true
		})
	}
	return out
}

// shadowsAName reports whether obj's name enters a scope where it can
// displace a builtin. A struct field, an embedded field, a method and a
// label each live in their own namespace — `type T struct{ bool bool }`
// and `func (T) len() int` shadow nothing, and Go accepts both.
func shadowsAName(obj types.Object) bool {
	switch obj := obj.(type) {
	case *types.Var:
		return !obj.IsField()
	case *types.Func:
		return obj.Signature().Recv() == nil
	case *types.Label:
		return false
	}
	return true
}

// checkCurRebind refuses `cur, x := ...`, where `cur` already names the
// crossing parameter. `:=` with at least one new variable ASSIGNS the
// existing `cur` rather than declaring it, so go/types records that ident in
// Uses, not Defs, and checkDeclNames never sees it. Rebinding the slot makes
// the frame describe a realm it is not executing as.
//
// Here and not in preprocess: preprocess re-runs every stored package at node
// boot, and master accepted this shape, so a rejection there stops an
// upgraded node from starting. doOpCall carries the runtime check that
// actually blocks a rebound cur from taking a caller's identity.
func checkCurRebind(fset *token.FileSet, files []*ast.File, builtins *ast.File, info *types.Info, realmType types.Type) error {
	if realmType == nil {
		return nil
	}
	var bad *ast.Ident
	for _, f := range files {
		if f == builtins {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			as, ok := n.(*ast.AssignStmt)
			if !ok || as.Tok != token.DEFINE {
				return true
			}
			for _, lh := range as.Lhs {
				id, ok := lh.(*ast.Ident)
				if !ok || id.Name != "cur" {
					continue
				}
				// Defs means a fresh declaration, which checkDeclNames
				// already refuses; Uses means this assigns the parameter.
				obj := info.Uses[id]
				if obj == nil || !types.Identical(obj.Type(), realmType) {
					continue
				}
				if bad == nil || id.Pos() < bad.Pos() {
					bad = id
				}
			}
			return true
		})
	}
	if bad == nil {
		return nil
	}
	return fmt.Errorf("%s: cannot reassign the crossing `cur` parameter: it names the realm this frame is executing as, and that binding is fixed for the life of the frame", fset.Position(bad.Pos()))
}
