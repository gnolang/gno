package doc

import (
	"fmt"
	"go/ast"
	"go/doc"
	"go/format"
	"go/printer"
	"go/token"
	"strings"

	gnoparser "github.com/gnolang/gno/gnovm/pkg/parser"
	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/std"
)

// JSONDocumentation holds package documentation suitable for transmitting
// as JSON with printable string fields
type JSONDocumentation struct {
	PackagePath string   `json:"package_path"`
	PackageLine string   `json:"package_line"`      // package io // import "io"
	PackageDoc  string   `json:"package_doc"`       // markdown of top-level package documentation
	Imports     []string `json:"imports,omitempty"` // sorted, deduplicated non-test import paths
	Bugs        []string `json:"bugs"`              // From comments with "BUG(who): Details"

	// These match each of the sections in a pkg.go.dev package documentation
	Values []*JSONValueDecl `json:"values"` // constants and variables declared
	Funcs  []*JSONFunc      `json:"funcs"`  // Funcs and methods
	Types  []*JSONType      `json:"types"`
}

type JSONValueDecl struct {
	Signature string       `json:"signature"`
	Const     bool         `json:"const"`
	Values    []*JSONValue `json:"values"`
	Doc       string       `json:"doc"` // markdown
	File      string       `json:"file,omitempty"`
	Line      int          `json:"line,omitempty"`
}

type JSONValue struct {
	Name string `json:"name"`
	Doc  string `json:"doc"`
	Type string `json:"type"` // often empty
}

type JSONField struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Doc  string `json:"doc"` // markdown
}

type JSONFunc struct {
	Type      string       `json:"type"` // if this is a method
	Name      string       `json:"name"`
	Crossing  bool         `json:"crossing"` // true if the first param is "cur realm"
	Signature string       `json:"signature"`
	Doc       string       `json:"doc"` // markdown
	Params    []*JSONField `json:"params"`
	Results   []*JSONField `json:"results"`
	File      string       `json:"file,omitempty"`
	Line      int          `json:"line,omitempty"`
}

const (
	structKind    = "struct"
	interfaceKind = "interface"
	arrayKind     = "array"
	sliceKind     = "slice"
	mapKind       = "map"
	chanKind      = "chan"
	funcKind      = "func"
	pointerKind   = "pointer"
	identKind     = "ident"
)

type JSONInterfaceElement struct {
	Method *JSONFunc `json:"method,omitempty"` // Normal interface method
	Type   string    `json:"type,omitempty"`   // Embedded type
}

type JSONType struct {
	Name  string `json:"name"`  // "MyType"
	Type  string `json:"type"`  // "struct { ... }"
	Doc   string `json:"doc"`   // godoc documentation...
	Alias bool   `json:"alias"` // if an alias like `type A = B`
	Kind  string `json:"kind"`  // struct | interface | array | slice | map | channel | func | pointer | ident
	// TODO: Use omitzero when upgraded to Go 1.24
	InterElems []*JSONInterfaceElement `json:"inter_elems,omitempty"` // interface methods or embedded types (Kind == "interface") (struct methods are in JSONDocumentation.Funcs)
	Fields     []*JSONField            `json:"fields,omitempty"`      // struct fields (Kind == "struct")
	File       string                  `json:"file,omitempty"`
	Line       int                     `json:"line,omitempty"`
}

// NewDocumentableFromMemPkg gets the pkgData from mpkg and returns a Documentable
func NewDocumentableFromMemPkg(mpkg *std.MemPackage, unexported bool, symbol, accessible string) (*Documentable, error) {
	pd, err := newPkgDataFromMemPkg(mpkg, unexported)
	if err != nil {
		return nil, err
	}

	doc := &Documentable{
		bfsDir:     pd.dir,
		pkgData:    pd,
		symbol:     symbol,
		accessible: accessible,
	}
	return doc, nil
}

// WriteJSONDocumentation returns a JSONDocumentation for the package
// A useful opt is Source=true. opt may be nil
func (d *Documentable) WriteJSONDocumentation(opt *WriteDocumentationOptions) (*JSONDocumentation, error) {
	if opt == nil {
		opt = &WriteDocumentationOptions{}
	}
	astpkg, pkg, err := d.pkgData.docPackage()
	if err != nil {
		return nil, err
	}
	// After go/doc has sorted methods by receiver, wrap qualifiers for printing.
	defer gnoparser.WrapTypeQualifiers(astpkg, d.pkgData.quals)()
	file := ast.MergePackageFiles(astpkg, 0) //nolint:staticcheck // deprecated in Go 1.25, but no direct replacement available

	jsonDoc := &JSONDocumentation{
		PackagePath: d.pkgData.dir.dir,
		PackageLine: fmt.Sprintf("package %s // import %q", pkg.Name, pkg.ImportPath),
		PackageDoc:  string(pkg.Markdown(pkg.Doc)),
		Imports:     d.pkgData.imports(),
		Values:      []*JSONValueDecl{},
		Funcs:       []*JSONFunc{},
		Types:       []*JSONType{},
	}

	if pkg.Notes["BUG"] != nil {
		for _, note := range pkg.Notes["BUG"] {
			jsonDoc.Bugs = append(jsonDoc.Bugs, note.Body)
		}
	}

	for _, value := range pkg.Consts {
		vfile, vline := d.pkgData.extractPosition(value.Decl)
		jsonDoc.Values = append(jsonDoc.Values, &JSONValueDecl{
			Signature: mustFormatNode(d.pkgData.fset, value.Decl, opt.Source, file),
			Const:     true,
			Values:    d.extractValueSpecs(pkg, value.Decl.Specs),
			Doc:       string(pkg.Markdown(value.Doc)),
			File:      vfile,
			Line:      vline,
		})
	}

	for _, value := range pkg.Vars {
		vfile, vline := d.pkgData.extractPosition(value.Decl)
		jsonDoc.Values = append(jsonDoc.Values, &JSONValueDecl{
			Signature: mustFormatNode(d.pkgData.fset, value.Decl, opt.Source, file),
			Const:     false,
			Values:    d.extractValueSpecs(pkg, value.Decl.Specs),
			Doc:       string(pkg.Markdown(value.Doc)),
			File:      vfile,
			Line:      vline,
		})
	}

	for _, fun := range pkg.Funcs {
		params := d.extractJSONFields(fun.Decl.Type.Params)
		ffile, fline := d.pkgData.extractPosition(fun.Decl)
		jsonDoc.Funcs = append(jsonDoc.Funcs, &JSONFunc{
			Name:      fun.Name,
			Crossing:  isCrossing(params),
			Signature: mustFormatNode(d.pkgData.fset, fun.Decl, opt.Source, file),
			Doc:       string(pkg.Markdown(fun.Doc)),
			Params:    params,
			Results:   d.extractJSONFields(fun.Decl.Type.Results),
			File:      ffile,
			Line:      fline,
		})
	}

	for _, typ := range pkg.Types {
		typeSpec := getTypeSpec(typ)
		if typeSpec == nil || typeSpec.Type == nil {
			// We don't expect this
			continue
		}
		typeExpr := deparenthesize(typeSpec.Type)
		kindExpr, _ := gnoparser.UnwrapFmtQualExpr(typeExpr)

		kind := ""
		var interElems []*JSONInterfaceElement
		var fields []*JSONField

		switch t := kindExpr.(type) {
		case *ast.StructType:
			kind = structKind
			// TODO: Anonymous fields.
			fields = d.extractJSONFields(t.Fields)
		case *ast.InterfaceType:
			kind = interfaceKind
			for _, iMethod := range t.Methods.List {
				if len(iMethod.Names) == 0 {
					// Embedded type
					interElems = append(interElems, &JSONInterfaceElement{
						Type: mustFormatNode(d.pkgData.fset, iMethod.Type, false, nil),
					})
					continue
				}

				// Method
				fun, ok := iMethod.Type.(*ast.FuncType)
				if !ok {
					// We don't expect this
					continue
				}
				// This is an interface, so we should expect only one name
				if len(iMethod.Names) != 1 {
					continue
				}
				name, isMut := gnoparser.UnwrapFmtMutMethodName(iMethod.Names[0].Name)
				sigName := name
				if isMut {
					sigName = "mut " + name
				}

				docBuf := new(strings.Builder)
				if iMethod.Doc != nil {
					for _, comment := range iMethod.Doc.List {
						docBuf.WriteString(comment.Text)
						docBuf.WriteString("\n")
					}
				}
				if iMethod.Comment != nil {
					for _, comment := range iMethod.Comment.List {
						docBuf.WriteString(comment.Text)
						docBuf.WriteString("\n")
					}
				}

				interElems = append(interElems, &JSONInterfaceElement{
					Method: &JSONFunc{
						Type:      typ.Name,
						Name:      name,
						Signature: sigName + strings.TrimPrefix(mustFormatNode(d.pkgData.fset, fun, false, file), "func"),
						Doc:       string(pkg.Markdown(docBuf.String())),
						Params:    d.extractJSONFields(fun.Params),
						Results:   d.extractJSONFields(fun.Results),
					},
				})
			}
		case *ast.ArrayType:
			if t.Len == nil {
				kind = sliceKind
			} else {
				kind = arrayKind
			}
		case *ast.MapType:
			kind = mapKind
		case *ast.ChanType:
			kind = chanKind
		case *ast.FuncType:
			kind = funcKind
		case *ast.StarExpr:
			kind = pointerKind
		default:
			// Default to ident
			kind = identKind
		}

		tfile, tline := d.pkgData.extractPosition(typeSpec)
		jsonDoc.Types = append(jsonDoc.Types, &JSONType{
			Name:       typ.Name,
			Type:       mustFormatNode(d.pkgData.fset, typeExpr, false, file),
			Doc:        string(pkg.Markdown(typ.Doc)),
			Alias:      typeSpec.Assign != 0,
			Kind:       kind,
			InterElems: interElems,
			Fields:     fields,
			File:       tfile,
			Line:       tline,
		})

		// values of this type
		for _, c := range typ.Consts {
			vfile, vline := d.pkgData.extractPosition(c.Decl)
			jsonDoc.Values = append(jsonDoc.Values, &JSONValueDecl{
				Signature: mustFormatNode(d.pkgData.fset, c.Decl, opt.Source, file),
				Const:     true,
				Values:    d.extractValueSpecs(pkg, c.Decl.Specs),
				Doc:       string(pkg.Markdown(c.Doc)),
				File:      vfile,
				Line:      vline,
			})
		}
		for _, v := range typ.Vars {
			vfile, vline := d.pkgData.extractPosition(v.Decl)
			jsonDoc.Values = append(jsonDoc.Values, &JSONValueDecl{
				Signature: mustFormatNode(d.pkgData.fset, v.Decl, opt.Source, file),
				Const:     false,
				Values:    d.extractValueSpecs(pkg, v.Decl.Specs),
				Doc:       string(pkg.Markdown(v.Doc)),
				File:      vfile,
				Line:      vline,
			})
		}

		// constructors for this type
		for _, fun := range typ.Funcs {
			params := d.extractJSONFields(fun.Decl.Type.Params)
			ffile, fline := d.pkgData.extractPosition(fun.Decl)
			jsonDoc.Funcs = append(jsonDoc.Funcs, &JSONFunc{
				Name:      fun.Name,
				Crossing:  isCrossing(params),
				Signature: mustFormatNode(d.pkgData.fset, fun.Decl, opt.Source, file),
				Doc:       string(pkg.Markdown(fun.Doc)),
				Params:    params,
				Results:   d.extractJSONFields(fun.Decl.Type.Results),
				File:      ffile,
				Line:      fline,
			})
		}

		for _, meth := range typ.Methods {
			params := d.extractJSONFields(meth.Decl.Type.Params)
			mfile, mline := d.pkgData.extractPosition(meth.Decl)
			jsonDoc.Funcs = append(jsonDoc.Funcs, &JSONFunc{
				Type:      typ.Name,
				Name:      meth.Name,
				Crossing:  isCrossing(params),
				Signature: mustFormatNode(d.pkgData.fset, meth.Decl, opt.Source, file),
				Doc:       string(pkg.Markdown(meth.Doc)),
				Params:    params,
				Results:   d.extractJSONFields(meth.Decl.Type.Results),
				File:      mfile,
				Line:      mline,
			})
		}
	}

	return jsonDoc, nil
}

func (d *Documentable) extractJSONFields(fieldList *ast.FieldList) []*JSONField {
	results := []*JSONField{}
	if fieldList != nil {
		for _, field := range fieldList.List {
			commentBuf := new(strings.Builder)
			if field.Doc != nil {
				for _, comment := range field.Doc.List {
					commentBuf.WriteString(comment.Text)
					commentBuf.WriteString("\n")
				}
			}
			if field.Comment != nil {
				for _, comment := range field.Comment.List {
					commentBuf.WriteString(comment.Text)
					commentBuf.WriteString("\n")
				}
			}

			// Formatted once per field and shared by its names: the type can be
			// as long as the source, and so can the list of names.
			typ := mustFormatNode(d.pkgData.fset, field.Type, false, nil)
			doc := commentBuf.String()
			if len(field.Names) == 0 {
				// if there are no names, then the field is unnamed, but still has a type
				results = append(results, &JSONField{Name: "", Type: typ, Doc: doc})
			} else {
				// fields can be of the format: (a, b int, c string)
				// so we need to iterate over the names
				for _, name := range field.Names {
					results = append(results, &JSONField{Name: name.Name, Type: typ, Doc: doc})
				}
			}
		}
	}
	return results
}

func (d *Documentable) extractValueSpecs(pkg *doc.Package, specs []ast.Spec) []*JSONValue {
	values := []*JSONValue{}

	for _, value := range specs {
		constSpec := value.(*ast.ValueSpec)

		typeString := ""
		if constSpec.Type != nil {
			typeString = mustFormatNode(d.pkgData.fset, constSpec.Type, false, nil)
		}

		commentBuf := new(strings.Builder)
		if constSpec.Comment != nil {
			for _, comment := range constSpec.Comment.List {
				commentBuf.WriteString(comment.Text)
			}
		}

		// Rendered once and shared by the spec's names, as in extractJSONFields.
		doc := string(pkg.Markdown(commentBuf.String()))
		// Const declaration can be of the form: const a, b, c = 1, 2, 3
		// so we need to iterate over the names
		for _, name := range constSpec.Names {
			values = append(values, &JSONValue{Name: name.Name, Type: typeString, Doc: doc})
		}
	}
	return values
}

// mustFormatNode calls format.Node and returns the result as a string.
// Panic on error, which shouldn't happen since the node is a valid AST from pkgData.parseFile.
// If source is true and the optional ast.File is given, then use it to get internal comments.
func mustFormatNode(fset *token.FileSet, node any, source bool, file *ast.File) string {
	if !source {
		// Omit the Doc and Body so that it's not in the signature
		switch n := node.(type) {
		case *ast.FuncDecl:
			node = &ast.FuncDecl{
				Recv: n.Recv,
				Name: n.Name,
				Type: n.Type,
			}
		case *ast.GenDecl:
			node = &ast.GenDecl{
				TokPos: n.TokPos,
				Tok:    n.Tok,
				Lparen: n.Lparen,
				Specs:  n.Specs,
				Rparen: n.Rparen,
			}
		}
	}

	if file != nil && source {
		// Need an extra little dance to get internal comments to appear.
		node = &printer.CommentedNode{
			Node:     node,
			Comments: file.Comments,
		}
	}

	buf := new(strings.Builder)
	if err := format.Node(buf, fset, node); err != nil {
		panic("Error in format.Node: " + err.Error())
	}
	return string(gnoparser.UnmaskTypeQualifiersFromFmt([]byte(buf.String())))
}

// isCrossing returns true if the first param has type "realm"
func isCrossing(params []*JSONField) bool {
	if len(params) < 1 {
		return false
	}

	return params[0].Type == "realm"
}

// Search typ for the ast.TypeSpec with the same name and return it, or nil if not found
func getTypeSpec(typ *doc.Type) *ast.TypeSpec {
	for _, spec := range typ.Decl.Specs {
		tSpec := spec.(*ast.TypeSpec) // Must succeed
		if typ.Name == tSpec.Name.Name {
			return tSpec
		}
	}

	return nil
}

// Return the expression inside the parentheses, if any
func deparenthesize(expr ast.Expr) ast.Expr {
	x := expr
	for {
		if t, ok := x.(*ast.ParenExpr); ok {
			x = t.X
		} else {
			break
		}
	}
	return x
}

func (jsonDoc *JSONDocumentation) JSON() string {
	bz := amino.MustMarshalJSON(jsonDoc)
	return string(bz)
}
