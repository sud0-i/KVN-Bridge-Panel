package xray

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"golang.org/x/net/proxy"
)

var ErrProbeClient = errors.New("could not start diagnostic Xray client")

// ProbeProfile runs one isolated Xray client. The profile goes over stdin, and
// the temporary SOCKS listener is only accessible inside a private directory.
func ProbeProfile(ctx context.Context, binary string, outbound map[string]any, endpoint string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "kvn-probe-")
	if err != nil {
		return nil, ErrProbeClient
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "client.sock")
	config, err := json.Marshal(obj{
		"log":       obj{"loglevel": "none"},
		"inbounds":  []obj{{"listen": socket, "protocol": "socks", "settings": obj{"auth": "noauth"}}},
		"outbounds": []obj{outbound},
	})
	if err != nil {
		return nil, ErrProbeClient
	}
	ctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(ctx, binary, "run", "-format", "json", "-c", "stdin:")
	cmd.Stdin = bytes.NewReader(config)
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, ErrProbeClient
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		if info, err := os.Stat(socket); err == nil && info.Mode()&os.ModeSocket != 0 {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-done:
			return nil, ErrProbeClient
		case <-ticker.C:
		}
	}
	dialer, err := proxy.SOCKS5("unix", socket, nil, &net.Dialer{})
	if err != nil {
		return nil, ErrProbeClient
	}
	tr := &http.Transport{DialContext: dialer.(proxy.ContextDialer).DialContext, DisableKeepAlives: true}
	client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	return requestProbeIP(ctx, client, endpoint)
}

func requestProbeIP(ctx context.Context, client *http.Client, endpoint string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, errors.New("IP check returned an unexpected HTTP status")
	}
	return io.ReadAll(io.LimitReader(res.Body, 65))
}
