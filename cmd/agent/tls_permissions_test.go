package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sud0-i/KVN-Bridge-Panel/internal/protocol"
)

func TestPrepareXrayTLSKeyRepairsReusedKey(t *testing.T) {
	dir := t.TempDir()
	_, key, cert, err := ensureHy2Cert(dir, "www.example.com", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(key, 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("XRAY_USER", "")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	systemctl := fmt.Sprintf("#!/bin/sh\n[ \"$*\" = 'show -p User --value xray.service' ] || exit 1\necho %d\n", os.Geteuid())
	if err := os.WriteFile(filepath.Join(dir, "systemctl"), []byte(systemctl), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := prepareXrayTLSKey(key); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(key)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("private key mode = %o", info.Mode().Perm())
	}
	actual, err := os.ReadFile(key)
	if err != nil || !bytes.Equal(actual, original) {
		t.Fatalf("key changed during permission repair: %v", err)
	}
	_, _, reused, err := ensureHy2Cert(dir, "www.example.com", time.Now())
	if err != nil || !bytes.Equal(reused, cert) {
		t.Fatalf("certificate changed during permission repair: %v", err)
	}
}

func TestApplyConfigStartsFailedXrayWithSameConfig(t *testing.T) {
	calls := fakeSystemctl(t)
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := []byte("{}")
	if err := os.WriteFile(path, cfg, 0o644); err != nil {
		t.Fatal(err)
	}
	a := &agent{configPath: path}
	if changed, err := a.applyConfig(cfg); err != nil || changed {
		t.Fatalf("starting failed unit: changed=%v, err=%v", changed, err)
	}
	assertPrivateXrayConfig(t, path, cfg)
	commands, err := os.ReadFile(calls)
	if err != nil || strings.TrimSpace(string(commands)) != "is-failed --quiet xray\nstart xray" {
		t.Fatalf("unexpected systemctl calls: %q (%v)", commands, err)
	}
}

func assertPrivateXrayConfig(t *testing.T, path string, want []byte) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		t.Fatalf("unexpected config owner or mode: %s", info.Mode())
	}
	if actual, err := os.ReadFile(path); err != nil || !bytes.Equal(actual, want) {
		t.Fatalf("unexpected config contents: %v", err)
	}
}

func TestApplyConfigKeepsNewAndRestoredConfigPrivate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	validator := filepath.Join(dir, "validate")
	// The validator sees a config that is already private.
	if err := os.WriteFile(validator, []byte("#!/bin/sh\n[ \"$(stat -c %a \"$4\")\" = 600 ]\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	calls := fakeSystemctl(t)
	a := &agent{xrayBin: validator, configPath: path, pending: map[string]*protocol.UserTraffic{}}
	current := []byte("{\"log\":{}}")
	if changed, err := a.applyConfig(current); err != nil || !changed {
		t.Fatalf("save: %v, %v", changed, err)
	}
	assertPrivateXrayConfig(t, path, current)

	// Fail just the first restart. Let the rollback restart succeed.
	systemctl, err := exec.LookPath("systemctl")
	if err != nil {
		t.Fatal(err)
	}
	marker := calls + ".failed"
	restart := fmt.Sprintf("#!/bin/sh\nif [ ! -e '%s' ]; then touch '%s'; exit 1; fi\n", marker, marker)
	if err := os.WriteFile(systemctl, []byte(restart), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := a.applyConfig([]byte("{\"routing\":{}}")); err == nil {
		t.Fatal("expected a failed restart")
	}
	assertPrivateXrayConfig(t, path, current)
	if _, err := os.Stat(marker); err != nil {
		t.Fatal(err)
	}
}
