package main

import (
	"testing"

	"github.com/gnolang/gno/contribs/gnodev/pkg/address"
	"github.com/gnolang/gno/contribs/gnodev/pkg/emitter"
	"github.com/gnolang/gno/gno.land/pkg/gnoland"
	"github.com/gnolang/gno/tm2/pkg/log"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A staging node's RPC is served to other users, so it must not expose the
// dev-only .app/profiletx gas profiler query; a local node does.
func TestSetupDevNodeConfigGasProfilerLocalOnly(t *testing.T) {
	t.Parallel()

	book := address.NewBook()
	book.Add(defaultDeployerAddress, "deployer")

	for _, tc := range []struct {
		name string
		cfg  AppConfig
		want bool
	}{
		{"local", defaultLocalAppConfig, true},
		{"staging", defaultStagingOptions, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cfg := tc.cfg
			nodeCfg, err := setupDevNodeConfig(&cfg, log.NewNoopLogger(), &emitter.NoopServer{}, gnoland.NewBalances(), nil, book)
			require.NoError(t, err)
			assert.Equal(t, tc.want, nodeCfg.EnableGasProfiler)
		})
	}
}
