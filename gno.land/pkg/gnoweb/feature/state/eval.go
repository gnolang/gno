package state

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/gnolang/gno/gno.land/pkg/sdk/vm/utils"
	gno "github.com/gnolang/gno/gnovm/pkg/gnolang"
	"github.com/gnolang/gno/tm2/pkg/amino"
)

// CutMarker ends a value cut short, with the bytes kept and the total.
const CutMarker = "… (truncated: first %d of %d bytes shown)"

// errTreeTooLarge is what EvalTree fails with past its maxBytes.
var errTreeTooLarge = errors.New("tree too large")

// EvalTree renders a vm/qeval_json answer as the explorer's tree in up to
// maxBytes of HTML, one row per result, named by its index or, if it is the
// only one, "result". Its stored values expand through pkgPath's ?state
// fragments. Each string in it is shown up to maxString bytes, not cut like a
// field. It fails on a result of a declared type with no V, such as a
// declared int, whose RefType does not say how to read its N, and on a
// nonzero such value inside a result.
func EvalTree(raw []byte, pkgPath string, maxString, maxBytes int) (html string, err error) {
	defer recoverToErr(nil, "render eval JSON", &err)

	var resp utils.EvalResponse
	if err := amino.UnmarshalJSON(raw, &resp); err != nil {
		return "", fmt.Errorf("decode eval JSON: %w", err)
	}

	if len(resp.Results) == 0 {
		return "", nil
	}

	d := decoder{strLimit: maxString}
	nodes := make([]StateNode, len(resp.Results))
	for i, tv := range resp.Results {
		if rt, ok := tv.T.(gno.RefType); ok && tv.V == nil {
			return "", fmt.Errorf("result %d: no value to read for declared type %s", i, rt.ID)
		}
		name := strconv.Itoa(i)
		if len(resp.Results) == 1 {
			name = "result"
		}
		nodes[i] = d.decodeTypedValue(name, tv)
		if n := findUnreadable(nodes[i : i+1]); n != nil {
			return "", fmt.Errorf("result %d: no value to read for declared type %s", i, n.Type)
		}
	}
	// The node sends a last result's Error() as @error.
	if resp.Error != nil {
		nodes[len(nodes)-1].Preview = strconv.Quote(*resp.Error)
	}

	w := &capWriter{room: maxBytes}
	if err := FragNodeTemplate.ExecuteTemplate(w, "state/nodes", map[string]any{
		"Nodes": nodes, "PkgPath": pkgPath, "Depth": 0, "Toplevel": false, "ViewMode": ViewModeTree,
	}); err != nil {
		return "", err
	}
	return w.b.String(), nil
}

// findUnreadable is the first node in nodes, at any depth, marked
// unreadable, or nil.
func findUnreadable(nodes []StateNode) *StateNode {
	for i := range nodes {
		if nodes[i].unreadable {
			return &nodes[i]
		}
		if n := findUnreadable(nodes[i].Children); n != nil {
			return n
		}
	}
	return nil
}

// capWriter fails a write past its room, which stops a template early.
type capWriter struct {
	b    strings.Builder
	room int
}

func (w *capWriter) Write(p []byte) (int, error) {
	if len(p) > w.room {
		return 0, errTreeTooLarge
	}
	w.room -= len(p)
	return w.b.Write(p)
}
