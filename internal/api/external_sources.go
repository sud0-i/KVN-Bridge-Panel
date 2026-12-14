package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"github.com/sud0-i/KVN-Bridge-Panel/internal/models"
	"github.com/sud0-i/KVN-Bridge-Panel/internal/xray"
	"gorm.io/gorm"
)

const externalKey = "external_sources"
const externalSourceLimit = 8
const externalSelectedLimit = 16
const externalProbeBatch = 32

type externalRequest struct {
	URL       string `json:"url"`
	UserAgent string `json:"user_agent"`
	HWID      string `json:"hwid"`
	OS        string `json:"os"`
	OSVersion string `json:"os_version"`
	Model     string `json:"model"`
}

type externalSource struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Request     externalRequest   `json:"request"`
	All         bool              `json:"all"`
	Selected    []string          `json:"selected"`
	Allow       string            `json:"allow_keywords"`
	Deny        string            `json:"deny_keywords"`
	Profiles    []externalProfile `json:"profiles"`
	AttemptedAt time.Time         `json:"attempted_at"`
	FetchedAt   time.Time         `json:"fetched_at"`
	Error       string            `json:"error,omitempty"`
}

func sourceIndex(sources []externalSource, id string) int {
	return slices.IndexFunc(sources, func(x externalSource) bool { return x.ID == id })
}

func (s *Server) externalSources() ([]externalSource, error) {
	list := []externalSource{}
	var row models.Setting
	err := s.db.First(&row, "key = ?", externalKey).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return list, nil
	}
	if err != nil {
		return nil, err
	}
	err = json.Unmarshal([]byte(row.Value), &list)
	return list, err
}

func (s *Server) editExternalSources(edit func(*[]externalSource) error) error {
	s.externalMu.Lock()
	defer s.externalMu.Unlock()
	list, err := s.externalSources()
	if err != nil {
		return err
	}
	if err := edit(&list); err != nil {
		return err
	}
	data, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return s.db.Save(&models.Setting{Key: externalKey, Value: string(data)}).Error
}

func externalResponse(c echo.Context, obj any) error {
	c.Response().Header().Set(echo.HeaderCacheControl, "no-store")
	return c.JSON(http.StatusOK, obj)
}

func safeExternalSource(src externalSource) map[string]any {
	host := ""
	if u, err := externalURL(src.Request.URL); err == nil {
		host = u.Host
	}
	profiles := make([]map[string]any, 0, len(src.Profiles))
	for _, p := range src.Profiles {
		address := ""
		if u, err := url.Parse(p.Link); err == nil {
			address = u.Hostname()
		}
		profiles = append(profiles, map[string]any{
			"id": p.ID, "name": p.Name, "address": address, "healthy": p.Healthy, "checked_at": p.CheckedAt,
		})
	}
	cfg := src.Request
	cfg.URL, cfg.HWID = "", ""
	return map[string]any{
		"id": src.ID, "name": src.Name, "all": src.All, "selected": src.Selected, "request": cfg,
		"allow_keywords": src.Allow, "deny_keywords": src.Deny,
		"host": host, "has_hwid": src.Request.HWID != "", "profiles": profiles,
		"fetched_at": src.FetchedAt, "attempted_at": src.AttemptedAt, "error": src.Error,
	}
}

func (s *Server) listExternalSources(c echo.Context) error {
	list, err := s.externalSources()
	if err != nil {
		return jsonError(c, http.StatusInternalServerError, "Ошибка чтения источников")
	}
	out := make([]map[string]any, 0, len(list))
	for _, src := range list {
		out = append(out, safeExternalSource(src))
	}
	return externalResponse(c, out)
}

func (s *Server) saveExternalSource(c echo.Context) error {
	var req struct {
		Name       string          `json:"name"`
		Request    externalRequest `json:"request"`
		RemoveHWID bool            `json:"remove_hwid"`
		All        bool            `json:"all"`
		Selected   []string        `json:"selected"`
		Allow      *string         `json:"allow_keywords"`
		Deny       *string         `json:"deny_keywords"`
	}
	if err := c.Bind(&req); err != nil {
		return jsonError(c, http.StatusBadRequest, "Некорректные данные источника")
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 160 || len(req.Selected) > externalSelectedLimit || len(req.Request.URL) > 4096 {
		return jsonError(c, http.StatusBadRequest, "Укажите имя и выберите до 16 серверов")
	}
	for _, filter := range []*string{req.Allow, req.Deny} {
		if filter != nil && (len(*filter) > 1024 || strings.ContainsRune(*filter, 0)) {
			return jsonError(c, http.StatusBadRequest, "Список ключевых слов слишком длинный или содержит недопустимый символ")
		}
	}
	for _, h := range []string{req.Request.UserAgent, req.Request.HWID, req.Request.OS, req.Request.OSVersion, req.Request.Model} {
		if len(h) > 256 || strings.ContainsAny(h, "\r\n\x00") {
			return jsonError(c, http.StatusBadRequest, "Некорректное значение HTTP-заголовка")
		}
	}
	var result externalSource
	err := s.editExternalSources(func(list *[]externalSource) error {
		index := sourceIndex(*list, c.Param("id"))
		if c.Param("id") != "" && index < 0 {
			return echo.NewHTTPError(http.StatusNotFound, "Источник не найден")
		}
		if index < 0 {
			if len(*list) >= externalSourceLimit {
				return echo.NewHTTPError(http.StatusBadRequest, "Можно добавить до 8 источников")
			}
			result.ID = uuid.NewString()
		} else {
			result = (*list)[index]
			if req.Request.URL == "" {
				req.Request.URL = result.Request.URL
			}
			if req.Request.HWID == "" && !req.RemoveHWID {
				req.Request.HWID = result.Request.HWID
			}
		}
		if req.RemoveHWID {
			req.Request.HWID = ""
		}
		if _, err := externalURL(req.Request.URL); err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "Укажите HTTPS-ссылку на внешний источник")
		}
		for _, id := range req.Selected {
			if !slices.Contains(result.Selected, id) && !slices.ContainsFunc(result.Profiles, func(p externalProfile) bool { return p.ID == id }) {
				return echo.NewHTTPError(http.StatusBadRequest, "Список серверов изменился. Обновите карточку источника")
			}
		}
		if result.Request.URL != req.Request.URL {
			result.Profiles = nil
			result.FetchedAt = time.Time{}
		}
		if req.Allow != nil {
			result.Allow = strings.TrimSpace(*req.Allow)
		}
		if req.Deny != nil {
			result.Deny = strings.TrimSpace(*req.Deny)
		}
		if result.Request != req.Request {
			result.AttemptedAt, result.Error = time.Time{}, ""
		}
		result.Name, result.Request, result.All, result.Selected = req.Name, req.Request, req.All, req.Selected
		if index < 0 {
			*list = append(*list, result)
		} else {
			(*list)[index] = result
		}
		return nil
	})
	if err != nil {
		return externalAPIError(c, err)
	}
	return externalResponse(c, safeExternalSource(result))
}

func externalAPIError(c echo.Context, err error) error {
	var e *echo.HTTPError
	if errors.As(err, &e) {
		msg, _ := e.Message.(string)
		return jsonError(c, e.Code, msg)
	}
	return jsonError(c, http.StatusInternalServerError, "Ошибка сохранения источника")
}

func (s *Server) deleteExternalSource(c echo.Context) error {
	err := s.editExternalSources(func(list *[]externalSource) error {
		if at := sourceIndex(*list, c.Param("id")); at >= 0 {
			*list = slices.Delete(*list, at, at+1)
		}
		return nil
	})
	if err != nil {
		return externalAPIError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

func (s *Server) externalUserSources(c echo.Context) error {
	user, err := s.findUser(c.Param("id"))
	if err != nil {
		return userLookupError(c, err)
	}
	list, err := s.externalSources()
	if err != nil {
		return externalAPIError(c, err)
	}
	if c.Request().Method == http.MethodPut {
		var req struct {
			IDs []string `json:"ids"`
		}
		if err := c.Bind(&req); err != nil || len(req.IDs) > externalSourceLimit {
			return jsonError(c, http.StatusBadRequest, "Некорректный список источников")
		}
		for _, id := range req.IDs {
			if sourceIndex(list, id) < 0 {
				return jsonError(c, http.StatusBadRequest, "Источник не найден")
			}
		}
		raw, _ := json.Marshal(req.IDs)
		if err := s.db.Model(&models.User{}).Where("id = ?", user.ID).Update("external_sources", string(raw)).Error; err != nil {
			return externalAPIError(c, err)
		}
		user.ExternalSources = string(raw)
	}
	ids := userExternalIDs(user.ExternalSources)
	out := make([]map[string]any, 0, len(list))
	for _, src := range list {
		out = append(out, map[string]any{"id": src.ID, "name": src.Name, "all": src.All, "personal": slices.Contains(ids, src.ID)})
	}
	return externalResponse(c, out)
}

func userExternalIDs(raw string) []string {
	var ids []string
	_ = json.Unmarshal([]byte(raw), &ids)
	return ids
}

func externalKeywords(raw string) []string {
	words := []string{}
	for _, field := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == '\n' }) {
		if word := strings.ToLower(strings.TrimSpace(field)); word != "" {
			words = append(words, word)
		}
	}
	return words
}

func externalProfileSelector(src externalSource) func(externalProfile) bool {
	allow, deny := externalKeywords(src.Allow), externalKeywords(src.Deny)
	return func(profile externalProfile) bool {
		if len(src.Selected) != 0 && !slices.Contains(src.Selected, profile.ID) {
			return false
		}
		if len(allow)+len(deny) == 0 {
			return true
		}
		targets := []string{strings.ToLower(profile.Name)}
		if u, err := url.Parse(profile.Link); err == nil {
			targets = append(targets, strings.ToLower(u.Hostname()))
		}
		matches := func(word string) bool {
			return slices.ContainsFunc(targets, func(target string) bool { return strings.Contains(target, word) })
		}
		return !slices.ContainsFunc(deny, matches) && (len(allow) == 0 || slices.ContainsFunc(allow, matches))
	}
}

func externalProfilesForUser(list []externalSource, userIDs []string) []externalProfile {
	var out []externalProfile
	seen := map[string]bool{}
	for _, src := range list {
		if !src.All && !slices.Contains(userIDs, src.ID) {
			continue
		}
		selected := externalProfileSelector(src)
		for _, p := range src.Profiles {
			if !p.Healthy || !selected(p) {
				continue
			}
			authenticatedEndpoint := p.Link
			if cut := strings.IndexByte(authenticatedEndpoint, '#'); cut >= 0 {
				authenticatedEndpoint = authenticatedEndpoint[:cut]
			}
			if !seen[authenticatedEndpoint] {
				seen[authenticatedEndpoint] = true
				out = append(out, p)
			}
		}
	}
	return out
}

func (s *Server) refreshExternalSource(ctx context.Context, src externalSource) error {
	if _, running := s.externalJobs.LoadOrStore(src.ID, struct{}{}); running {
		return nil
	}
	defer s.externalJobs.Delete(src.ID)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	body, result := fetchExternal(ctx, src.Request)
	var profiles []externalProfile
	if result == nil {
		profiles, result = parseExternalProfiles(body)
	}
	if err := ctx.Err(); errors.Is(err, context.Canceled) {
		return err
	}
	return s.editExternalSources(func(list *[]externalSource) error {
		idx := sourceIndex(*list, src.ID)
		if idx < 0 || (*list)[idx].Request != src.Request {
			return nil
		}
		current := &(*list)[idx]
		current.AttemptedAt = s.now()
		if result != nil {
			current.Error = result.Error()
			return nil
		}
		previous := make(map[string]externalProfile, len(current.Profiles))
		for _, p := range current.Profiles {
			previous[p.ID] = p
		}
		for i, p := range profiles {
			if old, ok := previous[p.ID]; ok && strings.SplitN(old.Link, "#", 2)[0] == strings.SplitN(p.Link, "#", 2)[0] {
				profiles[i].CheckedAt, profiles[i].Healthy, profiles[i].Failures = old.CheckedAt, old.Healthy, old.Failures
			}
		}
		// Keep explicit selections if their servers disappear. Turning the last
		// missing selection into an empty list would publish the whole source.
		current.Profiles, current.FetchedAt, current.Error = profiles, current.AttemptedAt, ""
		return nil
	})
}

func (s *Server) manualExternalRefresh(c echo.Context) error {
	list, err := s.externalSources()
	if err != nil {
		return externalAPIError(c, err)
	}
	at := sourceIndex(list, c.Param("id"))
	if at < 0 {
		return jsonError(c, http.StatusNotFound, "Источник не найден")
	}
	if err := s.refreshExternalSource(c.Request().Context(), list[at]); err != nil {
		return externalAPIError(c, err)
	}
	return s.listExternalSources(c)
}

func (s *Server) RunExternalSources(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		s.checkExternalSources(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (s *Server) checkExternalSources(ctx context.Context) {
	list, err := s.externalSources()
	if err != nil {
		return
	}
	for _, src := range list {
		if ctx.Err() == nil && s.now().Sub(src.AttemptedAt) >= 30*time.Minute {
			_ = s.refreshExternalSource(ctx, src)
		}
	}
	list, err = s.externalSources()
	if err != nil {
		return
	}
	type task struct {
		source  string
		profile externalProfile
	}
	type result struct {
		task
		healthy bool
	}
	tasks := []task{}
	for _, src := range list {
		selected := externalProfileSelector(src)
		for _, p := range src.Profiles {
			if selected(p) && s.now().Sub(p.CheckedAt) >= 5*time.Minute {
				tasks = append(tasks, task{src.ID, p})
			}
		}
	}
	// Older and never-tested profiles get a turn across fetch cycles. Bound
	// each batch now that an empty selection can match a full subscription.
	slices.SortStableFunc(tasks, func(a, b task) int { return a.profile.CheckedAt.Compare(b.profile.CheckedAt) })
	tasks = tasks[:min(externalProbeBatch, len(tasks))]
	if len(tasks) == 0 {
		return
	}
	work := make(chan task)
	results := make(chan result, len(tasks))
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for job := range work {
				if ctx.Err() == nil {
					results <- result{job, checkExternalProfile(ctx, job.profile)}
				}
			}
		})
	}
	for _, task := range tasks {
		work <- task
	}
	close(work)
	wg.Wait()
	close(results)
	if len(results) == 0 || ctx.Err() != nil {
		return
	}
	_ = s.editExternalSources(func(list *[]externalSource) error {
		for r := range results {
			at := sourceIndex(*list, r.source)
			if at >= 0 {
				recordExternalHealth(&(*list)[at], r.profile, r.healthy, s.now())
			}
		}
		return nil
	})
}

func checkExternalProfile(ctx context.Context, profile externalProfile) bool {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	u, err := externalVLESS(profile.Link)
	if err == nil {
		ips, _ := externalResolve(ctx, u.Hostname())
		for _, ip := range ips {
			attempt, stop := context.WithTimeout(ctx, 5*time.Second)
			body, err := xray.ProbeProfile(attempt, "kvn-probe-xray", externalOutbound(u, ip, true, ""), "https://api64.ipify.org/")
			stop()
			addr, ipErr := netip.ParseAddr(strings.TrimSpace(string(body)))
			if err == nil && ipErr == nil && externalIP(addr) {
				return true
			}
			if ctx.Err() != nil {
				break
			}
		}
	}
	return false
}

func recordExternalHealth(src *externalSource, profile externalProfile, healthy bool, now time.Time) {
	selected := externalProfileSelector(*src)
	for i, p := range src.Profiles {
		if p.ID != profile.ID || p.Link != profile.Link || !selected(p) {
			continue
		}
		p.CheckedAt = now
		if healthy {
			p.Healthy, p.Failures = true, 0
		} else {
			p.Failures = min(p.Failures+1, 3)
			p.Healthy = p.Healthy && p.Failures < 3
		}
		src.Profiles[i] = p
		return
	}
}
