package main

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// ---------- schema (added to the main schema at startup) ----------

const accountsSchema = `
CREATE TABLE IF NOT EXISTS users(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  username TEXT NOT NULL UNIQUE COLLATE NOCASE,
  name TEXT NOT NULL,
  class_name TEXT NOT NULL DEFAULT '',
  pw_salt BLOB NOT NULL,
  pw_hash BLOB NOT NULL,
  created TEXT NOT NULL,
  last_seen TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS sessions(
  token_hash TEXT PRIMARY KEY,
  user_id INTEGER NOT NULL,
  expires TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_sessions_user ON sessions(user_id);
CREATE TABLE IF NOT EXISTS progress(
  user_id INTEGER NOT NULL,
  file_id TEXT NOT NULL,
  page INTEGER NOT NULL DEFAULT 0,
  pages INTEGER NOT NULL DEFAULT 0,
  done INTEGER NOT NULL DEFAULT 0,
  name TEXT NOT NULL DEFAULT '',
  updated TEXT NOT NULL,
  PRIMARY KEY(user_id,file_id)
);
CREATE TABLE IF NOT EXISTS overrides(file_id TEXT PRIMARY KEY, class_name TEXT NOT NULL DEFAULT '', subject TEXT NOT NULL DEFAULT '', material TEXT NOT NULL DEFAULT '', name TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS drive_uploads(file_id TEXT PRIMARY KEY, created TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS id_alias(old_id TEXT PRIMARY KEY, new_id TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS settings(key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS note_types(key TEXT PRIMARY KEY, label TEXT NOT NULL, pos INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS chapters(class_name TEXT NOT NULL, subject TEXT NOT NULL, chapter TEXT NOT NULL, PRIMARY KEY(class_name,subject,chapter));
CREATE TABLE IF NOT EXISTS catalog(class_name TEXT NOT NULL, subject TEXT NOT NULL DEFAULT '', PRIMARY KEY(class_name,subject));
CREATE TABLE IF NOT EXISTS notices(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  title TEXT NOT NULL,
  body TEXT NOT NULL,
  pinned INTEGER NOT NULL DEFAULT 0,
  created TEXT NOT NULL,
  expires TEXT NOT NULL DEFAULT ''
);`

const (
	cookieName  = "updoc_session"
	sessionDays = 30
	pbkdf2Iter  = 310000
)

type User struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Name     string `json:"name"`
	Class    string `json:"class"`
	Role     string `json:"role"`
}

type Notice struct {
	ID      int64  `json:"id"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	Pinned  bool   `json:"pinned"`
	Created string `json:"created"`
	Expires string `json:"expires"`
}

var usernameRe = regexp.MustCompile(`^[a-z0-9._-]{3,30}$`)

// ---------- passwords & sessions ----------

func hashPassword(pw string, salt []byte) ([]byte, error) {
	return pbkdf2.Key(sha256.New, pw, salt, pbkdf2Iter, 32)
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

func tokenHash(tok string) string {
	s := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(s[:])
}

func (d *DB) createUser(username, name, class, password string) (int64, error) {
	salt := randomBytes(16)
	h, err := hashPassword(password, salt)
	if err != nil {
		return 0, err
	}
	res, err := d.Exec(`INSERT INTO users(username,name,class_name,pw_salt,pw_hash,created) VALUES(?,?,?,?,?,?)`,
		username, name, class, salt, h, now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (d *DB) checkLogin(username, password string) (*User, bool) {
	var u User
	var salt, hash []byte
	err := d.QueryRow(`SELECT id,username,name,class_name,role,pw_salt,pw_hash FROM users WHERE username=? OR (phone<>'' AND phone=?) LIMIT 1`, username, normPhone(username)).
		Scan(&u.ID, &u.Username, &u.Name, &u.Class, &u.Role, &salt, &hash)
	if err != nil { // unknown user: still spend the same time so usernames can't be probed
		hashPassword(password, make([]byte, 16))
		return nil, false
	}
	got, err := hashPassword(password, salt)
	if err != nil || subtle.ConstantTimeCompare(got, hash) != 1 {
		return nil, false
	}
	return &u, true
}

func (d *DB) newSession(userID int64) (string, time.Time, error) {
	tok := base64.RawURLEncoding.EncodeToString(randomBytes(32))
	exp := time.Now().UTC().Add(sessionDays * 24 * time.Hour)
	d.Exec(`DELETE FROM sessions WHERE expires<?`, now())
	_, err := d.Exec(`INSERT INTO sessions(token_hash,user_id,expires) VALUES(?,?,?)`, tokenHash(tok), userID, exp.Format(time.RFC3339))
	return tok, exp, err
}

func (a *App) isHTTPS(r *http.Request) bool {
	return r.TLS != nil || (a.cfg.TrustProxy && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"))
}

func (a *App) setSessionCookie(w http.ResponseWriter, r *http.Request, tok string, exp time.Time) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: tok, Path: "/", Expires: exp, HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: a.isHTTPS(r)})
}

func (a *App) currentUser(r *http.Request) *User {
	c, err := r.Cookie(cookieName)
	if err != nil || len(c.Value) > 100 {
		return nil
	}
	var u User
	var exp, seen string
	err = a.db.QueryRow(`SELECT u.id,u.username,u.name,u.class_name,u.role,s.expires,u.last_seen FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.token_hash=?`,
		tokenHash(c.Value)).Scan(&u.ID, &u.Username, &u.Name, &u.Class, &u.Role, &exp, &seen)
	if err != nil || exp < now() {
		return nil
	}
	if seen == "" || seen < time.Now().UTC().Add(-10*time.Minute).Format(time.RFC3339) {
		a.db.Exec(`UPDATE users SET last_seen=? WHERE id=?`, now(), u.ID)
	}
	return &u
}

func (a *App) authed(h func(http.ResponseWriter, *http.Request, *User)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := a.currentUser(r)
		if u == nil {
			jerr(w, 401, "please sign in")
			return
		}
		h(w, r, u)
	}
}

// readJSON accepts only JSON bodies (a cross-site form cannot send one, which blocks CSRF) and caps the size.
func readJSON(w http.ResponseWriter, r *http.Request, v any, max int64) bool {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		jerr(w, 415, "JSON body required")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, max)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		jerr(w, 400, "invalid request")
		return false
	}
	return true
}

func cleanText(s string, max int) string {
	s = strings.TrimSpace(cleanName(s))
	if utf8.RuneCountInString(s) > max {
		s = string([]rune(s)[:max])
	}
	return s
}

// ---------- auth handlers ----------

func (a *App) tooMany(w http.ResponseWriter, key string) bool {
	if ok, _, reset := a.authLimits.allow(key); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(max(int(time.Until(reset).Seconds())+1, 1)))
		jerr(w, 429, "too many attempts, please wait a minute")
		return true
	}
	return false
}

func (a *App) register(w http.ResponseWriter, r *http.Request) {
	if a.tooMany(w, "reg:"+a.clientIP(r)) {
		return
	}
	var in struct{ Name, Username, Password, Class string }
	if !readJSON(w, r, &in, 4096) {
		return
	}
	name, class := cleanText(in.Name, 60), cleanText(in.Class, 30)
	username := strings.ToLower(strings.TrimSpace(in.Username))
	switch {
	case utf8.RuneCountInString(name) < 2:
		jerr(w, 400, "please enter your full name")
		return
	case !usernameRe.MatchString(username) || allDigits(username):
		jerr(w, 400, "username must be 3–30 letters, numbers, dots, dashes or underscores, with at least one letter")
		return
	case len(in.Password) < 6 || len(in.Password) > 100:
		jerr(w, 400, "password must be at least 6 characters")
		return
	}
	id, err := a.db.createUser(username, name, class, in.Password)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			jerr(w, 409, "that username is already taken")
		} else {
			jerr(w, 500, "could not create the account")
		}
		return
	}
	tok, exp, err := a.db.newSession(id)
	if err != nil {
		jerr(w, 500, "could not sign in")
		return
	}
	a.setSessionCookie(w, r, tok, exp)
	writeJSON(w, 201, map[string]any{"user": User{ID: id, Username: username, Name: name, Class: class}})
}

func (a *App) login(w http.ResponseWriter, r *http.Request) {
	var in struct{ Username, Password string }
	if !readJSON(w, r, &in, 2048) {
		return
	}
	username := strings.ToLower(strings.TrimSpace(in.Username))
	if a.tooMany(w, "login-ip:"+a.clientIP(r)) || a.tooMany(w, "login-user:"+username) {
		return
	}
	u, ok := a.db.checkLogin(username, in.Password)
	if !ok {
		jerr(w, 401, "wrong username or password")
		return
	}
	if u.Role == "admin" { // admins use a mobile OTP, never a password
		jerr(w, 403, "Admin accounts sign in with a mobile OTP on the admin page (/admin).")
		return
	}
	tok, exp, err := a.db.newSession(u.ID)
	if err != nil {
		jerr(w, 500, "could not sign in")
		return
	}
	a.setSessionCookie(w, r, tok, exp)
	writeJSON(w, 200, map[string]any{"user": u})
}

func (a *App) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		a.db.Exec(`DELETE FROM sessions WHERE token_hash=?`, tokenHash(c.Value))
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: a.isHTTPS(r)})
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) me(w http.ResponseWriter, r *http.Request) {
	u := a.currentUser(r)
	if u == nil {
		writeJSON(w, 200, map[string]any{"user": nil})
		return
	}
	writeJSON(w, 200, map[string]any{"user": u})
}

func (a *App) changePassword(w http.ResponseWriter, r *http.Request, u *User) {
	var in struct{ Old, New string }
	if !readJSON(w, r, &in, 2048) || a.tooMany(w, "pw:"+strconv.FormatInt(u.ID, 10)) {
		return
	}
	if len(in.New) < 6 || len(in.New) > 100 {
		jerr(w, 400, "new password must be at least 6 characters")
		return
	}
	if _, ok := a.db.checkLogin(u.Username, in.Old); !ok {
		jerr(w, 403, "current password is wrong")
		return
	}
	if err := a.db.setPassword(u.ID, in.New); err != nil {
		jerr(w, 500, "could not change the password")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (d *DB) setPassword(id int64, pw string) error {
	salt := randomBytes(16)
	h, err := hashPassword(pw, salt)
	if err != nil {
		return err
	}
	_, err = d.Exec(`UPDATE users SET pw_salt=?,pw_hash=? WHERE id=?`, salt, h, id)
	return err
}

// ---------- reading progress (per signed-in student) ----------

func (a *App) getProgress(w http.ResponseWriter, r *http.Request, u *User) {
	out := map[string]map[string]any{}
	rows, err := a.db.Query(`SELECT file_id,page,pages,done,name,updated FROM progress WHERE user_id=? ORDER BY updated DESC LIMIT 1000`, u.ID)
	if err != nil {
		jerr(w, 500, "database error")
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, upd string
		var p, n, d int
		if rows.Scan(&id, &p, &n, &d, &name, &upd) != nil {
			continue
		}
		t, _ := time.Parse(time.RFC3339, upd)
		out[id] = map[string]any{"p": p, "n": n, "d": d == 1, "name": name, "t": t.UnixMilli()}
	}
	writeJSON(w, 200, map[string]any{"items": out})
}

func (a *App) putProgress(w http.ResponseWriter, r *http.Request, u *User) {
	id := r.PathValue("id")
	if !idRe.MatchString(id) {
		jerr(w, 400, "bad id")
		return
	}
	var in struct{ P, N int }
	if !readJSON(w, r, &in, 512) {
		return
	}
	if in.N < 1 || in.N > 100000 || in.P < 0 || in.P > in.N {
		jerr(w, 400, "invalid progress")
		return
	}
	n, err := a.db.getNode(id)
	if err != nil || n.IsFolder {
		jerr(w, 404, "file not found")
		return
	}
	done := 0
	if in.P >= in.N {
		done = 1
	}
	_, err = a.db.Exec(`INSERT INTO progress(user_id,file_id,page,pages,done,name,updated) VALUES(?,?,?,?,?,?,?)
 ON CONFLICT(user_id,file_id) DO UPDATE SET page=excluded.page,pages=excluded.pages,done=MAX(progress.done,excluded.done),name=excluded.name,updated=excluded.updated`,
		u.ID, id, in.P, in.N, done, strings.TrimSuffix(n.Name, ".pdf"), now())
	if err != nil {
		jerr(w, 500, "database error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------- notice board ----------

func (d *DB) listNotices(includeExpired bool, limit int) ([]Notice, error) {
	q := `SELECT id,title,body,pinned,created,expires FROM notices`
	args := []any{}
	if !includeExpired {
		q += ` WHERE expires='' OR expires>?`
		args = append(args, now())
	}
	q += ` ORDER BY pinned DESC,created DESC,id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Notice{}
	for rows.Next() {
		var n Notice
		var p int
		if err := rows.Scan(&n.ID, &n.Title, &n.Body, &p, &n.Created, &n.Expires); err != nil {
			return nil, err
		}
		n.Pinned = p == 1
		out = append(out, n)
	}
	return out, rows.Err()
}

func (a *App) publicNotices(w http.ResponseWriter, r *http.Request) {
	ns, err := a.db.listNotices(false, 50)
	if err != nil {
		jerr(w, 500, "database error")
		return
	}
	writeJSON(w, 200, map[string]any{"items": ns})
}

func (a *App) adminListNotices(w http.ResponseWriter, r *http.Request) {
	if !a.adminOK(w, r) {
		return
	}
	ns, err := a.db.listNotices(true, 200)
	if err != nil {
		jerr(w, 500, "database error")
		return
	}
	writeJSON(w, 200, map[string]any{"items": ns})
}

func (a *App) adminAddNotice(w http.ResponseWriter, r *http.Request) {
	if a.adminOK(w, r) {
		a.addNotice(w, r)
	}
}

func (a *App) addNotice(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Title, Body, Expires string
		Pinned               bool
	}
	if !readJSON(w, r, &in, 16384) {
		return
	}
	title := cleanText(in.Title, 120)
	body := strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || r >= 32 && r != 127 {
			return r
		}
		return -1
	}, in.Body))
	if utf8.RuneCountInString(body) > 2000 {
		body = string([]rune(body)[:2000])
	}
	if title == "" || body == "" {
		jerr(w, 400, "title and message are required")
		return
	}
	exp := ""
	if e := strings.TrimSpace(in.Expires); e != "" {
		t, err := time.Parse("2006-01-02", e)
		if err != nil {
			jerr(w, 400, "expiry must be a date like 2026-12-31")
			return
		}
		exp = t.Add(24*time.Hour - time.Second).Format(time.RFC3339)
	}
	pin := 0
	if in.Pinned {
		pin = 1
	}
	res, err := a.db.Exec(`INSERT INTO notices(title,body,pinned,created,expires) VALUES(?,?,?,?,?)`, title, body, pin, now(), exp)
	if err != nil {
		jerr(w, 500, "database error")
		return
	}
	id, _ := res.LastInsertId()
	writeJSON(w, 201, map[string]any{"id": id})
}

func (a *App) adminDeleteNotice(w http.ResponseWriter, r *http.Request) {
	if a.adminOK(w, r) {
		a.deleteNotice(w, r)
	}
}

func (a *App) deleteNotice(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		jerr(w, 400, "bad id")
		return
	}
	a.db.Exec(`DELETE FROM notices WHERE id=?`, id)
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) adminPinNotice(w http.ResponseWriter, r *http.Request) {
	if a.adminOK(w, r) {
		a.pinNotice(w, r)
	}
}

func (a *App) pinNotice(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		jerr(w, 400, "bad id")
		return
	}
	var in struct{ Pinned bool }
	if !readJSON(w, r, &in, 256) {
		return
	}
	p := 0
	if in.Pinned {
		p = 1
	}
	a.db.Exec(`UPDATE notices SET pinned=? WHERE id=?`, p, id)
	w.WriteHeader(http.StatusNoContent)
}

// ---------- admin: students ----------

func (a *App) adminStudents(w http.ResponseWriter, r *http.Request) {
	if !a.adminOK(w, r) {
		return
	}
	rows, err := a.db.Query(`SELECT u.id,u.username,u.name,u.class_name,u.created,u.last_seen,
 (SELECT COUNT(*) FROM progress p WHERE p.user_id=u.id AND p.done=1) FROM users u WHERE u.role='student' ORDER BY u.created DESC LIMIT 1000`)
	if err != nil {
		jerr(w, 500, "database error")
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id int64
		var un, name, cls, created, seen string
		var done int
		if rows.Scan(&id, &un, &name, &cls, &created, &seen, &done) == nil {
			out = append(out, map[string]any{"id": id, "username": un, "name": name, "class": cls, "created": created, "last_seen": seen, "completed": done})
		}
	}
	writeJSON(w, 200, map[string]any{"items": out})
}

func (a *App) adminResetPassword(w http.ResponseWriter, r *http.Request) {
	if !a.adminOK(w, r) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		jerr(w, 400, "bad id")
		return
	}
	const alphabet = "abcdefghjkmnpqrstuvwxyz23456789"
	b := randomBytes(8)
	pw := make([]byte, len(b))
	for i, x := range b {
		pw[i] = alphabet[int(x)%len(alphabet)]
	}
	var exists int
	if err := a.db.QueryRow(`SELECT COUNT(*) FROM users WHERE id=? AND role='student'`, id).Scan(&exists); err != nil || exists == 0 {
		jerr(w, 404, "student not found")
		return
	}
	if err := a.db.setPassword(id, string(pw)); err != nil {
		jerr(w, 500, "database error")
		return
	}
	a.db.Exec(`DELETE FROM sessions WHERE user_id=?`, id)
	writeJSON(w, 200, map[string]string{"password": string(pw)})
}

func (a *App) adminDeleteStudent(w http.ResponseWriter, r *http.Request) {
	if !a.adminOK(w, r) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		jerr(w, 400, "bad id")
		return
	}
	var exists int
	if err := a.db.QueryRow(`SELECT COUNT(*) FROM users WHERE id=? AND role='student'`, id).Scan(&exists); err != nil || exists == 0 {
		jerr(w, 404, "student not found")
		return
	}
	a.db.Exec(`DELETE FROM progress WHERE user_id=?`, id)
	a.db.Exec(`DELETE FROM sessions WHERE user_id=?`, id)
	a.db.Exec(`DELETE FROM users WHERE id=? AND role='student'`, id)
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) adminMe(w http.ResponseWriter, r *http.Request) {
	if u := a.staffSession(r); u != nil {
		writeJSON(w, 200, map[string]any{"user": u, "token": false})
		return
	}
	if a.adminAuth(r) {
		writeJSON(w, 200, map[string]any{"user": nil, "token": true})
		return
	}
	jerr(w, 401, "please sign in as admin")
}
