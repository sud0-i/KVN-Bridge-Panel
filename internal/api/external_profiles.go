package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/sud0-i/KVN-Bridge-Panel/internal/xray"
)

const externalBodyLimit = 256 << 10
const externalProfileLimit = 128

type externalProfile struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Link      string    `json:"link"`
	CheckedAt time.Time `json:"checked_at"`
	Healthy   bool      `json:"healthy"`
	Failures  int       `json:"failures"`
}

func externalIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	return isPublicDiagnosticIP(ip) && (ip.Is4() || externalGlobalIPv6.Contains(ip)) &&
		!slices.ContainsFunc(externalSpecialNetworks, func(prefix netip.Prefix) bool { return prefix.Contains(ip) })
}

var externalGlobalIPv6 = netip.MustParsePrefix("2000::/3")
var externalSpecialNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/32"), netip.MustParsePrefix("2002::/16"),
}

func externalHost(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return externalIP(ip)
	}
	return validSelfStealDomain(host)
}

func externalResolve(ctx context.Context, host string) ([]netip.Addr, error) {
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(ips) == 0 {
		return nil, errors.New("dns")
	}
	allowed := make([]netip.Addr, 0, len(ips))
	for _, ip := range ips {
		if !externalIP(ip) {
			return nil, errors.New("private_address")
		}
		allowed = append(allowed, ip.Unmap())
	}
	return allowed, nil
}

func externalURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || !externalHost(u.Hostname()) {
		return nil, errors.New("url")
	}
	return u, nil
}

func fetchExternal(ctx context.Context, cfg externalRequest) ([]byte, error) {
	u, err := externalURL(cfg.URL)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, errors.New("url")
	}
	userAgent := cfg.UserAgent
	if userAgent == "" {
		userAgent = "KVN-Bridge-Panel"
	}
	req.Header.Set("User-Agent", userAgent)
	if cfg.HWID != "" {
		req.Header.Set("x-hwid", cfg.HWID)
		req.Header.Set("x-device-os", cfg.OS)
		req.Header.Set("x-ver-os", cfg.OSVersion)
		req.Header.Set("x-device-model", cfg.Model)
	}
	tr := &http.Transport{DisableKeepAlives: true}
	tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		ips, err := externalResolve(ctx, host)
		if err != nil {
			return nil, err
		}
		dialer := net.Dialer{Timeout: 3 * time.Second}
		for _, ip := range ips {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil {
				return conn, nil
			}
		}
		return nil, errors.New("connect")
	}
	client := &http.Client{Transport: tr, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 || req.URL.Scheme != "https" || !strings.EqualFold(req.URL.Host, u.Host) || req.URL.User != nil {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	res, err := client.Do(req)
	if err != nil {
		var requestErr *url.Error
		if errors.As(err, &requestErr) {
			var netErr *net.OpError
			if errors.As(requestErr.Err, &netErr) {
				return errorsFromExternalTransport(netErr.Err)
			}
			return errorsFromExternalTransport(requestErr.Err)
		}
		return nil, errors.New("request")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, externalBodyLimit+1))
	if err != nil || len(data) > externalBodyLimit {
		return nil, errors.New("response")
	}
	return data, nil
}

func errorsFromExternalTransport(err error) ([]byte, error) {
	switch err.Error() {
	case "dns", "private_address", "connect":
		return nil, err
	default:
		return nil, errors.New("request")
	}
}

func parseExternalProfiles(body []byte) ([]externalProfile, error) {
	raw := strings.TrimSpace(string(body))
	if !strings.Contains(raw, "://") {
		encoded := strings.Join(strings.Fields(raw), "")
		for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
			if decoded, err := enc.DecodeString(encoded); err == nil {
				raw = string(decoded)
				break
			}
		}
	}
	profiles := []externalProfile{}
	seen := map[string]bool{}
	for line := range strings.SplitSeq(raw, "\n") {
		u, err := externalVLESS(strings.TrimSpace(line))
		if err != nil {
			continue
		}
		u.RawQuery = u.Query().Encode()
		key := u.Scheme + "://" + strings.ToLower(u.Host) + "?" + u.RawQuery
		sum := sha256.Sum256([]byte(key))
		id := hex.EncodeToString(sum[:16])
		if seen[id] {
			continue
		}
		seen[id] = true
		name := strings.TrimSpace(u.Fragment)
		if name == "" || len(name) > 160 {
			name = u.Host
		}
		profiles = append(profiles, externalProfile{ID: id, Name: name, Link: u.String()})
		if len(profiles) > externalProfileLimit {
			return nil, errors.New("too_many_profiles")
		}
	}
	if len(profiles) == 0 {
		return nil, errors.New("no_profiles")
	}
	return profiles, nil
}

func externalVLESS(line string) (*url.URL, error) {
	invalid := errors.New("unsupported VLESS profile")
	u, err := url.Parse(line)
	if err != nil || len(line) > 4096 || u.Scheme != "vless" || u.User == nil || !externalHost(u.Hostname()) || u.Path != "" {
		return nil, invalid
	}
	port, err := strconv.Atoi(u.Port())
	if _, ok := u.User.Password(); err != nil || ok || port < 1 || port > 65535 {
		return nil, invalid
	}
	if _, err := uuid.Parse(u.User.Username()); err != nil {
		return nil, invalid
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || (q.Get("encryption") != "" && q.Get("encryption") != "none") {
		return nil, invalid
	}
	for k, values := range q {
		if len(values) != 1 || !slices.Contains([]string{"encryption", "security", "sni", "fp", "pbk", "sid", "type", "flow", "path", "mode", "host", "alpn", "headerType", "support-x25519mlkem768"}, k) {
			return nil, invalid
		}
	}
	if !validSelfStealDomain(q.Get("sni")) || !slices.Contains([]string{"tcp", "raw", "xhttp"}, q.Get("type")) ||
		(q.Get("headerType") != "" && q.Get("headerType") != "none") ||
		(q.Get("fp") != "" && !slices.Contains(Fingerprints, q.Get("fp"))) {
		return nil, invalid
	}
	if q.Get("security") == "reality" {
		key, keyErr := base64.RawURLEncoding.DecodeString(q.Get("pbk"))
		sid, sidErr := hex.DecodeString(q.Get("sid"))
		if keyErr != nil || len(key) != 32 || sidErr != nil || len(sid) > 8 {
			return nil, invalid
		}
	} else if q.Get("security") != "tls" || q.Get("pbk") != "" || q.Get("sid") != "" {
		return nil, invalid
	}
	if q.Get("type") == "xhttp" {
		if q.Get("flow") != "" || !strings.HasPrefix(q.Get("path"), "/") ||
			!slices.Contains([]string{"", "auto", "packet-up", "stream-up", "stream-one"}, q.Get("mode")) ||
			(q.Get("host") != "" && !validSelfStealDomain(q.Get("host"))) {
			return nil, invalid
		}
	} else if !slices.Contains([]string{"", xray.Flow}, q.Get("flow")) || q.Get("host") != "" || q.Get("path") != "" || q.Get("mode") != "" {
		return nil, invalid
	}
	return u, nil
}

func externalOutbound(u *url.URL, ip netip.Addr, xrayFormat bool, name string) map[string]any {
	q := u.Query()
	port, _ := strconv.Atoi(u.Port())
	fp := q.Get("fp")
	if fp == "" {
		fp = xray.DefaultFingerprint
	}
	streamType := q.Get("type")
	if streamType == "raw" {
		streamType = "tcp"
	}
	var alpn []string
	if q.Get("alpn") != "" {
		alpn = strings.Split(q.Get("alpn"), ",")
	}
	mode := q.Get("mode")
	if mode == "" {
		mode = "auto"
	}
	if xrayFormat {
		stream := map[string]any{"network": streamType, "security": q.Get("security")}
		if q.Get("security") == "reality" {
			stream["realitySettings"] = map[string]any{"serverName": q.Get("sni"), "publicKey": q.Get("pbk"), "shortId": q.Get("sid"), "fingerprint": fp}
		} else {
			stream["tlsSettings"] = map[string]any{"serverName": q.Get("sni"), "fingerprint": fp, "alpn": alpn}
		}
		if streamType == "xhttp" {
			stream["xhttpSettings"] = map[string]any{"host": q.Get("host"), "path": q.Get("path"), "mode": mode}
		}
		user := map[string]any{"id": u.User.Username(), "encryption": "none", "flow": q.Get("flow")}
		peer := map[string]any{"address": ip.String(), "port": port, "users": []any{user}}
		return map[string]any{"protocol": "vless", "settings": map[string]any{"vnext": []any{peer}}, "streamSettings": stream}
	}
	tls := map[string]any{"enabled": true, "server_name": q.Get("sni"), "utls": map[string]any{"enabled": true, "fingerprint": fp}}
	if len(alpn) > 0 {
		tls["alpn"] = alpn
	}
	if q.Get("security") == "reality" {
		tls["reality"] = map[string]any{"enabled": true, "public_key": q.Get("pbk"), "short_id": q.Get("sid")}
	}
	out := map[string]any{"type": "vless", "tag": name, "server": u.Hostname(), "server_port": port, "uuid": u.User.Username(), "tls": tls}
	if streamType == "xhttp" {
		out["transport"] = map[string]any{"type": "xhttp", "host": q.Get("host"), "path": q.Get("path"), "mode": mode}
	} else if flow := q.Get("flow"); flow != "" {
		out["flow"] = flow
	}
	return out
}
