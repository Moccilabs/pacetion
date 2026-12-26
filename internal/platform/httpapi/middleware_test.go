package httpapi

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAccessLogHidesTokens(t *testing.T) {
	t.Parallel()
	var log bytes.Buffer
	handler := logRequests(slog.New(slog.NewTextHandler(&log, nil)), nil)(http.NotFoundHandler())
	for _, path := range []string{"/invite/s3cret", "/join/s3cret", "/invite/s3cret/more?x=s3cret", "/reset-password/s3cret", "/unsubscribe/mention.s3cret", "/acme"} {
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
	}
	if strings.Contains(log.String(), "s3cret") || !strings.Contains(log.String(), "path=/acme") {
		t.Errorf("log:\n%s", log.String())
	}
}
