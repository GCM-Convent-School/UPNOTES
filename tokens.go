package main

// API tokens: created and revoked in the admin panel, stored only as SHA-256 hashes.

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const tokensSchema = `
CREATE TABLE IF NOT EXISTS api_tokens(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL,
  token_hash TEXT NOT NULL UNIQUE,
  prefix TEXT NOT NULL,
  scope TEXT NOT NULL DEFAULT 'read',
  created TEXT NOT NULL,
  created_by INTEGER NOT NULL DEFAULT 0,
  last_used TEXT NOT NULL DEFAULT '',
  expires TEXT NOT NULL DEFAULT ''
);`

const (
	tokenPrefix = "upn_"
	maxTokens   = 50
	scopeRead   = "read"
	scopeWrite  = "write" // includes read
)

// A token made by a teacher stops working as soon as that admin account is gone.
const liveToken = `(t.created_by=0 OR EXISTS(SELECT 1 FROM users u WHERE u.id=t.created_by AND u.role='admin'))`

type APIToken struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Prefix    string `json:"prefix"`
	Scope     string `json:"scope"`
	Created   string `json:"created"`
	CreatedBy string `json:"created_by"`
	LastUsed  string `json:"last_used"`
	Expires   string `json:"expires"`
}

func requestKey(r *http.Request) string {
	if k := r.Header.Get("X-API-Key"); k != "" {
		return k
	}
	k, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return k
}

// tokenScope checks a key against the admin-panel tokens and the API_KEYS from .env (read only).
func (a *App) tokenScope(key string) (string, bool) {
	if key == "" || len(key) > 200 {
		return "", false
	}
	var id int64
	var scope, used string
	err := a.db.QueryRow(`SELECT t.id,t.scope,t.last_used FROM api_tokens t WHERE t.token_hash=? AND (t.expires='' OR t.expires>?) AND `+liveToken,
		tokenHash(key), now()).Scan(&id, &scope, &used)
	if err == nil {
		if used < time.Now().UTC().Add(-time.Minute).Format(time.RFC3339) {
			a.db.Exec(`UPDATE api_tokens SET last_used=? WHERE id=?`, now(), id)
		}
		return scope, true
	}
	got := sha256.Sum256([]byte(key))
	ok := false
	for _, want := range a.cfg.APIKeys {
		w := sha256.Sum256([]byte(want))
		if want != "" && subtle.ConstantTimeCompare(got[:], w[:]) == 1 {
			ok = true
		}
	}
	return scopeRead, ok
}

// ---------- admin panel: manage tokens (admin sign-in only, an API token cannot mint tokens) ----------

func (a *App) adminListTokens(w http.ResponseWriter, r *http.Request) {
	if !a.adminOK(w, r) {
		return
	}
	rows, err := a.db.Query(`SELECT t.id,t.name,t.prefix,t.scope,t.created,
 COALESCE((SELECT u.name FROM users u WHERE u.id=t.created_by),'main admin'),t.last_used,t.expires
 FROM api_tokens t WHERE ` + liveToken + ` ORDER BY t.id DESC`)
	if err != nil {
		jerr(w, 500, "database error")
		return
	}
	defer rows.Close()
	out := []APIToken{}
	for rows.Next() {
		var t APIToken
		if rows.Scan(&t.ID, &t.Name, &t.Prefix, &t.Scope, &t.Created, &t.CreatedBy, &t.LastUsed, &t.Expires) == nil {
			out = append(out, t)
		}
	}
	writeJSON(w, 200, map[string]any{"items": out})
}

func (a *App) adminCreateToken(w http.ResponseWriter, r *http.Request) {
	if !a.adminOK(w, r) {
		return
	}
	var in struct {
		Name, Scope string
		Days        int // 0 = never expires
	}
	if !readJSON(w, r, &in, 1024) {
		return
	}
	name := cleanText(in.Name, 60)
	switch {
	case utf8.RuneCountInString(name) < 2:
		jerr(w, 400, "give the token a name, e.g. the app that will use it")
		return
	case in.Scope != scopeRead && in.Scope != scopeWrite:
		jerr(w, 400, "scope must be read or write")
		return
	case in.Days < 0 || in.Days > 3650:
		jerr(w, 400, "expiry must be between 0 and 3650 days")
		return
	}
	var n int
	a.db.QueryRow(`SELECT COUNT(*) FROM api_tokens t WHERE ` + liveToken).Scan(&n)
	if n >= maxTokens {
		jerr(w, 409, "too many tokens, revoke one you no longer use")
		return
	}
	var by int64
	if u := a.staffSession(r); u != nil && !a.adminAuth(r) {
		by = u.ID
	}
	exp := ""
	if in.Days > 0 {
		exp = time.Now().UTC().AddDate(0, 0, in.Days).Format(time.RFC3339)
	}
	tok := tokenPrefix + base64.RawURLEncoding.EncodeToString(randomBytes(32))
	res, err := a.db.Exec(`INSERT INTO api_tokens(name,token_hash,prefix,scope,created,created_by,expires) VALUES(?,?,?,?,?,?,?)`,
		name, tokenHash(tok), tok[:len(tokenPrefix)+6], in.Scope, now(), by, exp)
	if err != nil {
		jerr(w, 500, "database error")
		return
	}
	id, _ := res.LastInsertId()
	writeJSON(w, 201, map[string]any{"id": id, "token": tok}) // the only time the token is shown
}

func (a *App) adminRevokeToken(w http.ResponseWriter, r *http.Request) {
	if !a.adminOK(w, r) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		jerr(w, 400, "bad id")
		return
	}
	if _, err := a.db.Exec(`DELETE FROM api_tokens WHERE id=?`, id); err != nil {
		jerr(w, 500, "database error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
