package api

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"github.com/sud0-i/KVN-Bridge-Panel/internal/models"
	"github.com/sud0-i/KVN-Bridge-Panel/internal/protocol"
	"github.com/sud0-i/KVN-Bridge-Panel/internal/xray"
)

func probeProfiles(node models.Node, routing Routing) []string {
	profiles := []string{}
	if (node.Type == protocol.RoleBridge || routing.DirectExitLinks) && node.PubKey != "" && node.SNI != "" {
		profiles = append(profiles, "vision")
		if routing.XHTTP && node.XHTTPPath != "" {
			profiles = append(profiles, "xhttp")
		}
		if node.IPv6 != "" {
			profiles = append(profiles, "vision6")
			if routing.XHTTP && node.XHTTPPath != "" {
				profiles = append(profiles, "xhttp6")
			}
		}
	}
	if routing.CDN && validSelfStealDomain(node.CDNDomain) && node.XHTTPPath != "" && cdnPortAvailable(node) {
		profiles = append(profiles, "cdn")
	}
	return profiles
}

func profileProbeOutbound(node models.Node, userID, profile, fingerprint string) map[string]any {
	spec := protocol.Exit{
		Address: nodeAddress(node), UUID: userID, PublicKey: node.PubKey, SNI: node.SNI, ShortID: node.SID,
	}
	if profile == "vision6" || profile == "xhttp6" {
		spec.Address = node.IPv6
	}
	switch profile {
	case "cdn":
		spec.CDN = node.CDNDomain
		spec.XHTTPPath = node.XHTTPPath
	case "xhttp", "xhttp6":
		spec.XHTTPPath = node.XHTTPPath
	}
	return xray.ClientOutbound(spec, fingerprint)
}

func (s *Server) nodeProfileDiagnostics(c echo.Context) error {
	var request struct {
		UserID  string `json:"user_id"`
		Profile string `json:"profile"`
	}
	if err := c.Bind(&request); err != nil {
		return jsonError(c, http.StatusBadRequest, "Некорректные параметры проверки")
	}
	if _, err := uuid.Parse(request.UserID); err != nil {
		return jsonError(c, http.StatusBadRequest, "Выберите пользователя для проверки")
	}
	var node models.Node
	if err := s.db.First(&node, "ip = ?", c.Param("ip")).Error; err != nil {
		return jsonError(c, http.StatusNotFound, "Нода не найдена")
	}
	routing := s.loadRouting()
	if !slices.Contains(probeProfiles(node, routing), request.Profile) {
		return jsonError(c, http.StatusBadRequest, "Профиль недоступен на этой ноде")
	}
	var user models.User
	if err := s.db.First(&user, "id = ?", request.UserID).Error; err != nil || !user.CanConnect(s.now()) {
		return jsonError(c, http.StatusBadRequest, "У пользователя нет действующего доступа")
	}

	ctx, cancel := context.WithTimeout(c.Request().Context(), 12*time.Second)
	defer cancel()
	start := time.Now()
	body, err := xray.ProbeProfile(ctx, "kvn-probe-xray", profileProbeOutbound(node, user.ID, request.Profile, routing.fingerprint()), "https://api64.ipify.org/")
	result := map[string]any{"profile": request.Profile, "elapsed_ms": time.Since(start).Milliseconds()}
	switch {
	case errors.Is(err, xray.ErrProbeClient):
		result["error"] = "profile_start_error"
	case ctx.Err() != nil:
		result["error"] = "profile_timeout"
	case err != nil:
		result["error"] = "profile_request_failed"
	default:
		ip, err := netip.ParseAddr(strings.TrimSpace(string(body)))
		if len(body) > 64 || err != nil || !isPublicDiagnosticIP(ip) {
			result["error"] = "invalid_egress_response"
		} else {
			result["ip"] = ip.Unmap().String()
		}
	}
	c.Response().Header().Set(echo.HeaderCacheControl, "no-store")
	return c.JSON(http.StatusOK, result)
}
