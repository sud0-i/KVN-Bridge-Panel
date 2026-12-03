package main

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
)

func TestRequestLoggerKeepsOnlyOperationalMetadata(t *testing.T) {
	var log bytes.Buffer
	e := echo.New()
	e.Use(requestLogger(slog.New(slog.NewJSONHandler(&log, nil))))
	e.GET("/panel-test-marker/sub/:token", func(c echo.Context) error {
		return echo.NewHTTPError(http.StatusBadRequest, "fixture-error-marker")
	})
	req := httptest.NewRequest(http.MethodGet, "/panel-test-marker/sub/fixture-path-marker?ticket=fixture-query-marker", nil)
	req.Header.Set("Authorization", "Bearer fixture-auth-marker")
	req.Header.Set("User-Agent", "fixture-agent-marker")
	req.Header.Set("Referer", "https://example.test/fixture-referer-marker")
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "fixture-error-marker") {
		t.Fatalf("HTTP response changed: %d %q", rec.Code, rec.Body.String())
	}

	var entry map[string]any
	if err := json.Unmarshal(log.Bytes(), &entry); err != nil {
		t.Fatal(err)
	}
	if entry["method"] != http.MethodGet || entry["status"] != float64(http.StatusBadRequest) || entry["latency"] == nil {
		t.Fatalf("operational metadata missing: %v", entry)
	}
	for key := range entry {
		if !slices.Contains([]string{"time", "level", "msg", "method", "status", "latency", "bytes_out"}, key) {
			t.Errorf("unexpected log field %q", key)
		}
	}
	if strings.Contains(log.String(), "-marker") {
		t.Fatal("request-specific private data was logged")
	}
}
