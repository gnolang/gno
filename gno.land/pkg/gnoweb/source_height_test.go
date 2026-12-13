package gnoweb_test

import (
	"context"
	"html"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gnolang/gno/gno.land/pkg/gnoweb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type versionedClient struct {
	*gnoweb.MockClient
	t          *testing.T
	wantHeight int64
}

func (c versionedClient) ListFiles(ctx context.Context, path string, height int64) ([]string, error) {
	assert.Equal(c.t, c.wantHeight, height, "ListFiles(%s)", path)
	return c.MockClient.ListFiles(ctx, path, height)
}

func (c versionedClient) File(ctx context.Context, path, file string, height int64) ([]byte, gnoweb.FileMeta, error) {
	assert.Equal(c.t, c.wantHeight, height, "File(%s/%s)", path, file)
	if height == 7 {
		return []byte("HISTORICAL_CONTENT"), gnoweb.FileMeta{}, nil
	}
	return c.MockClient.File(ctx, path, file, height)
}

func TestSourceAtHeight(t *testing.T) {
	t.Parallel()

	pkg := &gnoweb.MockPackage{
		Domain: "gno.land",
		Path:   "/r/demo/page",
		Files:  map[string]string{"main.gno": "LATEST_CONTENT", "README.md": "LATEST_CONTENT", "other.gno": ""},
	}
	for _, file := range []string{"main.gno", "README.md"} {
		for _, tc := range []struct {
			query  string
			height int64
			want   string
		}{
			{"&height=7", 7, "HISTORICAL_CONTENT"},
			{"&height=0", 0, "LATEST_CONTENT"},
			{"", 0, "LATEST_CONTENT"},
		} {
			t.Run(file+tc.query, func(t *testing.T) {
				t.Parallel()

				client := versionedClient{gnoweb.NewMockClient(pkg), t, tc.height}
				h, err := gnoweb.NewHTTPHandler(slog.Default(), newTestHandlerConfig(t, client))
				require.NoError(t, err)

				w := httptest.NewRecorder()
				h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, pkg.Path+"$source"+tc.query+"&file="+file, nil))
				require.Equal(t, http.StatusOK, w.Code)
				body := w.Body.String()
				assert.Contains(t, body, "other.gno")
				assert.Contains(t, body, tc.want)

				download := pkg.Path + "$download&file=" + file
				if tc.height > 0 {
					download += tc.query
				}
				assert.Contains(t, body, `href="`+html.EscapeString(download)+`"`)
				w = httptest.NewRecorder()
				h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, pkg.Path+"$download&file="+file+tc.query, nil))
				require.Equal(t, http.StatusOK, w.Code)
				assert.Equal(t, tc.want, w.Body.String())
			})
		}
	}
}

func TestSourceHeightErrors(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		query string
		err   error
		code  int
		want  string
	}{
		{"?height=7", gnoweb.ErrClientResponse, http.StatusBadRequest, "block height 7 is not available"},
		{"?height=7", gnoweb.ErrClientFileNotFound, http.StatusNotFound, "file not found"},
		{"?height=0", gnoweb.ErrClientResponse, http.StatusInternalServerError, "internal error"},
	} {
		for _, path := range []string{"main.gno", "README.md", "main.gno$download"} {
			t.Run(path+tc.query+"/"+tc.want, func(t *testing.T) {
				t.Parallel()

				client := &stubClient{
					listFilesFunc: func(context.Context, string) ([]string, error) {
						return []string{"main.gno", "README.md"}, nil
					},
					fileFunc: func(context.Context, string, string) ([]byte, gnoweb.FileMeta, error) {
						return nil, gnoweb.FileMeta{}, tc.err
					},
				}
				h, err := gnoweb.NewHTTPHandler(slog.Default(), newTestHandlerConfig(t, client))
				require.NoError(t, err)
				w := httptest.NewRecorder()
				h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/r/demo/page/"+path+tc.query, nil))
				assert.Equal(t, tc.code, w.Code)
				assert.Contains(t, w.Body.String(), tc.want)
			})
		}
	}
}
