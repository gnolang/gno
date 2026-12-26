package integration

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/rogpeppe/go-internal/testscript"
	"github.com/stretchr/testify/require"

	gno_integration "github.com/gnolang/gno/gnovm/pkg/integration"
)

// scriptT records the outcome of a script instead of failing the test.
type scriptT struct {
	t      *testing.T
	failed bool
}

func (s *scriptT) Skip(args ...any)  { s.t.Log(args...); runtime.Goexit() }
func (s *scriptT) Fatal(args ...any) { s.t.Log(args...); s.FailNow() }
func (s *scriptT) Parallel()         {}
func (s *scriptT) Log(args ...any)   { s.t.Log(args...) }
func (s *scriptT) FailNow()          { s.failed = true; runtime.Goexit() }
func (s *scriptT) Verbose() bool     { return true }

func (s *scriptT) Run(_ string, f func(testscript.T)) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		f(s)
	}()
	<-done
}

func TestNegatedGnokey(t *testing.T) {
	for _, tc := range []struct {
		name, script string
		fails        bool
	}{
		{"success", "gnokey list\n", false},
		{"failure", "gnokey nosuchcommand\n", true},
		{"negated failure", "! gnokey nosuchcommand\n", false},
		{"negated success", "! gnokey list\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "script.txtar"), []byte(tc.script), 0o644))
			p := gno_integration.NewTestingParams(t, dir)
			require.NoError(t, SetupGnolandTestscript(t, &p))

			st := &scriptT{t: t}
			testscript.RunT(st, p)
			require.Equal(t, tc.fails, st.failed)
		})
	}
}
