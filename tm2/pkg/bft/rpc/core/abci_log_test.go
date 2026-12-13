package core

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	abci "github.com/gnolang/gno/tm2/pkg/bft/abci/types"
	"github.com/gnolang/gno/tm2/pkg/bft/appconn"
	cfg "github.com/gnolang/gno/tm2/pkg/bft/rpc/config"
	rpctypes "github.com/gnolang/gno/tm2/pkg/bft/rpc/lib/types"
	"github.com/gnolang/gno/tm2/pkg/crypto/merkle"
	"github.com/gnolang/gno/tm2/pkg/internal/logtest"
)

// fixedQueryConn answers every query with res.
type fixedQueryConn struct {
	appconn.Query // only QuerySync is called
	res           abci.ResponseQuery
}

func (c fixedQueryConn) QuerySync(abci.RequestQuery) (abci.ResponseQuery, error) {
	return c.res, nil
}

// TestABCIQueryBoundsLog sends 1 MiB of path and data and answers with 1 MiB
// in every response field, through the loggers gnoland builds at debug level,
// JSON and console, and holds the ABCIQuery line to 1 KiB.
func TestABCIQueryBoundsLog(t *testing.T) {
	t.Parallel()

	const mib = 1 << 20
	cut := func(c string) string { return strings.Repeat(c, 128) + "...(1048576 bytes)" }
	for name, tc := range map[string]struct {
		path, data, log, err string
		want                 map[string]any
	}{
		"printable": {
			path: strings.Repeat("a", mib), data: strings.Repeat("d", mib),
			log: strings.Repeat("b", mib), err: strings.Repeat("e", mib),
			want: map[string]any{"path": cut("a"), "data": cut("d"), "log": cut("b"), "error": cut("e")},
		},
		"bytes a log handler escapes": {
			path: strings.Repeat("\x01", mib), data: strings.Repeat("\xff", mib),
			log: strings.Repeat("\x01", mib), err: strings.Repeat("\xff", mib),
			want: map[string]any{"path": cut("?"), "data": cut("?"), "log": cut("?"), "error": cut("?")},
		},
		"quotes": {
			path: strings.Repeat(`"`, mib), data: strings.Repeat(`\`, mib),
			log: strings.Repeat(`"`, mib), err: strings.Repeat(`\`, mib),
			want: map[string]any{"path": cut("?"), "data": cut("?"), "log": cut("?"), "error": cut("?")},
		},
		"short, served": {
			path: "vm/qrender", data: "gno.land/r/demo/boards:1",
			want: map[string]any{"path": "vm/qrender", "data": "gno.land/r/demo/boards:1", "log": "", "error": nil},
		},
	} {
		res := abci.ResponseQuery{
			ResponseBase: abci.ResponseBase{
				Data:   make([]byte, mib+1),
				Events: []abci.Event{abci.EventString(strings.Repeat("v", mib))},
				Log:    tc.log,
				Info:   strings.Repeat("i", mib),
			},
			Key:    make([]byte, mib),
			Value:  make([]byte, mib),
			Proof:  &merkle.Proof{Ops: []merkle.ProofOp{{Type: "t", Key: make([]byte, mib), Data: make([]byte, mib)}}},
			Height: 6,
		}
		if tc.err != "" {
			res.Error = abci.StringError(tc.err)
		}
		for format, logger := range map[string]func(io.Writer) *slog.Logger{
			"json": logtest.ZapJSON, "console": logtest.ZapConsole,
		} {
			t.Run(name+"/"+format, func(t *testing.T) {
				t.Parallel()

				var buf bytes.Buffer
				env := &Environment{
					ProxyAppQuery: fixedQueryConn{res: res},
					Logger:        logger(&buf),
					Config:        *cfg.DefaultRPCConfig(),
				}
				_, err := env.ABCIQuery(&rpctypes.Context{}, tc.path, []byte(tc.data), 7, false)
				require.NoError(t, err)

				line := strings.TrimSuffix(buf.String(), "\n")
				require.NotContains(t, line, "\n", "one line")
				assert.LessOrEqual(t, len(line), 1024, "ABCIQuery line")
				if format != "json" {
					return
				}

				var fields map[string]any
				require.NoError(t, json.Unmarshal([]byte(line), &fields))
				for k, v := range tc.want {
					assert.Equal(t, v, fields[k], k)
				}
				assert.EqualValues(t, 7, fields["height"])
				assert.EqualValues(t, 6, fields["response_height"], "the height the app answered at")
				assert.EqualValues(t, mib+1, fields["response_data_bytes"])
				assert.EqualValues(t, mib, fields["value_bytes"])
			})
		}
	}
}

// TestABCIQueryDebugOffSkipsClips queries through a logger at info level, where
// the ABCIQuery line is dropped. A clip allocates more for a long path or data
// than for a short one, so the query costs as many allocations at 1 MiB as at
// one byte only while the line skips its clips.
func TestABCIQueryDebugOffSkipsClips(t *testing.T) {
	// Not parallel: AllocsPerRun counts every goroutine's allocations.
	env := &Environment{
		ProxyAppQuery: fixedQueryConn{},
		Logger:        slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelInfo})),
		Config:        *cfg.DefaultRPCConfig(),
	}
	allocs := func(size int) float64 {
		path, data := strings.Repeat("p", size), []byte(strings.Repeat("d", size))
		return testing.AllocsPerRun(10, func() {
			_, err := env.ABCIQuery(&rpctypes.Context{}, path, data, 7, false)
			require.NoError(t, err)
		})
	}
	assert.Equal(t, allocs(1), allocs(1<<20))
}
