package test

import (
	"errors"
	"runtime"

	gno "github.com/gnolang/gno/gnovm/pkg/gnolang"
)

// isRuntimePreprocessErr reports whether pe wraps a Go runtime.Error
// (such as a nil-pointer dereference inside Preprocess).
func isRuntimePreprocessErr(pe *gno.PreprocessError) bool {
	if pe == nil {
		return false
	}
	var re runtime.Error
	return errors.As(pe, &re)
}
