package rpcserver

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	types "github.com/gnolang/gno/tm2/pkg/bft/rpc/lib/types"
	"github.com/gnolang/gno/tm2/pkg/internal/logtest"
)

// TestServedResponseBoundsLog sends requests near the server's default 1 MiB
// header limit to a server holding one URI route, through the loggers gnoland
// builds at debug level, JSON and console, and slog's text handler, and holds
// the request's every line to 1 KiB.
func TestServedResponseBoundsLog(t *testing.T) {
	t.Parallel()

	const n = 1_000_000
	cut := func(c string, size int) string { return strings.Repeat(c, 128) + fmt.Sprintf("...(%d bytes)", size) }
	type line = map[string]any
	for name, tc := range map[string]struct {
		method, target string
		want           map[string]line // by message
	}{
		"long path": {
			method: "GET", target: "/" + strings.Repeat("a", n),
			want: map[string]line{
				"Served RPC HTTP response": {"method": "GET", "path": "/" + strings.Repeat("a", 127) + "...(1000001 bytes)", "query": ""},
			},
		},
		"long query": {
			method: "GET", target: "/route?" + strings.Repeat("a", n),
			want: map[string]line{
				"Served RPC HTTP response": {"method": "GET", "path": "/route", "query": cut("a", n)},
				"HTTP HANDLER":             {"method": "GET", "path": "/route"},
			},
		},
		"long method": {
			method: strings.Repeat("A", n), target: "/route",
			want: map[string]line{
				"Served RPC HTTP response": {"method": cut("A", n), "path": "/route", "query": ""},
				"HTTP HANDLER":             {"method": cut("A", n), "path": "/route"},
			},
		},
		"path bytes a log handler escapes": {
			method: "GET", target: "/" + strings.Repeat("%01", n/3),
			want: map[string]line{
				"Served RPC HTTP response": {"path": "/" + strings.Repeat("?", 127) + "...(333334 bytes)"},
			},
		},
		"path quotes": {
			method: "GET", target: "/" + strings.Repeat("%22", n/3),
			want: map[string]line{
				"Served RPC HTTP response": {"path": "/" + strings.Repeat("?", 127) + "...(333334 bytes)"},
			},
		},
	} {
		for format, logger := range map[string]func(io.Writer) *slog.Logger{
			"json":    logtest.ZapJSON,
			"console": logtest.ZapConsole,
			"text": func(w io.Writer) *slog.Logger {
				return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelDebug}))
			},
		} {
			t.Run(name+"/"+format, func(t *testing.T) {
				t.Parallel()

				var buf lockedBuffer
				log := logger(&buf)
				mux := http.NewServeMux()
				RegisterRPCFuncs(mux, map[string]*RPCFunc{
					"route": NewRPCFunc(func(*types.Context) (string, error) { return "ok", nil }, ""),
				}, log, 0)
				l, err := Listen("tcp://127.0.0.1:0", DefaultConfig())
				require.NoError(t, err)
				t.Cleanup(func() { l.Close() })
				go StartHTTPServer(l, mux, log, DefaultConfig())

				conn, err := net.Dial("tcp", l.Addr().String())
				require.NoError(t, err)
				defer conn.Close()
				_, err = fmt.Fprintf(conn, "%s %s HTTP/1.1\r\nHost: t\r\n\r\n", tc.method, tc.target)
				require.NoError(t, err)
				resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
				require.NoError(t, err)
				resp.Body.Close()

				for msg, want := range tc.want {
					var got string
					require.Eventually(t, func() bool {
						got = buf.line(msg)
						return got != ""
					}, 5*time.Second, 10*time.Millisecond, "the request reached %q", msg)
					if format != "json" {
						continue
					}
					var fields line
					require.NoError(t, json.Unmarshal([]byte(got), &fields))
					for k, v := range want {
						assert.Equal(t, v, fields[k], "%q %s", msg, k)
					}
				}
				for _, got := range buf.lines() {
					assert.LessOrEqual(t, len(got), 1024, "every line")
				}
			})
		}
	}
}

// TestServedRequestDebugOffSkipsClips serves a request through a logger at info
// level, where the request lines are dropped. A clip allocates more for a long
// method or query than for a short one, so the request costs as many
// allocations at 1 MiB as at one byte only while the lines skip their clips.
func TestServedRequestDebugOffSkipsClips(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector's sync.Pool drops Puts at random, so allocation counts vary")
	}

	// Not parallel: AllocsPerRun counts every goroutine's allocations.
	// A garbage collection during a count adds one allocation per request.
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	logger := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelInfo}))
	mux := http.NewServeMux()
	RegisterRPCFuncs(mux, map[string]*RPCFunc{
		"route": NewRPCFunc(func(*types.Context) (string, error) { return "ok", nil }, ""),
	}, logger, 0)
	handler := RecoverAndLogHandler(mux, logger)
	allocs := func(size int) float64 {
		r, err := http.NewRequest(strings.Repeat("A", size), "/route?"+strings.Repeat("q", size), nil)
		require.NoError(t, err)
		return testing.AllocsPerRun(10, func() { handler.ServeHTTP(discardResponse{http.Header{}}, r) })
	}
	assert.Equal(t, allocs(1), allocs(1<<20))
}

// discardResponse is a ResponseWriter that keeps nothing, so a request served
// many times allocates the same on each.
type discardResponse struct{ header http.Header }

func (w discardResponse) Header() http.Header         { return w.header }
func (w discardResponse) Write(p []byte) (int, error) { return len(p), nil }
func (w discardResponse) WriteHeader(int)             {}

// lockedBuffer is a log sink a server goroutine writes while the test reads.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// lines returns every line logged so far.
func (b *lockedBuffer) lines() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Split(strings.TrimSuffix(b.buf.String(), "\n"), "\n")
}

// line returns the first logged line holding msg, or "".
func (b *lockedBuffer) line(msg string) string {
	for _, l := range b.lines() {
		if strings.Contains(l, msg) {
			return l
		}
	}
	return ""
}
