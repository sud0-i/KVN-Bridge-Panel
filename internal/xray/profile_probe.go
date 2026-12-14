package xray

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os/exec"
	"time"

	"golang.org/x/net/proxy"
)

var ErrProbeClient = errors.New("could not start diagnostic Xray client")

// ProbeProfile runs one isolated Xray client. The profile goes over stdin, and
// the temporary loopback SOCKS listener requires a one-time password.
func ProbeProfile(ctx context.Context, binary string, outbound map[string]any, endpoint string) ([]byte, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, ErrProbeClient
	}
	address := listener.Addr().String()
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	var secret [16]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return nil, ErrProbeClient
	}
	auth := &proxy.Auth{User: "kvn-probe", Password: hex.EncodeToString(secret[:])}
	config, err := json.Marshal(obj{
		"log": obj{"loglevel": "none"},
		"inbounds": []obj{{
			"listen": "127.0.0.1", "port": port, "protocol": "socks",
			"settings": obj{"auth": "password", "accounts": []obj{{"user": auth.User, "pass": auth.Password}}},
		}},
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
	local := &net.Dialer{Timeout: 250 * time.Millisecond}
	for {
		conn, err := local.DialContext(ctx, "tcp4", address)
		if err == nil {
			_ = conn.Close()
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
	dialer, err := proxy.SOCKS5("tcp4", address, auth, local)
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
