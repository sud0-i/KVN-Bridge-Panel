package api

import (
	"encoding/json"
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	"github.com/labstack/echo/v4"
	"github.com/sud0-i/KVN-Bridge-Panel/internal/models"
	"github.com/sud0-i/KVN-Bridge-Panel/internal/protocol"
	"gorm.io/gorm"
)

func detectedIPv6(raw string) string {
	var result []string
	for _, v := range strings.SplitN(raw, ",", 9) {
		ip, err := netip.ParseAddr(v)
		if err == nil && ip.Is6() && ip.Zone() == "" && ip.As16()[0]>>5 == 1 {
			result = append(result, ip.String())
			if len(result) == 8 {
				break
			}
		}
	}
	return strings.Join(result, ",")
}

// sync — агент запрашивает всё, что нужно для конфига его ноды
func (s *Server) sync(c echo.Context) error {
	node := c.Get(ctxNode).(*models.Node)
	now := s.now()

	// Сам факт синхронизации — это heartbeat ноды; заодно запоминаем её состояние
	header := func(name string) string {
		v, _ := url.QueryUnescape(c.Request().Header.Get(name))
		if r := []rune(v); len(r) > 1000 {
			v = string(r[:1000])
		}
		return v
	}
	updates := map[string]any{
		"is_online":     true,
		"detected_ipv6": detectedIPv6(c.Request().Header.Get(protocol.DetectedIPv6Header)),
		"last_seen":     now,
		"warp_ok":       c.Request().Header.Get(protocol.WarpHeader) == "1",
		"config_error":  header(protocol.ConfigErrorHeader),
		"sni_error":     header(protocol.SNIErrorHeader),
		"warp_error":    header(protocol.WarpErrorHeader),
	}
	// Версии и обновления: агенты без самообновления этих заголовков не шлют — не затираем
	for col, h := range map[string]string{
		"agent_version": protocol.AgentVersionHeader,
		"xray_version":  protocol.XrayVersionHeader,
		"geo_updated":   protocol.GeoUpdatedHeader,
	} {
		if v := header(h); v != "" {
			updates[col] = v
		}
	}
	if c.Request().Header.Get(protocol.AgentVersionHeader) != "" {
		updates["update_error"] = header(protocol.UpdateErrorHeader)
		// Агенты с mieru всегда шлют его состояние: пусто — mita не работает
		updates["mieru_version"] = header(protocol.MieruHeader)
		updates["mieru_error"] = header(protocol.MieruErrorHeader)
	}
	if cert := parseHy2Cert(c.Request().Header.Get(protocol.HysteriaCertHeader)); cert != "" {
		updates["hy2_cert"] = cert
		// Старый агент сообщает только закреплённый сертификат, в том числе после отката версии.
		updates["hy2_trusted_name"] = ""
		if name := c.Request().Header.Get(protocol.HysteriaTLSHeader); name != "" && name == hy2ManagedDomain(*node) && hy2CertMatches(cert, name) {
			updates["hy2_trusted_name"] = name
		}
	}
	updates["hy2_tls_error"] = header(protocol.HysteriaTLSErrorHeader)
	s.db.Model(&models.Node{}).Where("ip = ?", node.IP).Updates(updates)
	if raw, err := url.QueryUnescape(c.Request().Header.Get(protocol.MetricsHeader)); err == nil && raw != "" {
		s.storeMetrics(node, raw, now)
	}
	if raw, err := url.QueryUnescape(c.Request().Header.Get(protocol.SNIScanHeader)); err == nil && raw != "" && len(raw) < 8000 {
		var scan protocol.SNIScan
		if json.Unmarshal([]byte(raw), &scan) == nil && raw != node.SNIScan {
			s.db.Model(&models.Node{}).Where("ip = ?", node.IP).Update("sni_scan", raw)
		}
	}
	if st := header(protocol.SSHHeader); st != "" {
		s.db.Model(&models.Node{}).Where("ip = ?", node.IP).Update("ssh_state", st)
	}
	if res := header(protocol.ActionHeader); res != "" {
		s.db.Model(&models.Node{}).Where("ip = ?", node.IP).Update("action_result", res)
	}
	if raw, err := url.QueryUnescape(c.Request().Header.Get(protocol.LinksHeader)); err == nil && raw != "" && node.Type == protocol.RoleBridge {
		s.storeLinkSamples(node.IP, raw, now)
	}
	if acks, err := url.QueryUnescape(c.Request().Header.Get(protocol.NotifyAckHeader)); err == nil {
		s.handleNotifyAcks(node, acks)
	}
	routing := s.loadRouting()

	resp := protocol.SyncResponse{
		Role:    node.Type,
		Reality: protocol.Reality{SNI: node.SNI, ShortID: node.SID, Dest: node.RealityDest, Xver: node.RealityXver},
		Clients: []protocol.Client{},
	}
	if routing.XHTTP {
		resp.XHTTPPath = node.XHTTPPath
	}
	resp.Fingerprint = routing.fingerprint()
	resp.Hysteria = routing.hysteria()
	if resp.Hysteria != nil && node.Hy2PublicTLS {
		resp.Hysteria.PublicTLSName = hy2ManagedDomain(*node)
		resp.Hysteria.CaddyInDocker = node.IsLocalBridge()
	}
	// Mieru — на мостах и, если в подписке есть прямые ссылки, на выходных нодах
	if routing.Mieru && (node.Type == protocol.RoleBridge || routing.DirectExitLinks) {
		users, err := s.userClients()
		if err != nil {
			return jsonError(c, http.StatusInternalServerError, "DB error")
		}
		m := &protocol.Mieru{Version: MieruVersion, Ports: routing.MieruPorts, Users: []protocol.MieruUser{}}
		for _, u := range users {
			// Имя — как email в Xray (по нему считается трафик), пароль — ключ пользователя
			m.Users = append(m.Users, protocol.MieruUser{Name: u.Email, Password: u.ID})
		}
		resp.Mieru = m
	}
	if routing.CDN && node.CDNDomain != "" && cdnPortAvailable(*node) {
		resp.CDN = &protocol.CDN{Domain: node.CDNDomain, Path: node.XHTTPPath}
	}
	resp.Maintenance = s.maintenance(routing, *node)
	resp.NodeIP = node.IP
	resp.DirectFamily = node.DirectFamily
	if node.IsLocalBridge() {
		resp.PanelChannel = s.panelChannel()
	}
	resp.SSHKeys = s.authorizedKeys()
	resp.SSHKeysOnly = node.SSHKeysOnly

	switch node.Type {
	case protocol.RoleBridge:
		// К мосту подключаются пользователи
		users, err := s.userClients()
		if err != nil {
			return jsonError(c, http.StatusInternalServerError, "DB error")
		}
		resp.Clients = users

		exits, err := s.cascadeExits()
		if err != nil {
			return jsonError(c, http.StatusInternalServerError, "DB error")
		}
		resp.Direct = routing.bridgeDirect()
		resp.WarpTransit = node.WarpTransit
		// Одиночный режим: выходных нод нет, мост сам выпускает трафик в интернет —
		// и правила «через WARP» выполняет тоже он
		if len(exits) == 0 {
			resp.Warp = routing.exitWarp()
		}
		for _, e := range exits {
			exit := protocol.Exit{
				Address:   e.IP,
				Port:      443,
				UUID:      node.LinkUUID,
				PublicKey: e.PubKey,
				SNI:       e.SNI,
				ShortID:   e.SID,
			}
			switch {
			case routing.ExitLink == ExitLinkCDN && routing.CDN && e.CDNDomain != "":
				exit.CDN, exit.XHTTPPath = e.CDNDomain, e.XHTTPPath
			// XHTTP-вход на экзите есть, только если XHTTP включён
			case (routing.ExitLink == ExitLinkXHTTP || routing.ExitLink == ExitLinkCDN) && routing.XHTTP:
				exit.XHTTPPath = e.XHTTPPath
			}
			if node.CascadeIPv6 && exit.CDN == "" {
				exit.IPv6 = e.IPv6
			}
			resp.Exits = append(resp.Exits, exit)
		}

	case protocol.RoleExit:
		resp.Warp = routing.exitWarp()

		// К выходной ноде подключаются мосты (даже ещё не вышедшие на связь)
		var bridges []models.Node
		if err := s.db.Where("type = ?", protocol.RoleBridge).Find(&bridges).Error; err != nil {
			return jsonError(c, http.StatusInternalServerError, "DB error")
		}
		for _, b := range bridges {
			if b.LinkUUID == "" {
				continue
			}
			resp.Clients = append(resp.Clients, protocol.Client{ID: b.LinkUUID, Email: "bridge-" + b.IP})
		}
		// …и сами пользователи, если в подписке выдаются прямые ссылки
		if routing.DirectExitLinks {
			users, err := s.userClients()
			if err != nil {
				return jsonError(c, http.StatusInternalServerError, "DB error")
			}
			resp.Clients = append(resp.Clients, users...)
		}
	}

	action, err := s.takeAction(node)
	if err != nil {
		return jsonError(c, http.StatusInternalServerError, "Ошибка выдачи действия")
	}
	resp.Action = action
	if node.Type == protocol.RoleExit {
		// Выходная нода видит Telegram — она и пересылает уведомления
		resp.Notify = s.notifyForExit(node)
	}
	return c.JSON(http.StatusOK, resp)
}

// userClients — пользователи, которым сейчас разрешено подключаться
func (s *Server) userClients() ([]protocol.Client, error) {
	var users []models.User
	if err := s.db.Where("status = ?", "active").Find(&users).Error; err != nil {
		return nil, err
	}
	now := s.now()
	out := []protocol.Client{}
	for _, u := range users {
		if u.CanConnect(now) {
			out = append(out, protocol.Client{ID: u.ID, Email: u.ID})
		}
	}
	return out, nil
}

// stats — агент присылает прирост трафика пользователей
func (s *Server) stats(c echo.Context) error {
	var req []protocol.UserTraffic
	if err := c.Bind(&req); err != nil {
		return jsonError(c, http.StatusBadRequest, "bad format")
	}

	node := c.Get(ctxNode).(*models.Node)
	now := s.now()
	reportID := c.Request().Header.Get(protocol.StatsIDHeader)
	if len(reportID) > 64 {
		return jsonError(c, http.StatusBadRequest, "invalid report id")
	}
	err := s.db.Transaction(func(tx *gorm.DB) error {
		// Агент отправляет следующий пакет только после подтверждения предыдущего.
		// Старые агенты продолжают работать без заголовка.
		if reportID != "" {
			result := tx.Model(&models.Node{}).
				Where("ip = ? AND (last_stats_id IS NULL OR last_stats_id <> ?)", node.IP, reportID).
				UpdateColumn("last_stats_id", reportID)
			if result.Error != nil || result.RowsAffected == 0 {
				return result.Error
			}
		}
		for _, st := range req {
			if st.Up < 0 || st.Down < 0 || (st.Up == 0 && st.Down == 0) {
				continue
			}
			if err := recordTraffic(tx, now, st.Email, node.IP, st.Up, st.Down); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return jsonError(c, http.StatusInternalServerError, "DB error")
	}
	return c.String(http.StatusOK, "OK")
}
