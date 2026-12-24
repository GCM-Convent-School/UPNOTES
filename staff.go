package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	uploadPrefix = "upl_"
	maxUploadMB  = 25
)

// normPhone keeps the digits of a mobile number (last 10, so +91 / 0 prefixes do not matter).

func normPhone(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	d := b.String()
	if len(d) > 10 {
		d = d[len(d)-10:]
	}
	return d
}

func allDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// migrateAccounts adds the staff columns to databases created before they existed.
func (d *DB) migrateAccounts() error {
	rows, err := d.Query(`PRAGMA table_info(users)`)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for rows.Next() {
		var cid, nn, pk int
		var name, typ string
		var dflt any
		if rows.Scan(&cid, &name, &typ, &nn, &dflt, &pk) == nil {
			have[name] = true
		}
	}
	rows.Close()
	for col, def := range map[string]string{"role": "TEXT NOT NULL DEFAULT 'student'", "phone": "TEXT NOT NULL DEFAULT ''", "email": "TEXT NOT NULL DEFAULT ''"} {
		if !have[col] {
			if _, err := d.Exec(`ALTER TABLE users ADD COLUMN ` + col + ` ` + def); err != nil {
				return err
			}
		}
	}
	if _, err = d.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_users_phone ON users(phone) WHERE phone<>''`); err != nil {
		return err
	}
	if _, err = d.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_users_email ON users(email) WHERE email<>''`); err != nil {
		return err
	}
	var hasName int
	d.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('overrides') WHERE name='name'`).Scan(&hasName)
	if hasName == 0 {
		_, err = d.Exec(`ALTER TABLE overrides ADD COLUMN name TEXT NOT NULL DEFAULT ''`)
	}
	return err
}

func (d *DB) createStaff(name, username, phone, email, password string) (int64, error) {
	id, err := d.createUser(username, name, "", password)
	if err != nil {
		return 0, err
	}
	if _, err := d.Exec(`UPDATE users SET role='admin',phone=?,email=? WHERE id=?`, phone, email, id); err != nil {
		d.Exec(`DELETE FROM users WHERE id=?`, id)
		return 0, err
	}
	return id, nil
}

// bootstrapAdmin creates the first admin account from ADMIN_USERNAME / ADMIN_PASSWORD / ADMIN_PHONE.
func (a *App) bootstrapAdmin() {
	u, p := strings.ToLower(env("ADMIN_USERNAME", "")), env("ADMIN_PASSWORD", "")
	if u == "" || p == "" {
		return
	}
	var n int
	a.db.QueryRow(`SELECT COUNT(*) FROM users WHERE username=?`, u).Scan(&n)
	if n > 0 {
		return
	}
	if !usernameRe.MatchString(u) || allDigits(u) || len(p) < 6 {
		log.Printf("ADMIN_USERNAME/ADMIN_PASSWORD ignored: username must be 3-30 chars with a letter, password at least 6")
		return
	}
	phone := normPhone(env("ADMIN_PHONE", ""))
	if _, err := a.db.createStaff(env("ADMIN_NAME", "Administrator"), u, phone, strings.ToLower(strings.TrimSpace(env("ADMIN_EMAIL", ""))), p); err != nil {
		log.Printf("could not create the admin account: %v", err)
		return
	}
	log.Printf("admin account %q created from the environment", u)
}

// sameOrigin rejects cross-site requests that carry cookies (defence in depth next to SameSite=Lax).
func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return true
	}
	u, err := url.Parse(o)
	return err == nil && strings.EqualFold(u.Host, r.Host)
}

// staffSession returns the signed-in admin account, if any.
func (a *App) staffSession(r *http.Request) *User {
	u := a.currentUser(r)
	if u == nil || u.Role != "admin" {
		return nil
	}
	return u
}

// ---------- staff accounts (admin token only) ----------

func (a *App) tokenOnly(w http.ResponseWriter, r *http.Request) bool {
	if a.adminAuth(r) {
		return true
	}
	jerr(w, 403, "only the main admin token can manage staff accounts")
	return false
}

func (a *App) adminListStaff(w http.ResponseWriter, r *http.Request) {
	if !a.tokenOnly(w, r) {
		return
	}
	rows, err := a.db.Query(`SELECT id,username,name,phone,email,created,last_seen FROM users WHERE role='admin' ORDER BY created`)
	if err != nil {
		jerr(w, 500, "database error")
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id int64
		var un, name, phone, email, created, seen string
		if rows.Scan(&id, &un, &name, &phone, &email, &created, &seen) == nil {
			out = append(out, map[string]any{"id": id, "username": un, "name": name, "phone": phone, "email": email, "created": created, "last_seen": seen})
		}
	}
	writeJSON(w, 200, map[string]any{"items": out})
}

func (a *App) adminAddStaff(w http.ResponseWriter, r *http.Request) {
	if !a.tokenOnly(w, r) {
		return
	}
	var in struct{ Name, Username, Phone, Email, Password string }
	if !readJSON(w, r, &in, 2048) {
		return
	}
	name := cleanText(in.Name, 60)
	username := strings.ToLower(strings.TrimSpace(in.Username))
	phone := normPhone(in.Phone)
	email := strings.ToLower(strings.TrimSpace(in.Email))
	switch {
	case utf8.RuneCountInString(name) < 2:
		jerr(w, 400, "please enter the teacher's name")
		return
	case !usernameRe.MatchString(username) || allDigits(username):
		jerr(w, 400, "username must be 3–30 letters/numbers (with at least one letter)")
		return
	case email != "" && !emailRe.MatchString(email):
		jerr(w, 400, "that email address does not look right")
		return
	case in.Phone != "" && len(phone) != 10:
		jerr(w, 400, "mobile number must have 10 digits")
		return
	case len(in.Password) < 6 || len(in.Password) > 100:
		jerr(w, 400, "password must be at least 6 characters")
		return
	}
	id, err := a.db.createStaff(name, username, phone, email, in.Password)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			jerr(w, 409, "that username, mobile number or email is already in use")
		} else {
			jerr(w, 500, "could not create the account")
		}
		return
	}
	writeJSON(w, 201, map[string]any{"id": id})
}

func (a *App) adminDeleteStaff(w http.ResponseWriter, r *http.Request) {
	if !a.tokenOnly(w, r) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		jerr(w, 400, "bad id")
		return
	}
	a.db.Exec(`DELETE FROM sessions WHERE user_id IN (SELECT id FROM users WHERE id=? AND role='admin')`, id)
	a.db.Exec(`DELETE FROM users WHERE id=? AND role='admin'`, id)
	w.WriteHeader(http.StatusNoContent)
}

// ---------- note uploads ----------

func (a *App) uploadPath(id string) string { return filepath.Join(a.cfg.UploadDir, id+".pdf") }

func (a *App) adminUpload(w http.ResponseWriter, r *http.Request) {
	if a.adminOK(w, r) {
		a.upload(w, r)
	}
}

func (a *App) upload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, (maxUploadMB+1)<<20)
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		jerr(w, 413, "file too large or invalid upload (max "+strconv.Itoa(maxUploadMB)+" MB)")
		return
	}
	defer r.MultipartForm.RemoveAll()
	class, subject := normClass(r.FormValue("class")), normSubject(r.FormValue("subject"))
	typ := validType(r.FormValue("type"))
	chapter := normChapter(r.FormValue("chapter"))
	year, err := parseYear(r.FormValue("year"))
	if err != nil {
		jerr(w, 400, err.Error())
		return
	}
	level, err := parseDifficulty(r.FormValue("difficulty"))
	if err != nil {
		jerr(w, 400, err.Error())
		return
	}
	author := cleanAuthor(r.FormValue("author"))
	// Anything left blank (or "auto") is worked out per file from its name; see autoclass.go.
	files := r.MultipartForm.File["file"]
	if len(files) == 0 || len(files) > 20 {
		jerr(w, 400, "choose 1–20 PDF files")
		return
	}
	title := cleanText(r.FormValue("title"), 120)
	if len(files) > 1 {
		title = "" // a single title only makes sense for one file
	}
	toDrive := a.driveReady()
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	for _, fh := range files {
		if toDrive && fh.Size > maxUploadMB<<20 {
			jerr(w, 400, fh.Filename+" is larger than "+strconv.Itoa(maxUploadMB)+" MB")
			return
		}
	}
	// every past paper needs a year: the one given, else one in the file name. Checked before anything is stored.
	years := make([]int, len(files))
	for i, fh := range files {
		years[i] = year
		_, _, ft := detectNotes(fh.Filename, title)
		if typ != "" {
			ft = typ
		}
		if ft == "papers" && year == 0 {
			if years[i] = yearInName(fh.Filename + " " + title); years[i] == 0 {
				jerr(w, 400, "enter the year of the past paper")
				return
			}
		}
	}
	var ids, filed []string
	for i, fh := range files {
		f, err := fh.Open()
		if err != nil {
			jerr(w, 400, "could not read the upload")
			return
		}
		var id string
		dc, ds, dt := detectNotes(fh.Filename, title)
		fc, fs, ft := class, subject, typ
		if fc == "" {
			fc = normClass(dc)
		}
		if fs == "" {
			fs = normSubject(ds)
		}
		fch := chapter
		if fch == "" {
			fch = detectChapter(fh.Filename, title)
		}
		if ft == "" {
			ft = dt
		}
		if ft == "" {
			ft = "notes"
		}
		if fc == "" {
			fc = unsortedClass
		}
		if fs == "" {
			fs = unsortedSubject
		}
		if toDrive {
			id, err = a.uploadToDrive(ctx, f, fh.Size, fh.Filename, title, fc, fs, ft, fch)
		} else {
			id, err = a.storeUpload(f, fh.Filename, title, fc, fs, ft, fch)
		}
		where := fc + " › " + fs + " › " + typeLabel(ft)
		if fch != "" {
			where += " › " + fch
			if err == nil {
				a.db.Exec(`INSERT OR IGNORE INTO chapters(class_name,subject,chapter) VALUES(?,?,?)`, fc, fs, fch)
			}
		}
		filed = append(filed, where)
		f.Close()
		if err != nil {
			jerr(w, 400, fh.Filename+": "+err.Error())
			return
		}
		if err := a.db.setMeta(id, Meta{Year: years[i], Difficulty: level, Author: author}); err != nil {
			jerr(w, 500, "uploaded, but year/difficulty/author could not be saved")
			return
		}
		ids = append(ids, id)
	}
	where := "local"
	if toDrive {
		where = "drive"
	}
	writeJSON(w, 201, map[string]any{"ids": ids, "count": len(ids), "where": where, "filed": filed})
}

func (a *App) adminListUploads(w http.ResponseWriter, r *http.Request) {
	if !a.adminOK(w, r) {
		return
	}
	rows, err := a.db.Query(`SELECT id,name,size,modified,material,class_name,subject,views,downloads FROM nodes WHERE substr(id,1,4)=? OR id IN (SELECT file_id FROM drive_uploads) ORDER BY modified DESC LIMIT 500`, uploadPrefix)
	if err != nil {
		jerr(w, 500, "database error")
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, name, mod, mat, cls, sub string
		var size int64
		var v, d int
		if rows.Scan(&id, &name, &size, &mod, &mat, &cls, &sub, &v, &d) == nil {
			out = append(out, map[string]any{"id": id, "name": name, "size": size, "modified": mod, "type": mat, "class": cls, "subject": sub, "views": v, "downloads": d, "drive": !strings.HasPrefix(id, uploadPrefix)})
		}
	}
	rows.Close()
	a.addMeta(out)
	writeJSON(w, 200, map[string]any{"items": out})
}

func (a *App) adminDeleteUpload(w http.ResponseWriter, r *http.Request) {
	if a.adminOK(w, r) {
		a.deleteUpload(w, r)
	}
}

func (a *App) deleteUpload(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	local := strings.HasPrefix(id, uploadPrefix)
	if !idRe.MatchString(id) || (!local && !a.isDriveUpload(id)) {
		jerr(w, 400, "not an uploaded file")
		return
	}
	a.removeFile(w, r, id)
}

// removeFile trashes the Drive copy (if any) and forgets the file. Nothing is removed from the
// portal unless Drive accepted the change.
func (a *App) removeFile(w http.ResponseWriter, r *http.Request, id string) {
	local := strings.HasPrefix(id, uploadPrefix)
	if !local { // the copy in Google Drive goes to the Drive trash (recoverable for 30 days)
		c := a.driveClient()
		if c == nil {
			jerr(w, 400, "reconnect Google Drive to delete this file")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		if err := drivePatch(ctx, c, id, map[string]any{"trashed": true}); err != nil {
			log.Printf("delete %s: %v", id, err)
			jerr(w, 502, "Google Drive did not delete the file (the connected account needs edit access to it): "+err.Error())
			return
		}
	}
	log.Printf("deleted file %s", id)
	a.db.Exec(`DELETE FROM nodes WHERE id=?`, id)
	a.db.Exec(`DELETE FROM progress WHERE file_id=?`, id)
	a.db.Exec(`DELETE FROM overrides WHERE file_id=?`, id)
	a.db.Exec(`DELETE FROM drive_uploads WHERE file_id=?`, id)
	a.db.Exec(`DELETE FROM file_meta WHERE file_id=?`, id)
	if local {
		os.Remove(a.uploadPath(id))
	}
	w.WriteHeader(http.StatusNoContent)
}

// storeUpload saves a PDF stream into the uploads folder and lists it for students.
func (a *App) storeUpload(src io.Reader, filename, title, class, subject, typ, chapter string) (string, error) {
	br := bufio.NewReader(src)
	if head, err := br.Peek(5); err != nil || string(head) != "%PDF-" {
		return "", errors.New("not a PDF file")
	}
	b := make([]byte, 10)
	rand.Read(b)
	id := uploadPrefix + hex.EncodeToString(b)
	dst := a.uploadPath(id)
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", errors.New("could not store the file")
	}
	size, cerr := io.Copy(out, io.LimitReader(br, (maxUploadMB<<20)+1))
	out.Close()
	if cerr != nil || size > maxUploadMB<<20 {
		os.Remove(dst)
		return "", errors.New("could not store the file (max " + strconv.Itoa(maxUploadMB) + " MB)")
	}
	name := title
	if name == "" {
		name = cleanText(strings.TrimSuffix(filepath.Base(strings.ReplaceAll(filename, "\\", "/")), filepath.Ext(filename)), 120)
	}
	if name == "" {
		name = "Untitled notes"
	}
	_, err = a.db.Exec(`INSERT INTO nodes(id,parent_id,name,is_folder,size,modified,material,path,class_name,subject,seen) VALUES(?,?,?,?,?,?,?,?,?,?,1)`,
		id, "root", name+".pdf", 0, size, now(), typ, strings.Join(compact("Uploaded", class, subject, chapter), " / "), class, subject)
	if err != nil {
		os.Remove(dst)
		return "", errors.New("database error")
	}
	return id, nil
}

// ---------- library: assign class / subject / type to any file ----------

func (a *App) adminLibrary(w http.ResponseWriter, r *http.Request) {
	if !a.adminOK(w, r) {
		return
	}
	q := r.URL.Query()
	where, args := []string{"is_folder=0"}, []any{}
	if t := strings.TrimSpace(q.Get("q")); t != "" {
		where = append(where, "(name LIKE ? ESCAPE '\\' OR id IN (SELECT file_id FROM file_meta WHERE author LIKE ? ESCAPE '\\'))")
		p := "%" + likeEscape(truncateUTF8(t, 80)) + "%"
		args = append(args, p, p)
	}
	if q.Get("filter") == "unassigned" {
		where = append(where, "(class_name='' OR subject='')")
	}
	if q.Get("filter") == "noyear" {
		where = append(where, "material='papers' AND id NOT IN (SELECT file_id FROM file_meta WHERE year>0)")
	}
	off, _ := strconv.Atoi(q.Get("offset"))
	if off < 0 {
		off = 0
	}
	var total int
	a.db.QueryRow(`SELECT COUNT(*) FROM nodes WHERE `+strings.Join(where, " AND "), args...).Scan(&total)
	rows, err := a.db.Query(`SELECT id,name,material,class_name,subject,size,modified,(SELECT COUNT(*) FROM overrides o WHERE o.file_id=nodes.id) FROM nodes WHERE `+
		strings.Join(where, " AND ")+` ORDER BY modified DESC, name LIMIT 50 OFFSET ?`, append(args, off)...)
	if err != nil {
		jerr(w, 500, "database error")
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, name, mat, cls, sub, mod string
		var size int64
		var ov int
		if rows.Scan(&id, &name, &mat, &cls, &sub, &size, &mod, &ov) == nil {
			out = append(out, map[string]any{"id": id, "name": name, "type": mat, "class": cls, "subject": sub, "size": size,
				"modified": mod, "upload": strings.HasPrefix(id, uploadPrefix), "manual": ov > 0})
		}
	}
	rows.Close()
	a.addMeta(out)
	writeJSON(w, 200, map[string]any{"items": out, "total": total})
}

func (a *App) adminAssign(w http.ResponseWriter, r *http.Request) {
	if a.adminOK(w, r) {
		a.assign(w, r)
	}
}

func (a *App) assign(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !idRe.MatchString(id) {
		jerr(w, 400, "bad id")
		return
	}
	var in struct {
		Class, Subject, Type, Name string
		Year                       *int // nil = leave as it is
		Difficulty, Author         *string
	}
	if !readJSON(w, r, &in, 2048) {
		return
	}
	cls, sub := normClass(in.Class), normSubject(in.Subject)
	typ := ""
	if in.Type != "" {
		if typ = validType(in.Type); typ == "" {
			jerr(w, 400, "unknown type")
			return
		}
	}
	n, err := a.db.getNode(id)
	if err != nil || n.IsFolder {
		jerr(w, 404, "file not found")
		return
	}
	meta := Meta{Year: n.Year, Difficulty: n.Difficulty, Author: n.Author}
	if in.Year != nil {
		if meta.Year, err = parseYear(strconv.Itoa(*in.Year)); err != nil {
			jerr(w, 400, err.Error())
			return
		}
	}
	if in.Difficulty != nil {
		if meta.Difficulty, err = parseDifficulty(*in.Difficulty); err != nil {
			jerr(w, 400, err.Error())
			return
		}
	}
	if in.Author != nil {
		meta.Author = cleanAuthor(*in.Author)
	}
	// ask for the year when a file becomes a past paper or its year is being edited; a plain rename of an old paper is fine
	becomesPaper := typ == "papers" && n.Material != "papers"
	if meta.Year == 0 && (becomesPaper || in.Year != nil && (typ == "papers" || typ == "" && n.Material == "papers")) {
		jerr(w, 400, "enter the year of the past paper")
		return
	}
	local := strings.HasPrefix(id, uploadPrefix)
	path := n.Path
	if local {
		path = "Uploaded / " + cls + " / " + sub
	}
	newName := n.Name
	if t := cleanText(strings.TrimSuffix(strings.TrimSpace(in.Name), ".pdf"), 120); t != "" {
		newName = t + ".pdf"
	}
	if _, err := a.db.Exec(`UPDATE nodes SET class_name=?,subject=?,material=CASE WHEN ?<>'' THEN ? ELSE material END,path=?,name=? WHERE id=?`, cls, sub, typ, typ, path, newName, id); err != nil {
		jerr(w, 500, "database error")
		return
	}
	if err := a.db.setMeta(id, meta); err != nil {
		jerr(w, 500, "database error")
		return
	}
	res := map[string]any{"name": newName, "renamed_in_drive": false}
	if !local { // Drive files: remember the choices so every sync keeps them
		keepName := ""
		if newName != n.Name {
			ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
			defer cancel()
			if c := a.driveClient(); c != nil && !a.cfg.Demo && a.db.getSetting("google_scope") == "rw" && drivePatch(ctx, c, id, map[string]any{"name": newName}) == nil {
				res["renamed_in_drive"] = true
			} else {
				keepName = newName // could not rename in Drive: keep the new name in the portal instead
			}
		}
		a.db.Exec(`INSERT INTO overrides(file_id,class_name,subject,material,name) VALUES(?,?,?,?,?)
 ON CONFLICT(file_id) DO UPDATE SET class_name=excluded.class_name,subject=excluded.subject,material=excluded.material,
 name=CASE WHEN ?<>'' THEN ? WHEN excluded.name<>'' THEN excluded.name ELSE CASE WHEN ?='yes' THEN '' ELSE overrides.name END END`,
			id, cls, sub, typ, keepName, keepName, keepName, map[bool]string{true: "yes", false: "no"}[res["renamed_in_drive"] == true])
	}
	writeJSON(w, 200, res)
}

// compact drops empty strings.
func compact(parts ...string) []string {
	out := parts[:0:0]
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (a *App) addMeta(items []map[string]any) {
	for _, it := range items {
		m := a.db.getMeta(it["id"].(string))
		it["year"], it["difficulty"], it["author"] = m.Year, m.Difficulty, m.Author
	}
}
