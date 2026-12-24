package main

import (
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------- JSON shapes for the public API ----------

type APIItem struct {
	ID            string  `json:"id"`
	Type          string  `json:"type"` // "file" or "folder"
	Name          string  `json:"name"`
	Title         string  `json:"title"`
	ParentID      string  `json:"parent_id"`
	Path          string  `json:"path"`
	Class         string  `json:"class"`
	Subject       string  `json:"subject"`
	Material      *string `json:"material"`
	MaterialLabel *string `json:"material_label"`
	SizeBytes     *int64  `json:"size_bytes"`
	ModifiedAt    *string `json:"modified_at"`
	Views         *int    `json:"views"`
	Downloads     *int    `json:"downloads"`
	ItemCount     *int    `json:"item_count"`
	ViewURL       *string `json:"view_url"`
	DownloadURL   *string `json:"download_url"`
	Year          *int    `json:"year"`
	Difficulty    *string `json:"difficulty"`
	Author        *string `json:"author"`
}

type pageMeta struct {
	Page       int `json:"page"`
	Limit      int `json:"limit"`
	Total      int `json:"total"`
	TotalPages int `json:"total_pages"`
}

func safeHost(h string) string {
	if h == "" || strings.ContainsAny(h, "/\\?#@ \t\r\n") {
		return ""
	}
	return h
}

func (a *App) baseURL(r *http.Request) string {
	if a.cfg.BaseURL != "" {
		return a.cfg.BaseURL
	}
	scheme := "http"
	if r.TLS != nil || (a.cfg.TrustProxy && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")) {
		scheme = "https"
	}
	if host := safeHost(r.Host); host != "" {
		return scheme + "://" + host
	}
	return ""
}

func (a *App) toItem(r *http.Request, n Node) APIItem {
	it := APIItem{ID: n.ID, Type: "file", Name: n.Name, Title: strings.TrimSuffix(n.Name, ".pdf"), ParentID: n.ParentID, Path: n.Path, Class: n.Class, Subject: n.Subject}
	if n.IsFolder {
		it.Type = "folder"
		it.ItemCount = &n.Children
		return it
	}
	base := a.baseURL(r)
	mat, label := n.Material, typeLabel(n.Material)
	view, dl := base+"/files/"+n.ID+"/view", base+"/files/"+n.ID+"/download"
	it.Material, it.MaterialLabel = &mat, &label
	it.SizeBytes, it.Views, it.Downloads = &n.Size, &n.Views, &n.Downloads
	if n.Year != 0 {
		it.Year = &n.Year
	}
	if n.Difficulty != "" {
		it.Difficulty = &n.Difficulty
	}
	if n.Author != "" {
		it.Author = &n.Author
	}
	if n.Modified != "" {
		it.ModifiedAt = &n.Modified
	}
	it.ViewURL, it.DownloadURL = &view, &dl
	return it
}

func (a *App) toItems(r *http.Request, ns []Node) []APIItem {
	out := make([]APIItem, 0, len(ns))
	for _, n := range ns {
		out = append(out, a.toItem(r, n))
	}
	return out
}

func apiOK(w http.ResponseWriter, data any, meta *pageMeta) {
	m := map[string]any{"data": data}
	if meta != nil {
		m["meta"] = meta
	}
	writeJSON(w, 200, m)
}

func apiErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

func intParam(r *http.Request, key string, def, min, max int) int {
	v, err := strconv.Atoi(r.URL.Query().Get(key))
	if err != nil || v < min {
		return def
	}
	if v > max {
		return max
	}
	return v
}

func paging(r *http.Request) (page, limit int) {
	return intParam(r, "page", 1, 1, 1000000), intParam(r, "limit", 20, 1, 100)
}

func newMeta(page, limit, total int) *pageMeta {
	return &pageMeta{Page: page, Limit: limit, Total: total, TotalPages: (total + limit - 1) / limit}
}

func validSort(s string) string {
	if s == "new" || s == "popular" || s == "name" {
		return s
	}
	return "name"
}

// ---------- middleware: CORS, API key, rate limit ----------

type limiter struct {
	mu   sync.Mutex
	max  int
	wins map[string]*struct {
		n     int
		reset time.Time
	}
}

func newLimiter(max int) *limiter {
	return &limiter{max: max, wins: map[string]*struct {
		n     int
		reset time.Time
	}{}}
}

func (l *limiter) allow(key string) (ok bool, remaining int, reset time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if len(l.wins) > 10000 {
		for k, w := range l.wins {
			if now.After(w.reset) {
				delete(l.wins, k)
			}
		}
	}
	w := l.wins[key]
	if w == nil || now.After(w.reset) {
		w = &struct {
			n     int
			reset time.Time
		}{0, now.Add(time.Minute)}
		l.wins[key] = w
	}
	w.n++
	return w.n <= l.max, max(l.max-w.n, 0), w.reset
}

func (a *App) clientIP(r *http.Request) string {
	if a.cfg.TrustProxy {
		if xf := r.Header.Get("X-Forwarded-For"); xf != "" {
			parts := strings.Split(xf, ",")
			for i := len(parts) - 1; i >= 0; i-- {
				ip := strings.TrimSpace(parts[i])
				if net.ParseIP(ip) != nil {
					return ip
				}
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// v1 wraps a handler with token auth and rate limiting. scope is "" (public), scopeRead or scopeWrite.
func (a *App) v1(h http.HandlerFunc, scope string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := "ip:" + a.clientIP(r)
		if scope != "" {
			k := requestKey(r)
			have, ok := a.tokenScope(k)
			if !ok {
				if a.limits != nil {
					if allowed, _, reset := a.limits.allow("authfail:" + a.clientIP(r)); !allowed {
						w.Header().Set("Retry-After", strconv.Itoa(max(int(time.Until(reset).Seconds())+1, 1)))
						apiErr(w, 429, "rate_limited", "too many failed attempts, slow down")
						return
					}
				}
				time.Sleep(300 * time.Millisecond)
				apiErr(w, 401, "unauthorized", "missing, invalid or expired API token (send X-API-Key header)")
				return
			}
			if scope == scopeWrite && have != scopeWrite {
				apiErr(w, 403, "forbidden", "this token is read-only, create a read & write token in the admin panel")
				return
			}
			s := sha256.Sum256([]byte(k))
			id = "key:" + hex.EncodeToString(s[:6])
		}
		if a.limits != nil {
			ok, rem, reset := a.limits.allow(id)
			w.Header().Set("X-RateLimit-Limit", strconv.Itoa(a.cfg.RateLimit))
			w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(rem))
			if !ok {
				w.Header().Set("Retry-After", strconv.Itoa(max(int(time.Until(reset).Seconds())+1, 1)))
				apiErr(w, 429, "rate_limited", "too many requests, slow down")
				return
			}
		}
		h(w, r)
	}
}

// cors allows the other application's origin(s) to call the API and fetch PDFs from a browser.
func (a *App) cors(next http.Handler) http.Handler {
	allowed := map[string]bool{}
	star := false
	for _, o := range strings.Split(a.cfg.CORSOrigin, ",") {
		if o = strings.TrimRight(strings.TrimSpace(o), "/"); o == "*" {
			star = true
		} else if o != "" {
			allowed[o] = true
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v1/") || strings.HasPrefix(r.URL.Path, "/files/") {
			if !star && len(allowed) > 0 {
				w.Header().Add("Vary", "Origin")
			}
			origin := r.Header.Get("Origin")
			if origin != "" {
				if star || allowed[origin] {
					h := w.Header()
					if star {
						h.Set("Access-Control-Allow-Origin", "*")
					} else {
						h.Set("Access-Control-Allow-Origin", origin)
					}
					h.Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
					h.Set("Access-Control-Allow-Headers", "X-API-Key, Authorization, Content-Type, X-Admin-Token, Range")
					h.Set("Access-Control-Expose-Headers", "Content-Disposition, Content-Length, Content-Range, X-RateLimit-Remaining, Retry-After")
					h.Set("Access-Control-Max-Age", "600")
				}
				if r.Method == http.MethodOptions {
					w.WriteHeader(http.StatusNoContent)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// ---------- handlers ----------

func (a *App) registerV1(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/health", a.v1(a.v1Health, ""))
	mux.HandleFunc("GET /api/v1/openapi.json", a.v1OpenAPI)
	mux.HandleFunc("GET /api/docs", func(w http.ResponseWriter, r *http.Request) { a.page(w, r, "api-docs.html") })
	mux.HandleFunc("GET /api/v1/stats", a.v1(a.v1Stats, scopeRead))
	mux.HandleFunc("GET /api/v1/material-types", a.v1(a.v1Types, scopeRead))
	mux.HandleFunc("GET /api/v1/folders/{id}", a.v1(a.v1Folder, scopeRead))
	mux.HandleFunc("GET /api/v1/filters", a.v1(a.v1Filters, scopeRead))
	mux.HandleFunc("GET /api/v1/files", a.v1(a.v1Files, scopeRead))
	mux.HandleFunc("GET /api/v1/files/{id}", a.v1(a.v1File, scopeRead))
	mux.HandleFunc("GET /api/v1/export", a.v1(a.v1Export, scopeRead))
	mux.HandleFunc("POST /api/v1/files/{id}/view", a.v1(a.v1CountView, scopeRead))
	mux.HandleFunc("GET /api/v1/trending", a.v1(a.v1Trending, scopeRead))
	mux.HandleFunc("GET /api/v1/recent", a.v1(a.v1Recent, scopeRead))
	mux.HandleFunc("GET /api/v1/notices", a.v1(a.v1Notices, scopeRead))
	mux.HandleFunc("POST /api/v1/sync", a.v1(a.v1Sync, scopeRead))
	mux.HandleFunc("GET /api/v1/sync", a.v1(a.v1SyncStatus, scopeRead))
	a.registerV1Write(mux)
}

func (a *App) v1Health(w http.ResponseWriter, r *http.Request) {
	apiOK(w, map[string]any{"status": "ok", "time": now()}, nil)
}

func (a *App) v1OpenAPI(w http.ResponseWriter, r *http.Request) {
	b, err := fsReadFile(a.static, "openapi.json")
	if err != nil {
		apiErr(w, 404, "not_found", "spec missing")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Write(b)
}

func (a *App) v1Stats(w http.ResponseWriter, r *http.Request) {
	files, folders := a.db.totals()
	var last any
	if h := a.db.syncHistory(1); len(h) > 0 {
		last = map[string]string{"finished_at": h[0].Finished, "status": h[0].Status}
	}
	apiOK(w, map[string]any{"files": files, "folders": folders, "by_material": a.db.materialCounts(),
		"last_sync": last, "syncing": a.syncer.Running()}, nil)
}

func (a *App) v1Types(w http.ResponseWriter, r *http.Request) {
	counts := a.db.materialCounts()
	out := []map[string]any{}
	for _, t := range typeList() {
		out = append(out, map[string]any{"id": t.Key, "label": t.Label, "count": counts[t.Key]})
	}
	apiOK(w, out, nil)
}

func (a *App) v1Folder(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id != "root" && !idRe.MatchString(id) {
		apiErr(w, 400, "bad_request", "invalid id")
		return
	}
	node, err := a.db.getNode(id)
	if err != nil || !node.IsFolder {
		apiErr(w, 404, "not_found", "folder not found")
		return
	}
	page, limit := paging(r)
	typ := validType(r.URL.Query().Get("type"))
	all, err := a.db.browse(id, "", "name")
	if err != nil {
		apiErr(w, 500, "internal", "database error")
		return
	}
	folders := []Node{}
	for _, n := range all {
		if n.IsFolder {
			folders = append(folders, n)
		}
	}
	files, total, err := a.db.listFiles(ListOpts{Type: typ, Folder: id, Sort: validSort(r.URL.Query().Get("sort")), Limit: limit, Offset: (page - 1) * limit})
	if err != nil {
		apiErr(w, 500, "internal", "database error")
		return
	}
	apiOK(w, map[string]any{
		"folder":      a.toItem(r, node),
		"breadcrumbs": a.db.breadcrumbs(id),
		"folders":     a.toItems(r, folders),
		"files":       a.toItems(r, files),
	}, newMeta(page, limit, total))
}

func (a *App) v1Files(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, limit := paging(r)
	folder := q.Get("folder")
	if folder != "" && !idRe.MatchString(folder) {
		apiErr(w, 400, "bad_request", "invalid folder id")
		return
	}
	qs := truncateUTF8(q.Get("q"), 100)
	o := filterOpts(r)
	o.Q, o.Folder, o.Sort, o.Limit, o.Offset = qs, folder, validSort(q.Get("sort")), limit, (page-1)*limit
	items, total, err := a.db.listFiles(o)
	if err != nil {
		apiErr(w, 500, "internal", "database error")
		return
	}
	apiOK(w, a.toItems(r, items), newMeta(page, limit, total))
}

func (a *App) v1File(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !idRe.MatchString(id) {
		apiErr(w, 400, "bad_request", "invalid id")
		return
	}
	n, err := a.db.getNode(id)
	if err != nil {
		apiErr(w, 404, "not_found", "not found")
		return
	}
	apiOK(w, map[string]any{"item": a.toItem(r, n), "breadcrumbs": a.db.breadcrumbs(n.ParentID)}, nil)
}

func (a *App) v1CountView(w http.ResponseWriter, r *http.Request) {
	if id := r.PathValue("id"); idRe.MatchString(id) {
		a.db.bump(id, "views")
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) v1Trending(w http.ResponseWriter, r *http.Request) {
	ns, err := a.db.trending(intParam(r, "limit", 10, 1, 50))
	if err != nil {
		apiErr(w, 500, "internal", "database error")
		return
	}
	apiOK(w, a.toItems(r, ns), nil)
}

func (a *App) v1Recent(w http.ResponseWriter, r *http.Request) {
	ns, err := a.db.recent(intParam(r, "limit", 10, 1, 50))
	if err != nil {
		apiErr(w, 500, "internal", "database error")
		return
	}
	apiOK(w, a.toItems(r, ns), nil)
}

// canSync: a write token, or a read token together with the ADMIN_TOKEN.
func (a *App) canSync(r *http.Request) bool {
	if scope, ok := a.tokenScope(requestKey(r)); ok && scope == scopeWrite {
		return true
	}
	return a.adminAuth(r)
}

func (a *App) v1Sync(w http.ResponseWriter, r *http.Request) {
	if !a.canSync(r) {
		time.Sleep(500 * time.Millisecond)
		apiErr(w, 403, "forbidden", "a read & write token is required")
		return
	}
	if !a.syncer.Start("api") {
		apiErr(w, 409, "conflict", "a sync is already running")
		return
	}
	writeJSON(w, 202, map[string]any{"data": map[string]string{"message": "sync started"}})
}

func (a *App) v1SyncStatus(w http.ResponseWriter, r *http.Request) {
	h := a.db.syncHistory(5)
	if !a.canSync(r) { // hide error details from read-only callers
		for i := range h {
			h[i].Message = ""
		}
	}
	apiOK(w, map[string]any{"syncing": a.syncer.Running(), "interval_minutes": int(a.cfg.Interval.Minutes()), "history": h}, nil)
}

// v1Filters lists the dropdown options (classes, subjects, types, dates) with counts for the current filters.
func (a *App) v1Filters(w http.ResponseWriter, r *http.Request) {
	apiOK(w, a.db.facets(filterOpts(r)), nil)
}

func (a *App) v1Notices(w http.ResponseWriter, r *http.Request) {
	ns, err := a.db.listNotices(false, 50)
	if err != nil {
		apiErr(w, 500, "internal", "database error")
		return
	}
	apiOK(w, ns, nil)
}
