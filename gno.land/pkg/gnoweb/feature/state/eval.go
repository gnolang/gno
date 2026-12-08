package state

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gnolang/gno/gno.land/pkg/sdk/vm/utils"
	gno "github.com/gnolang/gno/gnovm/pkg/gnolang"
	"github.com/gnolang/gno/tm2/pkg/amino"
)

// CutMarker ends a value cut short, with the bytes kept and the total.
const CutMarker = "… (truncated: first %d of %d bytes shown)"

// ErrTreeTooLarge is what EvalTree fails with past its maxBytes.
var ErrTreeTooLarge = errors.New("tree too large")

// EvalTree renders a vm/qeval_json answer as the explorer's tree in up to
// maxBytes of HTML, one row per result, named by its index or, if it is the
// only one, "result". Its stored values expand through pkgPath's ?state
// fragments. A string result is shown up to maxString bytes, not cut like a
// field. It fails on a result of a declared type with no V, such as a
// declared int, whose RefType does not say how to read its N.
func EvalTree(raw []byte, pkgPath string, maxString, maxBytes int) (html string, err error) {
	defer recoverToErr(nil, "render eval JSON", &err)

	var resp utils.EvalResponse
	if err := amino.UnmarshalJSON(raw, &resp); err != nil {
		return "", fmt.Errorf("decode eval JSON: %w", err)
	}

	nodes := make([]StateNode, len(resp.Results))
	for i, tv := range resp.Results {
		if rt, ok := tv.T.(gno.RefType); ok && tv.V == nil {
			return "", fmt.Errorf("result %d: no value to read for declared type %s", i, rt.ID)
		}
		name := strconv.Itoa(i)
		if len(resp.Results) == 1 {
			name = "result"
		}
		nodes[i] = decodeTypedValue(name, tv)
		if s, ok := tv.V.(gno.StringValue); ok {
			nodes[i].Value = quoteCut(string(s), maxString)
		}
	}

	w := &capWriter{room: maxBytes}
	if err := FragNodeTemplate.ExecuteTemplate(w, "state/nodes", map[string]any{
		"Nodes": nodes, "PkgPath": pkgPath, "Depth": 0, "Toplevel": false, "ViewMode": ViewModeTree,
	}); err != nil {
		return "", err
	}
	return w.b.String(), nil
}

// capWriter fails a write past its room, which stops a template early.
type capWriter struct {
	b    strings.Builder
	room int
}

func (w *capWriter) Write(p []byte) (int, error) {
	if len(p) > w.room {
		return 0, ErrTreeTooLarge
	}
	w.room -= len(p)
	return w.b.Write(p)
}

// quoteCut quotes s, cut to its first limit bytes with how much was cut.
func quoteCut(s string, limit int) string {
	if len(s) <= limit {
		return strconv.Quote(s)
	}
	n := limit
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return strconv.Quote(s[:n]) + fmt.Sprintf(CutMarker, n, len(s))
}
