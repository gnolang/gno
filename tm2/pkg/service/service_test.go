package service

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type testService struct {
	BaseService
}

func (*testService) OnReset() error {
	return nil
}

func TestBaseServiceWait(t *testing.T) {
	t.Parallel()

	ts := &testService{}
	ts.BaseService = *NewBaseService(nil, "TestService", ts)
	ts.Start()

	waitFinished := make(chan struct{})
	go func() {
		ts.Wait()
		waitFinished <- struct{}{}
	}()

	go ts.Stop()

	select {
	case <-waitFinished:
		// all good
	case <-time.After(100 * time.Millisecond):
		t.Fatal("expected Wait() to finish within 100 ms.")
	}
}

func TestBaseServiceReset(t *testing.T) {
	t.Parallel()

	ts := &testService{}
	ts.BaseService = *NewBaseService(nil, "TestService", ts)
	ts.Start()

	err := ts.Reset()
	require.Error(t, err, "expected cant reset service error")

	ts.Stop()

	err = ts.Reset()
	require.NoError(t, err)

	err = ts.Start()
	require.NoError(t, err)
}

func TestBaseServiceLifecycleLogLevel(t *testing.T) {
	t.Parallel()

	testTable := []struct {
		name  string
		set   bool
		level slog.Level
	}{
		{"default", false, slog.LevelInfo},
		{"lowered", true, slog.LevelDebug},
	}

	for _, testCase := range testTable {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			var logged bytes.Buffer

			ts := &testService{}
			ts.BaseService = *NewBaseService(
				slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})),
				"TestService",
				ts,
			)
			if testCase.set {
				ts.SetLifecycleLogLevel(testCase.level)
			}

			require.NoError(t, ts.Start())
			require.NoError(t, ts.Stop())

			lines := strings.Split(strings.TrimSpace(logged.String()), "\n")
			require.Len(t, lines, 2)
			for _, line := range lines {
				require.Contains(t, line, "level="+testCase.level.String()+" ")
			}
		})
	}
}
