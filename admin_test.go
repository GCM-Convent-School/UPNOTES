package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
)

func TestAdminPanelEndpoints(t *testing.T) {
	md := &mockDrive{files: map[string]map[string]any{"synced1": {"name": "Paper 2025.pdf"}}}
	srv := httptest.NewServer(md.handler())
	defer srv.Close()
	driveAPI = srv.URL + "/drive/v3/files"

	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	sub, _ := fs.Sub(staticFS, "static")
	a := &App{cfg: Config{AdminToken: "tok", UploadDir: dir, RateLimit: 1000}, db: db, static: sub,
		syncer: &Syncer{db: db}, limits: newLimiter(1000), authLimits: newLimiter(100)}
	a.g.client = srv.Client()
	nodes := []Node{
		{ID: "synced1", ParentID: "root", Name: "Paper 2025.pdf", Material: "papers", Class: "Class 10", Subject: "Science"},
		{ID: "synced2", ParentID: "root", Name: "Old paper.pdf", Material: "papers", Class: "Class 9", Subject: "Mathematics"},
		{ID: "synced3", ParentID: "root", Name: "Loose.pdf", Material: "notes"},
		{ID: "folder1", ParentID: "root", Name: "Class 10", IsFolder: true},
	}
	for i := 0; i < 55; i++ {
		nodes = append(nodes, Node{ID: "n" + strconv.Itoa(i), ParentID: "root", Name: "Notes " + strconv.Itoa(i) + ".pdf", Material: "notes", Class: "Class 8", Subject: "English"})
	}
	if err := db.applySync(nodes); err != nil {
		t.Fatal(err)
	}
	h := a.routes()
	do := func(method, path, key, body string) (int, map[string]any) {
		r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		r.Header.Set("Content-Type", "application/json")
		if key != "" {
			r.Header.Set("X-Admin-Token", key)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var m map[string]any
		json.Unmarshal(w.Body.Bytes(), &m)
		return w.Code, m
	}

	// every new route refuses callers who are not signed in
	for _, x := range [][2]string{{"GET", "/api/admin/overview"}, {"GET", "/api/admin/library"}, {"DELETE", "/api/admin/library/synced1"}, {"POST", "/api/admin/uploads/preview"}} {
		if c, _ := do(x[0], x[1], "", `{"names":["a.pdf"]}`); c != http.StatusUnauthorized {
			t.Fatalf("%v: %d", x, c)
		}
	}
	if md.files["synced1"]["trashed"] == true {
		t.Fatal("trashed without sign-in")
	}
	// a student session is not an admin session
	uid, err := db.createUser("pupil", "Pupil", "Class 8", "secret1")
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := db.newSession(uid)
	if err != nil {
		t.Fatal(err)
	}
	withCookie := func(origin string) int {
		r := httptest.NewRequest("DELETE", "/api/admin/library/n0", nil)
		r.AddCookie(&http.Cookie{Name: cookieName, Value: session})
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if c := withCookie(""); c != http.StatusUnauthorized {
		t.Fatalf("student deleted: %d", c)
	}
	// the same account as a teacher is let in, but not from another site
	db.Exec(`UPDATE users SET role='admin' WHERE id=?`, uid)
	if c := withCookie("https://elsewhere.example"); c != http.StatusForbidden {
		t.Fatalf("cross-site delete: %d", c)
	}
	if _, err := db.getNode("n0"); err != nil {
		t.Fatal("removed by a refused request")
	}
	db.Exec(`UPDATE users SET role='student' WHERE id=?`, uid)

	_, m := do("GET", "/api/admin/overview", "tok", "")
	if m["files"].(float64) != 58 || m["unassigned"].(float64) != 1 || m["noyear"].(float64) != 1 || m["students"].(float64) != 1 {
		t.Fatalf("overview: %v", m)
	}
	list := func(query string, items, total int) {
		t.Helper()
		c, m := do("GET", "/api/admin/library?"+query, "tok", "")
		if c != 200 || len(m["items"].([]any)) != items || int(m["total"].(float64)) != total {
			t.Fatalf("library %q: %d %v", query, c, m["total"])
		}
	}
	list("", 50, 58)
	list("offset=50", 8, 58)
	list("class=Class+10&subject=Science&type=papers&year=2025", 1, 1)
	list("year=2024", 0, 0)
	list("filter=unassigned", 1, 1)
	list("filter=noyear", 1, 1)
	list("q=old+paper", 1, 1)

	// Drive refuses (it does not know the file): 502 and the file stays listed
	if c, m := do("DELETE", "/api/admin/library/synced2", "tok", ""); c != http.StatusBadGateway {
		t.Fatalf("want 502: %d %v", c, m)
	}
	if _, err := db.getNode("synced2"); err != nil {
		t.Fatal("removed although Drive refused")
	}
	if c, _ := do("DELETE", "/api/admin/library/folder1", "tok", ""); c != http.StatusNotFound {
		t.Fatalf("folder delete: %d", c)
	}
	if c, m := do("DELETE", "/api/admin/library/synced1", "tok", ""); c != http.StatusNoContent || md.files["synced1"]["trashed"] != true {
		t.Fatalf("delete: %d %v", c, m)
	}
	if _, err := db.getNode("synced1"); err == nil {
		t.Fatal("still listed")
	}

	// the preview files names by the server's own rules and keeps what the admin chose
	c, m := do("POST", "/api/admin/uploads/preview", "tok", `{"names":["Class 9 Maths past paper 2023 ch-4.pdf","holiday.pdf"]}`)
	if c != 200 {
		t.Fatalf("preview: %d %v", c, m)
	}
	got := m["items"].([]any)
	first, second := got[0].(map[string]any), got[1].(map[string]any)
	if first["class"] != "Class 9" || first["subject"] != "Mathematics" || first["type"] != "papers" || first["year"].(float64) != 2023 || first["chapter"] != "Chapter 4" {
		t.Fatalf("preview detect: %v", first)
	}
	if second["class"] != unsortedClass || second["subject"] != unsortedSubject || second["type"] != "notes" || second["year"].(float64) != 0 {
		t.Fatalf("preview fallback: %v", second)
	}
	_, m = do("POST", "/api/admin/uploads/preview", "tok", `{"names":["holiday.pdf"],"class":"7","subject":"science","type":"worksheets"}`)
	if it := m["items"].([]any)[0].(map[string]any); it["class"] != "Class 7" || it["subject"] != "Science" || it["type"] != "worksheets" {
		t.Fatalf("preview override: %v", it)
	}
	for _, bad := range []string{`{"names":[]}`, `{"names":["a.pdf"],"year":"20x"}`} {
		if c, _ := do("POST", "/api/admin/uploads/preview", "tok", bad); c != 400 {
			t.Fatalf("%s accepted: %d", bad, c)
		}
	}
}
