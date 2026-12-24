package gnolang

import (
	"fmt"
	"io"
	"testing"

	"github.com/stretchr/testify/require"
)

// sourceCountingStore counts the function sources Stacktrace reads, one per
// call it lists.
type sourceCountingStore struct {
	Store
	reads int
}

func (s *sourceCountingStore) GetBlockNode(Location) BlockNode {
	s.reads++
	return &FuncDecl{}
}

// pushTraceFrames pushes calls named f0 (outermost) to f<calls-1>, each
// under a loop frame, then the call to panic() that a stacktrace omits.
func pushTraceFrames(m *Machine, calls int) {
	loop := &ForStmt{}
	for i := range calls {
		m.PushFrameBasic(loop)
		fv := &FuncValue{
			Name:    Name(fmt.Sprintf("f%d", i)),
			PkgPath: m.Package.PkgPath,
			Source:  RefNode{},
		}
		m.PushFrameCall(&CallExpr{}, fv, TypedValue{}, false)
	}
	m.PushFrameCall(&CallExpr{}, &FuncValue{Name: "panic", PkgPath: m.Package.PkgPath}, TypedValue{}, false)
}

func traceNames(s Stacktrace) []string {
	names := make([]string, len(s.Calls))
	for i, c := range s.Calls {
		names[i] = c.FuncName
	}
	return names
}

func newTraceMachine(t *testing.T) (*Machine, *sourceCountingStore) {
	t.Helper()
	m := NewMachineWithOptions(MachineOptions{PkgPath: "gno.land/r/test/trace", Output: io.Discard})
	t.Cleanup(m.Release)
	st := &sourceCountingStore{Store: m.Store}
	m.Store = st
	return m, st
}

// A recovered panic deep in a recursion must not build an entry for every
// call below it. These FuncValues keep unresolved sources, so each store read
// marks one visited call.
func TestStacktraceReadsOnlyListedCalls(t *testing.T) {
	m, st := newTraceMachine(t)
	const depth = 10_000
	pushTraceFrames(m, depth)
	// A call push may resolve its source; unresolve them so reads count
	// only what Stacktrace visits.
	for i := range m.Frames {
		if fv := m.Frames[i].Func; fv != nil {
			fv.Source = RefNode{}
		}
	}
	st.reads = 0

	s := m.Stacktrace()
	require.Len(t, s.Calls, maxStacktraceSize)
	require.Equal(t, depth-maxStacktraceSize, s.NumFramesElided)
	require.Equal(t, maxStacktraceSize, st.reads)
}

// The calls kept, innermost first, at the elision boundary and around it.
func TestStacktraceListedCalls(t *testing.T) {
	// names lists f<from> down to f<to+1>.
	names := func(from, to int) (out []string) {
		for i := from; i > to; i-- {
			out = append(out, fmt.Sprintf("f%d", i))
		}
		return out
	}
	const half = maxStacktraceSize / 2
	for _, tc := range []struct {
		calls, elided int
		want          []string
	}{
		{calls: 1, want: []string{"f0"}},
		{calls: maxStacktraceSize, want: names(maxStacktraceSize-1, -1)},
		{
			calls: maxStacktraceSize + 1, elided: 1,
			want: append(names(maxStacktraceSize, maxStacktraceSize-half), names(half-1, -1)...),
		},
	} {
		t.Run(fmt.Sprint(tc.calls), func(t *testing.T) {
			m, _ := newTraceMachine(t)
			pushTraceFrames(m, tc.calls)

			s := m.Stacktrace()
			require.Equal(t, tc.want, traceNames(s))
			require.Equal(t, tc.elided, s.NumFramesElided)
		})
	}
}
