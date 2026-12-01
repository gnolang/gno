package gnolang

import (
	"github.com/gnolang/gno/gnovm/pkg/gasprof"
	"github.com/gnolang/gno/tm2/pkg/store"
)

// enableGasProfiler profiles this machine with a fresh profiler, or returns
// nil when it has no meter.
func (m *Machine) enableGasProfiler() *gasprof.Profiler {
	if m.GasMeter == nil {
		return nil
	}
	m.AttachGasProfiler(gasprof.New())
	return m.gasProfiler
}

// disableGasProfiler restores the meters enableGasProfiler wrapped.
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
