package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// googleState holds the short-lived pieces of the "Connect Google Drive" flow.
type googleState struct {
	mu     sync.Mutex
	states map[string]pendingAuth
	client *http.Client // connected account (read-only Drive access), once signed in
}

type pendingAuth struct {
	email   string
	redir   string
	expires time.Time
}

const googleCookie = "updoc_goauth"

var emailRe = regexp.MustCompile(`^[A-Za-z0-9._%+\-]{1,64}@[A-Za-z0-9.\-]{1,255}\.[A-Za-z]{2,}$`)

// ---------- settings storage ----------

func (d *DB) getSetting(k string) string {
	var v string
	d.QueryRow(`SELECT value FROM settings WHERE key=?`, k).Scan(&v)
	return v
}
func (d *DB) setSetting(k, v string) {
	d.Exec(`INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, k, v)
}
func (d *DB) delSettings(keys ...string) {
	for _, k := range keys {
		d.Exec(`DELETE FROM settings WHERE key=?`, k)
	}
}

// googleCreds returns the OAuth client ID and secret: from .env if set, otherwise the ones pasted into the admin page.
func googleCreds(cfg Config, db *DB) (string, string) {
	if cfg.GoogleID != "" && cfg.GoogleSec != "" {
		return cfg.GoogleID, cfg.GoogleSec
	}
	return db.getSetting("google_client_id"), db.getSetting("google_client_secret")
}

func oauthClientFor(id, sec, refresh string) *http.Client {
	oc := &oauth2.Config{ClientID: id, ClientSecret: sec, Endpoint: google.Endpoint}
	ctx := context.WithValue(context.Background(), oauth2.HTTPClient, &http.Client{Timeout: 3 * time.Minute})
	return oauth2.NewClient(ctx, oc.TokenSource(ctx, &oauth2.Token{RefreshToken: refresh}))
}

// savedGoogleSource rebuilds the Drive source from the connected account stored in the database.
func savedGoogleSource(cfg Config, db *DB) Source {
	rt, folder := db.getSetting("google_refresh"), db.getSetting("google_folder_id")
	id, sec := googleCreds(cfg, db)
	if rt == "" || folder == "" || id == "" || sec == "" {
		return nil
	}
	return &driveSource{client: oauthClientFor(id, sec, rt), root: folder}
}

func (a *App) redirectURI(r *http.Request) string {
	if a.cfg.BaseURL != "" {
		return a.cfg.BaseURL + "/api/admin/google/callback"
	}
	scheme := "http"
	if a.isHTTPS(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host + "/api/admin/google/callback"
}

func (a *App) oauthConfig(r *http.Request) *oauth2.Config {
	id, sec := googleCreds(a.cfg, a.db)
	return &oauth2.Config{ClientID: id, ClientSecret: sec, Endpoint: google.Endpoint,
		RedirectURL: a.redirectURI(r), Scopes: []string{driveWriteScope, "https://www.googleapis.com/auth/userinfo.email"}}
}

// driveClient returns the client of the connected Google account (rebuilt from storage after a restart).
func (a *App) driveClient() *http.Client {
	a.g.mu.Lock()
	defer a.g.mu.Unlock()
	if a.g.client == nil {
		id, sec := googleCreds(a.cfg, a.db)
		if rt := a.db.getSetting("google_refresh"); rt != "" && id != "" && sec != "" {
			a.g.client = oauthClientFor(id, sec, rt)
		}
	}
	return a.g.client
}

// ---------- handlers ----------

func (a *App) googleStatus(w http.ResponseWriter, r *http.Request) {
	if !a.adminOK(w, r) {
		return
	}
	id, sec := googleCreds(a.cfg, a.db)
	writeJSON(w, 200, map[string]any{
		"configured":   id != "" && sec != "",
		"creds_in_env": a.cfg.GoogleID != "" && a.cfg.GoogleSec != "",
		"client_id":    id,
		"redirect_uri": a.redirectURI(r),
		"connected":    a.db.getSetting("google_refresh") != "",
		"email":        a.db.getSetting("google_email"),
		"folder_id":    a.db.getSetting("google_folder_id"),
		"folder_name":  a.db.getSetting("google_folder_name"),
		"can_write":    a.db.getSetting("google_scope") == "rw",
		"upload_to":    map[bool]string{true: "drive", false: "portal"}[a.driveReady()],
		"demo":         a.cfg.Demo,
	})
}

func (a *App) googleConnect(w http.ResponseWriter, r *http.Request) {
	if !a.adminOK(w, r) {
		return
	}
	if id, sec := googleCreds(a.cfg, a.db); id == "" || sec == "" {
		jerr(w, 400, "Google sign-in is not set up yet: paste the Client ID and Client Secret first")
		return
	}
	var in struct{ Email string }
	if !readJSON(w, r, &in, 512) {
		return
	}
	email := strings.TrimSpace(in.Email)
	if !emailRe.MatchString(email) {
		jerr(w, 400, "please enter a valid Gmail address")
		return
	}
	b := make([]byte, 24)
	rand.Read(b)
	state := hex.EncodeToString(b)
	a.g.mu.Lock()
	if a.g.states == nil {
		a.g.states = map[string]pendingAuth{}
	}
	for k, v := range a.g.states {
		if time.Now().After(v.expires) {
			delete(a.g.states, k)
		}
	}
	a.g.states[state] = pendingAuth{email: strings.ToLower(email), redir: a.redirectURI(r), expires: time.Now().Add(10 * time.Minute)}
	a.g.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: googleCookie, Value: state, Path: "/api/admin/google/", MaxAge: 600, HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: a.isHTTPS(r)})
	u := a.oauthConfig(r).AuthCodeURL(state, oauth2.AccessTypeOffline, oauth2.SetAuthURLParam("prompt", "consent"), oauth2.SetAuthURLParam("login_hint", email))
	writeJSON(w, 200, map[string]string{"url": u})
}

func (a *App) googleDone(w http.ResponseWriter, r *http.Request, msg string, ok bool) {
	k := "error"
	if ok {
		k = "ok"
	}
	http.Redirect(w, r, "/admin#google-"+k+"="+url.QueryEscape(msg), http.StatusSeeOther)
}

// googleCallback is where Google sends the browser back. It is protected by the one-time state value
// (created by a signed-in admin) that must match the cookie set in the same browser.
func (a *App) googleCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	c, err := r.Cookie(googleCookie)
	state := q.Get("state")
	a.g.mu.Lock()
	p, found := a.g.states[state]
	delete(a.g.states, state)
	a.g.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: googleCookie, Value: "", Path: "/api/admin/google/", MaxAge: -1, HttpOnly: true})
	if err != nil || state == "" || c.Value != state || !found || time.Now().After(p.expires) {
		a.googleDone(w, r, "That sign-in link expired or was not started here. Please try again.", false)
		return
	}
	if e := q.Get("error"); e != "" {
		a.googleDone(w, r, "Google sign-in was cancelled ("+e+")", false)
		return
	}
	oc := a.oauthConfig(r)
	oc.RedirectURL = p.redir
	ctx := context.WithValue(r.Context(), oauth2.HTTPClient, &http.Client{Timeout: 30 * time.Second})
	tok, err := oc.Exchange(ctx, q.Get("code"))
	if err != nil {
		log.Printf("google exchange: %v", err)
		a.googleDone(w, r, "Google did not accept the sign-in. Check the client ID, secret and redirect address.", false)
		return
	}
	if tok.RefreshToken == "" {
		a.googleDone(w, r, "Google did not give long-term access. Remove the app at myaccount.google.com/permissions and try again.", false)
		return
	}
	resp, err := oc.Client(ctx, tok).Get("https://www.googleapis.com/oauth2/v2/userinfo")
	if err != nil {
		a.googleDone(w, r, "Could not read the Google account.", false)
		return
	}
	defer resp.Body.Close()
	var ui struct {
		Email    string `json:"email"`
		Verified bool   `json:"verified_email"`
	}
	if json.NewDecoder(resp.Body).Decode(&ui) != nil || ui.Email == "" {
		a.googleDone(w, r, "Could not read the Google account.", false)
		return
	}
	if !strings.EqualFold(ui.Email, p.email) {
		a.googleDone(w, r, fmt.Sprintf("You entered %s but signed in as %s. Please sign in with the same Gmail.", p.email, ui.Email), false)
		return
	}
	sameAccount := strings.EqualFold(a.db.getSetting("google_email"), ui.Email)
	a.db.setSetting("google_refresh", tok.RefreshToken)
	a.db.setSetting("google_email", strings.ToLower(ui.Email))
	a.db.setSetting("google_scope", "rw")
	if !sameAccount {
		a.db.delSettings("google_folder_id", "google_folder_name")
	}
	cid, csec := googleCreds(a.cfg, a.db)
	nc := oauthClientFor(cid, csec, tok.RefreshToken)
	a.g.mu.Lock()
	a.g.client = nc
	a.g.mu.Unlock()
	clearFolderCache()
	if fid := a.db.getSetting("google_folder_id"); sameAccount && fid != "" && !a.cfg.Demo {
		a.setSource(&driveSource{client: nc, root: fid})
	}
	a.googleDone(w, r, "Connected "+ui.Email, true)
}

type gfolder struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (a *App) listDriveFolders(ctx context.Context, c *http.Client, q string) ([]gfolder, error) {
	v := url.Values{}
	v.Set("q", q)
	v.Set("fields", "files(id,name)")
	v.Set("orderBy", "name")
	v.Set("pageSize", "200")
	v.Set("supportsAllDrives", "true")
	v.Set("includeItemsFromAllDrives", "true")
	req, _ := http.NewRequestWithContext(ctx, "GET", driveAPI+"?"+v.Encode(), nil)
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, driveError(resp)
	}
	var body struct{ Files []gfolder }
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&body); err != nil {
		return nil, err
	}
	return body.Files, nil
}

func (a *App) googleFolders(w http.ResponseWriter, r *http.Request) {
	if !a.adminOK(w, r) {
		return
	}
	c := a.driveClient()
	if c == nil {
		jerr(w, 400, "connect a Google account first")
		return
	}
	parent := r.URL.Query().Get("parent")
	var q string
	switch {
	case parent == "" || parent == "root":
		q = "'root' in parents and mimeType='" + folderMime + "' and trashed=false"
	case parent == "shared":
		q = "sharedWithMe=true and mimeType='" + folderMime + "' and trashed=false"
	case idRe.MatchString(parent):
		q = "'" + parent + "' in parents and mimeType='" + folderMime + "' and trashed=false"
	default:
		jerr(w, 400, "bad folder")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	fs, err := a.listDriveFolders(ctx, c, q)
	if err != nil {
		jerr(w, 502, err.Error())
		return
	}
	if fs == nil {
		fs = []gfolder{}
	}
	writeJSON(w, 200, map[string]any{"items": fs})
}

var folderIDRe = regexp.MustCompile(`(?:/folders/|[?&]id=)([A-Za-z0-9_-]{10,128})`)

func (a *App) googleSetFolder(w http.ResponseWriter, r *http.Request) {
	if !a.adminOK(w, r) {
		return
	}
	c := a.driveClient()
	if c == nil {
		jerr(w, 400, "connect a Google account first")
		return
	}
	var in struct{ Folder string }
	if !readJSON(w, r, &in, 1024) {
		return
	}
	id := strings.TrimSpace(in.Folder)
	if m := folderIDRe.FindStringSubmatch(id); m != nil {
		id = m[1]
	}
	if !idRe.MatchString(id) {
		jerr(w, 400, "paste the folder link or pick a folder from the list")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	v := url.Values{"fields": {"id,name,mimeType"}, "supportsAllDrives": {"true"}}
	req, _ := http.NewRequestWithContext(ctx, "GET", driveAPI+"/"+url.PathEscape(id)+"?"+v.Encode(), nil)
	resp, err := c.Do(req)
	if err != nil {
		jerr(w, 502, "could not reach Google Drive")
		return
	}
	defer resp.Body.Close()
	var f struct{ ID, Name, MimeType string }
	if resp.StatusCode != 200 {
		jerr(w, 400, driveError(resp).Error())
		return
	}
	if json.NewDecoder(resp.Body).Decode(&f) != nil || f.MimeType != folderMime {
		jerr(w, 400, "that is not a folder — paste the link of a Drive folder")
		return
	}
	a.db.setSetting("google_folder_id", f.ID)
	a.db.setSetting("google_folder_name", f.Name)
	a.setSource(&driveSource{client: c, root: f.ID})
	a.syncer.Start("google-connect")
	writeJSON(w, 200, map[string]string{"folder_id": f.ID, "folder_name": f.Name})
}

func (a *App) googleDisconnect(w http.ResponseWriter, r *http.Request) {
	if !a.adminOK(w, r) {
		return
	}
	if rt := a.db.getSetting("google_refresh"); rt != "" { // best-effort revoke at Google
		go func() {
			c := &http.Client{Timeout: 15 * time.Second}
			if resp, err := c.PostForm("https://oauth2.googleapis.com/revoke", url.Values{"token": {rt}}); err == nil {
				resp.Body.Close()
			}
		}()
	}
	a.db.delSettings("google_refresh", "google_email", "google_folder_id", "google_folder_name", "google_scope")
	a.g.mu.Lock()
	a.g.client = nil
	a.g.mu.Unlock()
	var src Source
	if a.cfg.Demo {
		src = newDemoSource()
	} else if a.cfg.FolderID != "" {
		if ds, err := newDriveSource(a.cfg.CredsFile, a.cfg.FolderID); err == nil {
			src = ds
		}
	}
	a.setSource(src)
	w.WriteHeader(http.StatusNoContent)
}

// googleSaveCreds stores the OAuth client ID/secret entered in the admin page (so no .env edit or restart is needed).
func (a *App) googleSaveCreds(w http.ResponseWriter, r *http.Request) {
	if !a.adminOK(w, r) {
		return
	}
	if a.cfg.GoogleID != "" && a.cfg.GoogleSec != "" {
		jerr(w, 409, "the credentials are already set in .env")
		return
	}
	var in struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	if !readJSON(w, r, &in, 2048) {
		return
	}
	id, sec := strings.TrimSpace(in.ClientID), strings.TrimSpace(in.ClientSecret)
	if !strings.HasSuffix(id, ".apps.googleusercontent.com") || len(id) > 200 {
		jerr(w, 400, "the Client ID should end with .apps.googleusercontent.com")
		return
	}
	if len(sec) < 8 || len(sec) > 200 || strings.ContainsAny(sec, " \t\r\n") {
		jerr(w, 400, "that Client Secret does not look right")
		return
	}
	a.db.setSetting("google_client_id", id)
	a.db.setSetting("google_client_secret", sec)
	a.db.delSettings("google_refresh", "google_email", "google_folder_id", "google_folder_name") // a new client invalidates old tokens
	a.g.mu.Lock()
	a.g.client = nil
	a.g.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) googleClearCreds(w http.ResponseWriter, r *http.Request) {
	if !a.adminOK(w, r) {
		return
	}
	a.db.delSettings("google_client_id", "google_client_secret", "google_refresh", "google_email", "google_folder_id", "google_folder_name", "google_scope")
	a.g.mu.Lock()
	a.g.client = nil
	a.g.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// driveError turns a failed Drive API response into a message an admin can act on.
func driveError(resp *http.Response) error {
	var e struct {
		Error struct {
			Message string                    `json:"message"`
			Errors  []struct{ Reason string } `json:"errors"`
		} `json:"error"`
	}
	json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&e)
	reason := ""
	if len(e.Error.Errors) > 0 {
		reason = e.Error.Errors[0].Reason
	}
	switch {
	case reason == "accessNotConfigured" || strings.Contains(e.Error.Message, "has not been used") || strings.Contains(e.Error.Message, "is disabled"):
		return fmt.Errorf("the Google Drive API is switched off for your Google Cloud project. Open https://console.cloud.google.com/apis/library/drive.googleapis.com , make sure the right project is selected, press Enable, wait a minute and try again")
	case resp.StatusCode == 404:
		return fmt.Errorf("that folder was not found in the connected Google account. Make sure this Gmail can open the folder")
	case resp.StatusCode == 401:
		return fmt.Errorf("Google rejected the sign-in. Disconnect and connect again")
	}
	if e.Error.Message != "" {
		return fmt.Errorf("Google Drive said: %s", e.Error.Message)
	}
	return fmt.Errorf("Google Drive said %s", resp.Status)
}
