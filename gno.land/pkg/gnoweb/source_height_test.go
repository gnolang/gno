package gnoweb_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gnolang/gno/gno.land/pkg/gnoweb"
)

type versionedSourceClient struct {
	*gnoweb.MockClient
}

func (c versionedSourceClient) File(ctx context.Context, path, file string, height int64) ([]byte, gnoweb.FileMeta, error) {
	if height == 7 {
		return []byte("HISTORICAL_CONTENT"), gnoweb.FileMeta{}, nil
	}
	return c.MockClient.File(ctx, path, file, height)
}

func TestSourceAtHeight(t *testing.T) {
	t.Parallel()

	for _, file := range []string{"main.gno", "README.md"} {
		t.Run(file, func(t *testing.T) {
			t.Parallel()

			client := versionedSourceClient{gnoweb.NewMockClient(&gnoweb.MockPackage{
				Domain: "gno.land",
				Path:   "/r/demo/page",
				Files:  map[string]string{file: "LATEST_CONTENT"},
			})}
			h, err := gnoweb.NewHTTPHandler(slog.Default(), newTestHandlerConfig(t, client))
			if err != nil {
				t.Fatal(err)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/r/demo/page$source&height=7&file="+file, nil))
			body := w.Body.String()
			if w.Code != http.StatusOK || !strings.Contains(body, "HISTORICAL_CONTENT") {
				t.Errorf("status=%d shows latest=%t, want 200 with HISTORICAL_CONTENT", w.Code, strings.Contains(body, "LATEST_CONTENT"))
			}
		})
	}
}

func TestSourceDownloadAtHeight(t *testing.T) {
	t.Parallel()

	client := versionedSourceClient{gnoweb.NewMockClient(&gnoweb.MockPackage{
		Domain: "gno.land",
		Path:   "/r/demo/page",
		Files:  map[string]string{"main.gno": "LATEST_CONTENT"},
	})}
	h, err := gnoweb.NewHTTPHandler(slog.Default(), newTestHandlerConfig(t, client))
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/r/demo/page$source&height=7&file=main.gno&download", nil))
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(body, "HISTORICAL_CONTENT") {
		t.Errorf("status=%d body=%q, want 200 with HISTORICAL_CONTENT", w.Code, body)
	}
}
