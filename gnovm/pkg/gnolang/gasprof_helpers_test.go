package gnolang

import (
	"github.com/gnolang/gno/gnovm/pkg/gasprof"
	"github.com/gnolang/gno/tm2/pkg/store"
)

// enableGasProfiler (test helper) turns on source-level gas profiling with a fresh profiler:
// it installs a GasMeter decorator that attributes every charge (CPU, alloc,
// and — once a surface charges it — store gas) to the current gno call frame,
// and enables the frame-lifecycle cursor. Requires a GasMeter, and declines on a
// machine whose meter is already profiled. Returns the profiler actually driving
// this machine, or nil when none was installed.
// See gnovm/adr/pr5967_gas_profiler.md.
func (m *Machine) enableGasProfiler() *gasprof.Profiler {
	if m.GasMeter == nil {
		return nil
	}
	m.AttachGasProfiler(gasprof.New())
	return m.gasProfiler
}

// disableGasProfiler (test helper) restores the original meters and stops cursor tracking,
// leaving gas accounting identical to a never-profiled machine.
func (m *Machine) disableGasProfiler() {
	if m.gasProfiler == nil {
		return
	}
	m.gasProfiler = nil
	// Only unwind what this machine installed. A cursor-only machine (the
	// on-chain path) shares a meter wrapped upstream: unwrapping it here would
	// drop the rest of the tx from the profile, and restoring a nil
	// savedAllocMeter would stop alloc gas being charged altogether.
	if !m.gasMeterWrapped {
		return
	}
	m.gasMeterWrapped = false
	if w, ok := m.GasMeter.(interface{ Unwrap() store.GasMeter }); ok {
		m.GasMeter = w.Unwrap()
		if m.Alloc != nil {
			m.Alloc.SetGasMeter(m.savedAllocMeter)
			m.savedAllocMeter = nil
		}
	}
}
