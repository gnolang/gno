package test

import (
	"testing"

	gno "github.com/gnolang/gno/gnovm/pkg/gnolang"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRuntimePreprocessErrClassification(t *testing.T) {
	pn := gno.NewPackageNode("p", "gno.land/p/demo/p", &gno.FileSet{})

	// A Go runtime.Error (nil-deref inside Preprocess) wrapped as *PreprocessError keeps stack handling.
	var runtimePE *gno.PreprocessError
	func() {
		defer func() {
			if r := recover(); r != nil {
				runtimePE, _ = r.(*gno.PreprocessError)
			}
		}()
		fn := &gno.FileNode{
			FileName: "p.gno",
			Decls:    gno.Decls{&gno.ImportDecl{PkgPath: "gno.land/p/demo/x"}},
		}
		gno.Preprocess(nil, pn, fn)
	}()
	require.NotNil(t, runtimePE)
	assert.True(t, isRuntimePreprocessErr(runtimePE))

	// A normal diagnostic *PreprocessError (undefined symbol) omits Go panic stacks.
	pn2 := gno.NewPackageNode("p", "gno.land/p/demo/p", &gno.FileSet{})
	var diagPE *gno.PreprocessError
	func() {
		defer func() {
			if r := recover(); r != nil {
				diagPE, _ = r.(*gno.PreprocessError)
			}
		}()
		gno.Preprocess(nil, pn2, gno.Nx("undefinedIdent"))
	}()
	require.NotNil(t, diagPE)
	assert.False(t, isRuntimePreprocessErr(diagPE))
}
