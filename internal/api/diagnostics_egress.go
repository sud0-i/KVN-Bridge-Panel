package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/sud0-i/KVN-Bridge-Panel/internal/models"
	"golang.org/x/crypto/ssh"
)

// The target URLs and arguments are fixed. Ignore curlrc and environment proxies
// so the address reflects the node's direct system route.
const egressCurl = "curl -q --noproxy '*' --proto '=https' --fail --silent --max-time 4 --max-filesize 64 "

func directEgressCheck(client *ssh.Client, name, command string, ipv4 bool) diagnosticCheck {
	session, err := client.NewSession()
	if err != nil {
		return diagnosticCheck{Name: name, Result: diagnosticText(err.Error())}
	}
	defer session.Close()
	output, err := session.StdoutPipe()
	if err != nil {
		return diagnosticCheck{Name: name, Result: diagnosticText(err.Error())}
	}
	if err := session.Start(command); err != nil {
		return diagnosticCheck{Name: name, Result: diagnosticText(err.Error())}
	}
	body, err := io.ReadAll(io.LimitReader(output, 65))
	if err != nil || len(body) > 64 {
		return diagnosticCheck{Name: name, Result: "invalid_egress_response"}
	}
	if err := session.Wait(); err != nil {
		result := diagnosticText(err.Error())
		if exit, ok := err.(*ssh.ExitError); ok {
			switch exit.ExitStatus() {
			case 6:
				result = "egress_dns"
			case 7:
				result = "egress_connect"
			case 28:
				result = "egress_timeout"
			case 60:
				result = "egress_tls"
			case 63:
				result = "invalid_egress_response"
			case 127:
				result = "egress_no_curl"
			}
		}
		return diagnosticCheck{Name: name, Result: result}
	}
	return parseEgressAddress(name, string(body), ipv4)
}

func parseEgressAddress(name, value string, ipv4 bool) diagnosticCheck {
	ip, err := netip.ParseAddr(strings.TrimSpace(value))
	if err != nil || ip.Is4In6() || ip.Is4() != ipv4 || !isPublicDiagnosticIP(ip) {
		return diagnosticCheck{Name: name, Result: "invalid_egress_response"}
	}
	return diagnosticCheck{Name: name, Result: ip.String(), OK: true}
}

func (s *Server) nodeEgressDiagnostics(c echo.Context) error {
	var node models.Node
	if err := s.db.First(&node, "ip = ?", c.Param("ip")).Error; err != nil {
		return jsonError(c, http.StatusNotFound, "Нода не найдена")
	}
	c.Response().Header().Set(echo.HeaderCacheControl, "no-store")
	if !hasPanelKey(node) {
		return c.JSON(http.StatusOK, map[string]any{"error": "ssh_key"})
	}

	ctx, cancel := context.WithTimeout(c.Request().Context(), 15*time.Second)
	defer cancel()
	client, err := s.sshDial(node)
	if err != nil {
		return c.JSON(http.StatusOK, map[string]any{"error": diagnosticText(fmt.Sprintf("SSH: %v", err))})
	}
	defer client.Close()
	stop := context.AfterFunc(ctx, func() { client.Close() })
	defer stop()

	ipv6 := make(chan diagnosticCheck, 1)
	go func() {
		ipv6 <- directEgressCheck(client, "egress_ipv6", egressCurl+"-6 'https://api6.ipify.org/'", false)
	}()
	ipv4 := directEgressCheck(client, "egress_ipv4", egressCurl+"-4 'https://api.ipify.org/'", true)
	return c.JSON(http.StatusOK, map[string]any{"checks": []diagnosticCheck{ipv4, <-ipv6}})
}
