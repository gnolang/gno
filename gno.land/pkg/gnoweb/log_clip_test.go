package gnoweb

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"

	gnolog "github.com/gnolang/gno/gno.land/pkg/log"
)

// TestRouterBoundsLogOfRequest sends a visitor's request of 60,000 bytes to
// each page whose Warn or Error line carried it, through the JSON logger
// cmd/gnoweb builds with -json, at debug level so the -verbose lines count too.
// Each line, its stack trace aside, stays under 1 KiB.
func TestRouterBoundsLogOfRequest(t *testing.T) {
	t.Parallel()

	remote := sharedNodeRemote(t)
	a := strings.Repeat("a", 60_000)
	escaped := strings.Repeat("%01", 20_000)
	quoted := strings.Repeat("%22%5C", 10_000) // '"' and '\', which JSON escapes
	for _, tc := range []struct{ route, msg string }{
		{"/r/not/found:" + a, "package not found"},
		{"/r/not/found:" + escaped, "package not found"},
		{"/r/not/found:" + quoted, "package not found"},
		{"/r/sys/users$source&file=" + a, "unable to get source file"},
		{"/r/sys/users$source&file=" + escaped, "unable to get source file"},
		{"/r/sys/users$source&file=" + quoted, "unable to get source file"},
		{"/r/not/found$state?x=" + a, "unable to fetch state"},
		{"/r/not/found$state?x=" + a, "unable to fetch package docs"},
		{"/r/not/found$state&json?x=" + a, "unable to fetch state json"},
		{"/r/sys/users$state&oid=0000000000000000000000000000000000000000:99?x=" + a, "unable to fetch state object"},
		{"/r/sys/users:?x=" + a, "querying node"},
		{"/r/sys/users:?x=" + a, "query response received"},
		{"/r/sys/users:?x=" + quoted, "query response received"},
		{"/r/sys/users:?x=" + a, "request completed"},
		{"/r/not/found:" + a, "receiving request"},
	} {
		t.Run(tc.msg+" "+tc.route[:20], func(t *testing.T) {
			t.Parallel()

			var buf lockedLog
			cfg := NewDefaultAppConfig()
			cfg.NodeRemote = remote
			router, err := NewRouter(gnolog.ZapLoggerToSlog(gnolog.NewZapJSONLogger(&buf, zapcore.DebugLevel)), cfg)
			require.NoError(t, err)
			router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, tc.route, nil))

			var reached bool
			for _, line := range buf.lines() {
				var fields map[string]any
				require.NoError(t, json.Unmarshal([]byte(line), &fields))
				reached = reached || fields["msg"] == tc.msg
				// zap writes the stack trace last, after every field.
				bounded, _, _ := strings.Cut(line, `,"stacktrace":`)
				assert.LessOrEqual(t, len(bounded), 1024, "%q line", fields["msg"])
			}
			assert.True(t, reached, "the request reached %q", tc.msg)
		})
	}
}

func TestClipHandler(t *testing.T) {
	t.Parallel()

	var buf lockedLog
	zapHandler := gnolog.ZapLoggerToSlog(gnolog.NewZapJSONLogger(&buf, zapcore.DebugLevel)).Handler()
	logger := slog.New(clipHandler{zapHandler}).With("with", strings.Repeat("w", 600))

	logger.Info("line",
		"string", strings.Repeat("a", 513),
		"error", errors.New(strings.Repeat("e", 600)),
		"valuer", longValuer{},
		"any", struct{ S string }{strings.Repeat("s", 600)},
		"nil", nil,
		"int", 7,
		"escaped", "\x1f\x7f\x80\xc3 ~",
		"quoted", `"\`,
		slog.Group("group", "inner", strings.Repeat("g", 600)),
	)

	var fields map[string]any
	require.NoError(t, json.Unmarshal([]byte(buf.lines()[0]), &fields))
	assert.Equal(t, strings.Repeat("a", 512), fields["string"], "cut to 512 bytes")
	assert.Equal(t, strings.Repeat("e", 512), fields["error"])
	assert.Equal(t, strings.Repeat("l", 512), fields["valuer"], "a LogValuer, resolved first")
	assert.Equal(t, "{"+strings.Repeat("s", 511), fields["any"])
	assert.Nil(t, fields["nil"])
	assert.EqualValues(t, 7, fields["int"], "a number stays a number")
	assert.Equal(t, "\x1f\x7f�� ~", fields["escaped"], "a short value is left to the log handler to escape")
	assert.Equal(t, `"\`, fields["quoted"], "a short value keeps its quote and backslash")
	assert.Equal(t, map[string]any{"inner": strings.Repeat("g", 512)}, fields["group"])
	assert.Equal(t, strings.Repeat("w", 512), fields["with"], "an attribute added with With")

	logger.WithGroup("g").Info("grouped", "inner", strings.Repeat("x", 600))
	var grouped map[string]any
	require.NoError(t, json.Unmarshal([]byte(buf.lines()[1]), &grouped))
	assert.Equal(t, map[string]any{"inner": strings.Repeat("x", 512)}, grouped["g"], "an attribute logged under WithGroup")
}

// longValuer logs as 600 bytes.
type longValuer struct{}

func (longValuer) LogValue() slog.Value { return slog.StringValue(strings.Repeat("l", 600)) }

// lockedLog is a log sink the router's goroutines write while the test reads.
type lockedLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedLog) lines() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Split(strings.TrimSuffix(l.buf.String(), "\n"), "\n")
}
