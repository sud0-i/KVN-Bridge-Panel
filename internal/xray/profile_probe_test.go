package xray

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"testing"
	"time"
)

func TestProfileProbeMissingClient(t *testing.T) {
	_, err := ProbeProfile(context.Background(), t.TempDir()+"/missing", obj{"protocol": "blackhole"}, "https://example.test/")
	if !errors.Is(err, ErrProbeClient) {
		t.Fatalf("got %v", err)
	}
}

func TestProfileProbeThroughXray(t *testing.T) {
	binary := os.Getenv("XRAY_BIN")
	if runtime.GOOS != "linux" || binary == "" {
		t.Skip("requires the Linux XRAY_BIN integration fixture")
	}
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("198.51.100.10"))
	}))
	defer target.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	body, err := ProbeProfile(ctx, binary, obj{"protocol": "freedom"}, target.URL)
	if err != nil || string(body) != "198.51.100.10" {
		t.Fatalf("probe over local Xray: %q, %v", body, err)
	}
	if _, err := ProbeProfile(ctx, binary, obj{"protocol": "blackhole"}, target.URL); err == nil {
		t.Fatal("blocked profile reported success")
	}
}
