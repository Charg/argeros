package site

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"argeros.net"
)

type linkApp struct{}

func (linkApp) Name() string   { return "link" }
func (linkApp) Prefix() string { return "/link/" }
func (linkApp) Register(mux *http.ServeMux, _ Deps) {
	mux.HandleFunc("GET /link/{token}", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	})
}

func TestRequestLogShowsRoutesNotPaths(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	h, err := New(context.Background(), Config{Static: argeros.Static, Apps: []App{linkApp{}}, Deps: Deps{Logger: logger}})
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"/link/s3cret-token", "/link/s3cret-token/nope", "/assets/site.css"} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, target, nil))
	}
	log := buf.String()
	if strings.Contains(log, "s3cret") {
		t.Errorf("the request log holds a path's secret:\n%s", log)
	}
	for _, want := range []string{"route=\"GET /link/{token}\"", "route=/link/ ", "path=/assets/site.css"} {
		if !strings.Contains(log, want) {
			t.Errorf("request log lacks %s:\n%s", want, log)
		}
	}
}
