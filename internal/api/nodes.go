package api

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"github.com/sud0-i/KVN-Bridge-Panel/internal/models"
	"github.com/sud0-i/KVN-Bridge-Panel/internal/protocol"
	"github.com/sud0-i/KVN-Bridge-Panel/internal/runner"
	"golang.org/x/crypto/curve25519"
	"gorm.io/gorm"
)

const selfStealTarget = "127.0.0.1:9444"
const localCDNConflict = "CDN недоступен: локальный Caddy занимает порт 8443. Перенесите Caddy на другой локальный порт."

func cdnPortAvailable(node models.Node) bool {
	if !node.IsLocalBridge() {
		return true
	}
	_, port, _ := net.SplitHostPort(node.RealityDest)
	return port != strconv.Itoa(protocol.CDNPort)
}

var hostnameRe = regexp.MustCompile(`^([a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)+[a-zA-Z]{2,63}$`)

func (s *Server) listNodes(c echo.Context) error {
	var nodes []models.Node
	if err := s.db.Order("created_at").Find(&nodes).Error; err != nil {
		return jsonError(c, http.StatusInternalServerError, "Ошибка БД")
	}
	// В панели показываем реальное состояние: давно не выходившая на связь нода — офлайн
	clusterVersion := s.loadRouting().XrayVersion
	for i := range nodes {
		nodes[i].IsOnline = s.isAlive(nodes[i])
		nodes[i].EffectiveXrayVersion = effectiveXrayVersion(nodes[i], clusterVersion)
		if nodes[i].CDNDomain != "" && !cdnPortAvailable(nodes[i]) && nodes[i].ConfigError == "" {
			nodes[i].ConfigError = localCDNConflict
		}
	}
	return c.JSON(http.StatusOK, nodes)
}

func (s *Server) isAlive(n models.Node) bool {
	return n.IsOnline && s.now().Sub(n.LastSeen) < NodeAliveTimeout
}

// aliveNodes — ноды заданной роли, синхронизировавшиеся недавно
// cascadeExits — выходные ноды для моста: все, что хоть раз вышли на связь с текущими ключами.
// Упавшие отсеивает сам Xray (observatory), а если упали все — мост блокирует трафик,
// а не выпускает его со своего IP. Ноды, ещё не вышедшие на связь (деплой идёт или упал),
// не считаются: неудачно добавленная нода не должна отключать VPN.
// Нет ни одной такой ноды — одиночный режим: мост выпускает трафик сам.
func (s *Server) cascadeExits() ([]models.Node, error) {
	var nodes []models.Node
	err := s.db.Where("type = ? AND is_online = ?", protocol.RoleExit, true).Order("created_at").Find(&nodes).Error
	return nodes, err
}

func (s *Server) aliveNodes(role string) ([]models.Node, error) {
	var nodes []models.Node
	err := s.db.Where("type = ? AND is_online = ? AND last_seen > ?", role, true, s.now().Add(-NodeAliveTimeout)).
		Order("created_at").Find(&nodes).Error
	return nodes, err
}

// Добавить и развернуть новую ноду
func (s *Server) createNode(c echo.Context) error {
	var req struct {
		IP              string `json:"ip"`
		Type            string `json:"type"`     // "bridge" или "exit"
		Password        string `json:"password"` // Пароль не храним в БД, используем только для Ansible!
		SNI             string `json:"sni"`      // необязательно
		SelfStealDomain string `json:"self_steal_domain"`
		SSHPort         int    `json:"ssh_port"`
		SSHViaBridge    string `json:"ssh_via_bridge"`
		WarpTransit     bool   `json:"warp_transit"`
		Domain          string `json:"domain"` // необязательно, для ссылок подписки
	}
	if err := c.Bind(&req); err != nil {
		return jsonError(c, http.StatusBadRequest, "Неверный формат")
	}

	ip := net.ParseIP(strings.TrimSpace(req.IP))
	if ip == nil {
		return jsonError(c, http.StatusBadRequest, "Некорректный IP-адрес")
	}
	if req.Type != protocol.RoleBridge && req.Type != protocol.RoleExit {
		return jsonError(c, http.StatusBadRequest, "Неизвестная роль ноды")
	}
	if req.Password == "" {
		return jsonError(c, http.StatusBadRequest, "Нужен root-пароль сервера")
	}
	sni := strings.TrimSpace(req.SNI)
	if sni == "" {
		sni = s.cfg.DefaultSNI
	}
	selfStealDomain := strings.ToLower(strings.TrimSpace(req.SelfStealDomain))
	dest := ""
	if selfStealDomain != "" {
		if !validSelfStealDomain(selfStealDomain) {
			return jsonError(c, http.StatusBadRequest, "Укажите корректный домен своего сайта")
		}
		sni, dest = selfStealDomain, selfStealTarget
	}
	if !hostnameRe.MatchString(sni) {
		return jsonError(c, http.StatusBadRequest, "Некорректный SNI")
	}
	domain := strings.TrimSpace(req.Domain)
	if domain != "" && !hostnameRe.MatchString(domain) {
		return jsonError(c, http.StatusBadRequest, "Некорректный домен")
	}

	via := strings.TrimSpace(req.SSHViaBridge)
	sshRoute, err := s.nodeSSHRoute(ip.String(), req.SSHPort, via)
	if err != nil {
		return jsonError(c, http.StatusBadRequest, err.Error())
	}
	warpTransit := req.WarpTransit && req.Type == protocol.RoleBridge
	newNode, secrets, err := CreateNode(s.db, NodeSpec{
		IP:              ip.String(),
		Role:            req.Type,
		SNI:             sni,
		Domain:          domain,
		Dest:            dest,
		SelfStealDomain: selfStealDomain,
		SSHPort:         req.SSHPort,
		SSHViaBridge:    via,
		WarpTransit:     warpTransit,
	})
	if errors.Is(err, ErrNodeExists) {
		return jsonError(c, http.StatusConflict, "Нода с таким IP уже есть")
	}
	if err != nil {
		return jsonError(c, http.StatusInternalServerError, "Ошибка создания ноды")
	}

	// Приватный ключ и токен уходят только на саму ноду, в БД Мастера их нет
	s.deploy(runner.DeployParams{
		IP:              newNode.IP,
		Role:            newNode.Type,
		RootPassword:    req.Password,
		PrivateKey:      secrets.PrivateKey,
		NodeToken:       secrets.Token,
		MasterURL:       s.cfg.MasterURL,
		SelfStealDomain: newNode.SelfStealDomain,
		SelfStealPage:   s.publicSiteSettings(newNode),
		SSH:             sshRoute,
		WarpTransit:     warpTransit,
	})

	return c.JSON(http.StatusAccepted, map[string]string{
		"message": "Установка запущена! Это займет 2-3 минуты.",
		"ip":      newNode.IP,
	})
}

// NodeSpec — параметры новой ноды
type NodeSpec struct {
	IP              string
	Role            string
	SNI             string
	Domain          string
	LocalBridge     bool
	SelfStealDomain string
	SSHPort         int
	SSHViaBridge    string
	WarpTransit     bool
	// Dest — куда Reality отправляет посторонние подключения (по умолчанию SNI:443)
	Dest string
	// Xver — версия PROXY protocol для Dest (0 — выключен)
	Xver int
}

// NodeSecrets — то, что знает только сама нода
type NodeSecrets struct {
	PrivateKey string
	Token      string
}

var ErrNodeExists = errors.New("нода с таким IP уже есть")

// CreateNode генерирует ключи и токен ноды и сохраняет её в БД.
// Приватный ключ и токен в БД не попадают — их нужно сразу передать на ноду.
func CreateNode(db *gorm.DB, spec NodeSpec) (models.Node, NodeSecrets, error) {
	var exists int64
	if err := db.Model(&models.Node{}).Where("ip = ? OR ipv6 = ?", spec.IP, spec.IP).Count(&exists).Error; err != nil {
		return models.Node{}, NodeSecrets{}, err
	}
	if exists > 0 {
		return models.Node{}, NodeSecrets{}, ErrNodeExists
	}

	secrets, err := newSecrets()
	if err != nil {
		return models.Node{}, NodeSecrets{}, err
	}

	node := models.Node{
		IP:              spec.IP,
		Type:            spec.Role,
		Domain:          spec.Domain,
		SNI:             spec.SNI,
		LocalBridge:     spec.LocalBridge,
		SelfStealDomain: spec.SelfStealDomain,
		SSHPort:         spec.SSHPort,
		SSHViaBridge:    spec.SSHViaBridge,
		WarpTransit:     spec.WarpTransit,
		RealityDest:     spec.Dest,
		RealityXver:     spec.Xver,
		PubKey:          secrets.pubKey,
		SID:             secrets.sid,
		LinkUUID:        uuid.NewString(),
		XHTTPPath:       newXHTTPPath(),
		TokenHash:       hashToken(secrets.Token),
		IsOnline:        false, // Онлайн нода станет после первой синхронизации агента
	}
	if err := db.Create(&node).Error; err != nil {
		return models.Node{}, NodeSecrets{}, err
	}
	return node, secrets.NodeSecrets, nil
}

// updateNode меняет настройки ноды без переустановки (сейчас — SNI).
// Нода подхватит изменения при следующей синхронизации, ссылки в подписке обновятся сами.
func (s *Server) updateNode(c echo.Context) error {
	var node models.Node
	if err := s.db.First(&node, "ip = ?", c.Param("ip")).Error; err != nil {
		return jsonError(c, http.StatusNotFound, "Нода не найдена")
	}
	// Меняется только то, что передано: {"sni": …}, {"label": …}, {"cdn": …}
	var req struct {
		SNI          *string `json:"sni"`
		Label        *string `json:"label"`
		IPv6         *string `json:"ipv6"`
		PublishIPv6  *bool   `json:"publish_ipv6"`
		CascadeIPv6  *bool   `json:"cascade_ipv6"`
		DirectFamily *string `json:"direct_family"`
		CDN          *string `json:"cdn"`
		WarpTransit  *bool   `json:"warp_transit"`
		Hy2PublicTLS *bool   `json:"hy2_public_tls"`
	}
	if err := c.Bind(&req); err != nil {
		return jsonError(c, http.StatusBadRequest, "Неверный формат")
	}
	updates := map[string]any{}
	if req.IPv6 != nil {
		addr := strings.TrimSpace(*req.IPv6)
		if addr != "" {
			ip, err := netip.ParseAddr(addr)
			if err != nil || !ip.Is6() || ip.Is4In6() || ip.Zone() != "" || !ip.IsGlobalUnicast() || ip.IsPrivate() || strings.Contains(node.IP, ":") {
				return jsonError(c, http.StatusBadRequest, "Укажите публичный IPv6 без порта и префикса для IPv4-ноды")
			}
			addr = ip.String()
			var count int64
			if err := s.db.Model(&models.Node{}).Where("ip <> ? AND (ip = ? OR ipv6 = ?)", node.IP, addr, addr).Count(&count).Error; err != nil {
				return jsonError(c, http.StatusInternalServerError, "DB error")
			}
			if count > 0 {
				return jsonError(c, http.StatusConflict, "IPv6 уже используется другой нодой")
			}
		}
		node.IPv6 = addr
		updates["ipv6"] = addr
		if addr == "" {
			updates["publish_ipv6"] = false
		}
	}
	if req.PublishIPv6 != nil {
		if *req.PublishIPv6 && node.IPv6 == "" {
			return jsonError(c, http.StatusBadRequest, "Для профилей нужен IPv6")
		}
		updates["publish_ipv6"] = *req.PublishIPv6
	}
	if req.CascadeIPv6 != nil {
		if node.Type != protocol.RoleBridge {
			return jsonError(c, http.StatusBadRequest, "Выбор адреса выхода доступен на мосту")
		}
		updates["cascade_ipv6"] = *req.CascadeIPv6
	}
	if req.DirectFamily != nil {
		switch *req.DirectFamily {
		case "", "ipv4", "ipv6":
			updates["direct_family"] = *req.DirectFamily
		default:
			return jsonError(c, http.StatusBadRequest, "Неизвестный приоритет IP")
		}
	}
	if req.SNI != nil {
		sni := strings.TrimSpace(*req.SNI)
		if !hostnameRe.MatchString(sni) {
			return jsonError(c, http.StatusBadRequest, "Некорректный SNI")
		}
		if node.RealityDest != "" {
			return jsonError(c, http.StatusBadRequest, "SNI привязан к собственному сайту REALITY")
		}
		// Старая ошибка проверки SNI больше не актуальна — нода перепроверит новый
		updates["sni"], updates["sni_error"] = sni, ""
	}
	if req.Label != nil {
		label := strings.TrimSpace(*req.Label)
		if len([]rune(label)) > 40 || strings.ContainsFunc(label, unicode.IsControl) {
			return jsonError(c, http.StatusBadRequest, "Подпись: до 40 символов, без переводов строк")
		}
		updates["label"] = label
	}
	if req.CDN != nil {
		cdn := strings.ToLower(strings.TrimSpace(*req.CDN))
		if cdn != "" && !hostnameRe.MatchString(cdn) {
			return jsonError(c, http.StatusBadRequest, "CDN-домен — имя вида cdn.example.com")
		}
		if cdn != "" && !cdnPortAvailable(node) {
			return jsonError(c, http.StatusBadRequest, localCDNConflict)
		}
		updates["cdn_domain"] = cdn
	}
	if req.WarpTransit != nil {
		if node.Type != protocol.RoleBridge {
			return jsonError(c, http.StatusBadRequest, "Резерв WARP доступен для моста")
		}
		updates["warp_transit"] = *req.WarpTransit
	}
	if req.Hy2PublicTLS != nil {
		if *req.Hy2PublicTLS && hy2ManagedDomain(node) == "" {
			return jsonError(c, http.StatusBadRequest, "Для доверенного сертификата Hysteria 2 нужен свой домен с Caddy")
		}
		updates["hy2_public_tls"] = *req.Hy2PublicTLS
	}
	if len(updates) == 0 {
		return jsonError(c, http.StatusBadRequest, "Нечего менять")
	}
	if err := s.db.Model(&node).Updates(updates).Error; err != nil {
		return jsonError(c, http.StatusInternalServerError, "DB error")
	}
	return c.NoContent(http.StatusNoContent)
}

// redeployNode переустанавливает ноду на том же сервере: новые ключи и токен,
// те же IP, роль и SNI. Удобно, если деплой упал или сервер переустановили.
func (s *Server) redeployNode(c echo.Context) error {
	var node models.Node
	if err := s.db.First(&node, "ip = ?", c.Param("ip")).Error; err != nil {
		return jsonError(c, http.StatusNotFound, "Нода не найдена")
	}
	if node.IsLocalBridge() {
		return jsonError(c, http.StatusBadRequest, "Мост на сервере Мастера переустанавливается через install.sh")
	}
	var req struct {
		Password     string  `json:"password"`
		SSHPort      *int    `json:"ssh_port"`
		SSHViaBridge *string `json:"ssh_via_bridge"`
		WarpTransit  *bool   `json:"warp_transit"`
	}
	if err := c.Bind(&req); err != nil {
		return jsonError(c, http.StatusBadRequest, "Неверный формат")
	}
	if req.SSHPort != nil {
		node.SSHPort = *req.SSHPort
	}
	if req.SSHViaBridge != nil {
		node.SSHViaBridge = strings.TrimSpace(*req.SSHViaBridge)
	}
	if req.WarpTransit != nil && node.Type == protocol.RoleBridge {
		node.WarpTransit = *req.WarpTransit
	}
	sshRoute, err := s.nodeSSHRoute(node.IP, node.SSHPort, node.SSHViaBridge)
	if err != nil {
		return jsonError(c, http.StatusBadRequest, err.Error())
	}
	// Без пароля — по ключу мастера, если он уже стоит на ноде
	keyFile := ""
	if req.Password == "" {
		if !hasPanelKey(node) {
			return jsonError(c, http.StatusBadRequest, "Нужен root-пароль сервера")
		}
		if _, _, err := s.sshKey.load(); err != nil {
			return jsonError(c, http.StatusInternalServerError, "Ключ мастера: "+err.Error())
		}
		keyFile = s.sshKey.path
	}

	secrets, err := newSecrets()
	if err != nil {
		return jsonError(c, http.StatusInternalServerError, "Ошибка генерации ключей")
	}
	err = s.db.Model(&node).Updates(map[string]any{
		"pub_key":        secrets.pubKey,
		"s_id":           secrets.sid,
		"token_hash":     hashToken(secrets.Token),
		"is_online":      false,
		"last_seen":      time.Time{},
		"ssh_port":       node.SSHPort,
		"ssh_via_bridge": node.SSHViaBridge,
		"warp_transit":   node.WarpTransit,
		"config_error":   "",
		"sni_error":      "",
		"warp_error":     "",
	}).Error
	if err == nil && req.Password != "" {
		// С паролем обычно переустанавливают после переустановки ОС — у сервера новый
		// SSH-ключ: забываем старый, а состояние ключей узнаем от нового агента
		err = s.db.Model(&node).Updates(map[string]any{"ssh_host_key": "", "ssh_state": ""}).Error
	}
	if err != nil {
		return jsonError(c, http.StatusInternalServerError, "DB error")
	}

	s.deploy(runner.DeployParams{
		IP:              node.IP,
		Role:            node.Type,
		RootPassword:    req.Password,
		KeyFile:         keyFile,
		PrivateKey:      secrets.PrivateKey,
		NodeToken:       secrets.Token,
		MasterURL:       s.cfg.MasterURL,
		SelfStealDomain: node.SelfStealDomain,
		SelfStealCDN:    node.CDNDomain,
		SelfStealPage:   s.publicSiteSettings(node),
		SSH:             sshRoute,
		WarpTransit:     node.WarpTransit,
	})
	return c.JSON(http.StatusAccepted, map[string]string{"message": "Переустановка запущена", "ip": node.IP})
}

// nodeSecrets — ключи Reality и токен агента для новой (пере)установки ноды
type nodeSecrets struct {
	NodeSecrets
	pubKey string
	sid    string
}

func newSecrets() (nodeSecrets, error) {
	pub, priv, sid, err := generateRealityKeys()
	if err != nil {
		return nodeSecrets{}, err
	}
	token, err := randomHex(32)
	if err != nil {
		return nodeSecrets{}, err
	}
	return nodeSecrets{NodeSecrets: NodeSecrets{PrivateKey: priv, Token: token}, pubKey: pub, sid: sid}, nil
}

func (s *Server) deleteNode(c echo.Context) error {
	res := s.db.Where("ip = ?", c.Param("ip")).Delete(&models.Node{})
	if res.Error != nil {
		return jsonError(c, http.StatusInternalServerError, "DB error")
	}
	if res.RowsAffected == 0 {
		return jsonError(c, http.StatusNotFound, "Нода не найдена")
	}
	return c.NoContent(http.StatusNoContent)
}

// generateRealityKeys создаёт пару ключей x25519 и Short ID для Reality
func generateRealityKeys() (pubKey, privKey, sid string, err error) {
	var priv [32]byte
	if _, err = rand.Read(priv[:]); err != nil {
		return
	}
	pub, err := curve25519.X25519(priv[:], curve25519.Basepoint)
	if err != nil {
		return
	}

	// Xray использует Base64-URL кодировку без паддинга (символов =)
	pubKey = base64.RawURLEncoding.EncodeToString(pub)
	privKey = base64.RawURLEncoding.EncodeToString(priv[:])
	sid, err = randomHex(8)
	return
}

// newXHTTPPath — случайный путь XHTTP, чтобы его нельзя было угадать снаружи
func newXHTTPPath() string {
	h, err := randomHex(8)
	if err != nil {
		h = uuid.NewString()[:16]
	}
	return "/" + h
}

// EnsureXHTTPPaths выдаёт путь XHTTP нодам, созданным до появления XHTTP
func EnsureXHTTPPaths(db *gorm.DB) error {
	var nodes []models.Node
	if err := db.Where("x_http_path = '' OR x_http_path IS NULL").Find(&nodes).Error; err != nil {
		return err
	}
	for _, n := range nodes {
		if err := db.Model(&models.Node{}).Where("ip = ?", n.IP).Update("x_http_path", newXHTTPPath()).Error; err != nil {
			return err
		}
	}
	return nil
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
