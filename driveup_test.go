package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// mockDrive is a tiny in-memory Google Drive (folders, multipart upload, rename/trash).
type mockDrive struct {
	mu    sync.Mutex
	files map[string]map[string]any
	n     int
}

func (m *mockDrive) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/drive/v3/files", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		switch r.Method {
		case "GET": // folder lookup
			q := r.URL.Query().Get("q")
			out := []map[string]any{}
			for id, f := range m.files {
				if strings.Contains(q, "name='"+f["name"].(string)+"'") && strings.Contains(q, "'"+f["parent"].(string)+"' in parents") && f["folder"] == true {
					out = append(out, map[string]any{"id": id})
				}
			}
			json.NewEncoder(w).Encode(map[string]any{"files": out})
		case "POST": // folder create
			var in struct {
				Name    string
				Parents []string
			}
			json.NewDecoder(r.Body).Decode(&in)
			m.n++
			id := "folder" + string(rune('A'+m.n))
			m.files[id] = map[string]any{"name": in.Name, "parent": in.Parents[0], "folder": true}
			json.NewEncoder(w).Encode(map[string]any{"id": id})
		}
	})
	mux.HandleFunc("/drive/v3/files/", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		id := strings.TrimPrefix(r.URL.Path, "/drive/v3/files/")
		f, ok := m.files[id]
		if !ok {
			w.WriteHeader(404)
			w.Write([]byte(`{"error":{"message":"File not found"}}`))
			return
		}
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		if to := r.URL.Query().Get("addParents"); to != "" {
			f["parent"] = to
		}
		if n, ok := in["name"].(string); ok {
			f["name"] = n
		}
		if t, ok := in["trashed"].(bool); ok {
			f["trashed"] = t
		}
		json.NewEncoder(w).Encode(map[string]any{"id": id})
	})
	mux.HandleFunc("/upload/drive/v3/files", func(w http.ResponseWriter, r *http.Request) {
		mt, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if mt != "multipart/related" {
			w.WriteHeader(400)
			return
		}
		mr := multipart.NewReader(r.Body, params["boundary"])
		var meta struct {
			Name    string
			Parents []string
		}
		var content []byte
		for i := 0; ; i++ {
			p, err := mr.NextPart()
			if err != nil {
				break
			}
			b, _ := io.ReadAll(p)
			if i == 0 {
				json.Unmarshal(b, &meta)
			} else {
				content = b
			}
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.n++
		id := "file" + string(rune('A'+m.n))
		m.files[id] = map[string]any{"name": meta.Name, "parent": meta.Parents[0], "content": content}
		json.NewEncoder(w).Encode(map[string]any{"id": id})
	})
	return mux
}

func TestDriveUploadRenameDelete(t *testing.T) {
	md := &mockDrive{files: map[string]map[string]any{}}
	srv := httptest.NewServer(md.handler())
	defer srv.Close()
	driveAPI, driveUploadAPI = srv.URL+"/drive/v3/files", srv.URL+"/upload/drive/v3/files"

	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &App{cfg: Config{UploadDir: dir, AdminToken: "tok"}, db: db, syncer: &Syncer{db: db}, cache: &Cache{dir: dir}, limits: newLimiter(100), authLimits: newLimiter(100)}
	a.g.client = srv.Client()
	db.setSetting("google_scope", "rw")
	db.setSetting("google_folder_id", "ROOT")
	db.setSetting("google_refresh", "x")
	if !a.driveReady() {
		t.Fatal("drive should be ready")
	}

	pdf := []byte("%PDF-1.4\nhello\n%%EOF")
	id, err := a.uploadToDrive(context.Background(), bytes.NewReader(pdf), int64(len(pdf)), "my notes.pdf", "", normClass("class 10"), normSubject("science"), "papers", "")
	if err != nil {
		t.Fatal(err)
	}
	f := md.files[id]
	if f == nil || f["name"] != "my notes.pdf" || !bytes.Equal(f["content"].([]byte), pdf) {
		t.Fatalf("file not stored right: %v", f)
	}
	// Class 10 / Science / Past Papers must exist as a chain under ROOT
	chain := []string{}
	for p := f["parent"].(string); p != "ROOT"; p = md.files[p]["parent"].(string) {
		chain = append([]string{md.files[p]["name"].(string)}, chain...)
	}
	if strings.Join(chain, "/") != "Class 10/Science/Past Papers" {
		t.Fatalf("wrong folders: %v", chain)
	}
	n, err := db.getNode(id)
	if err != nil || n.Class != "Class 10" || n.Subject != "Science" || n.Material != "papers" {
		t.Fatalf("portal row wrong: %+v %v", n, err)
	}
	// second upload reuses the same folders
	before := len(md.files)
	if _, err := a.uploadToDrive(context.Background(), bytes.NewReader(pdf), int64(len(pdf)), "b.pdf", "Second", "Class 10", "Science", "papers", ""); err != nil {
		t.Fatal(err)
	}
	if len(md.files) != before+1 {
		t.Fatalf("folders were duplicated: %d -> %d", before, len(md.files))
	}
	// not a PDF is refused before anything is sent
	if _, err := a.uploadToDrive(context.Background(), strings.NewReader("hello"), 5, "x.pdf", "", "Class 10", "Science", "notes", ""); err == nil {
		t.Fatal("non-PDF accepted")
	}
	// rename through the admin handler -> renamed in Drive and in the portal
	body, _ := json.Marshal(map[string]string{"class": "10", "subject": "science", "type": "papers", "name": "Chapter 5 Past Paper"})
	req := httptest.NewRequest("PUT", "/api/admin/library/"+id, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Admin-Token", "tok")
	req.SetPathValue("id", id)
	rec := httptest.NewRecorder()
	a.adminAssign(rec, req)
	if rec.Code != 200 || md.files[id]["name"] != "Chapter 5 Past Paper.pdf" {
		t.Fatalf("rename failed: %d %s %v", rec.Code, rec.Body.String(), md.files[id]["name"])
	}
	if n, _ := db.getNode(id); n.Name != "Chapter 5 Past Paper.pdf" {
		t.Fatalf("portal name not updated: %s", n.Name)
	}
	// a sync must keep the admin's class/subject/type/name
	db.applySync([]Node{{ID: id, ParentID: md.files[id]["parent"].(string), Name: "Chapter 5 Past Paper.pdf", Material: "notes", Class: "Wrong", Subject: "Wrong"}})
	if n, _ := db.getNode(id); n.Class != "Class 10" || n.Material != "papers" {
		t.Fatalf("sync overwrote the assignment: %+v", n)
	}
	// delete -> Drive trash + gone from portal
	req = httptest.NewRequest("DELETE", "/api/admin/uploads/"+id, nil)
	req.Header.Set("X-Admin-Token", "tok")
	req.SetPathValue("id", id)
	rec = httptest.NewRecorder()
	a.adminDeleteUpload(rec, req)
	if rec.Code != 204 || md.files[id]["trashed"] != true {
		t.Fatalf("delete failed: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := db.getNode(id); err == nil {
		t.Fatal("node still in portal")
	}
}

func TestNormalisers(t *testing.T) {
	for in, want := range map[string]string{"10": "Class 10", "class 10": "Class 10", "CLASS-9": "Class 9", "grade xii": "Class XII", "nursery": "Nursery"} {
		if got := normClass(in); got != want {
			t.Errorf("normClass(%q)=%q want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"science": "Science", "EVS": "EVS", "social science": "Social Science", "MATHS": "Maths"} {
		if got := normSubject(in); got != want {
			t.Errorf("normSubject(%q)=%q want %q", in, got, want)
		}
	}
}

func TestAPIDeleteAndExport(t *testing.T) {
	md := &mockDrive{files: map[string]map[string]any{"synced1": {"name": "Paper 2025.pdf"}}}
	srv := httptest.NewServer(md.handler())
	defer srv.Close()
	driveAPI = srv.URL + "/drive/v3/files"

	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	sub, _ := fs.Sub(staticFS, "static")
	a := &App{cfg: Config{AdminToken: "tok", UploadDir: dir, RateLimit: 1000, APIKeys: []string{"readkey"}}, db: db, static: sub,
		syncer: &Syncer{db: db}, limits: newLimiter(1000), authLimits: newLimiter(100)}
	a.g.client = srv.Client()
	if err := db.applySync([]Node{
		{ID: "synced1", ParentID: "root", Name: "Paper 2025.pdf", Material: "papers", Class: "Class 10", Subject: "Science"},
		{ID: "synced2", ParentID: "root", Name: "Gone.pdf", Material: "notes", Class: "Class 9", Subject: "Mathematics"},
		{ID: "folder1", ParentID: "root", Name: "Class 10", IsFolder: true},
	}); err != nil {
		t.Fatal(err)
	}
	h := a.routes()
	do := func(method, path, key string) (int, map[string]any) {
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("X-API-Key", key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var m map[string]any
		json.Unmarshal(w.Body.Bytes(), &m)
		return w.Code, m
	}
	count := func(path string, want int) {
		t.Helper()
		c, m := do("GET", path, "readkey")
		if c != 200 || len(m["data"].([]any)) != want {
			t.Fatalf("%s: %d %v", path, c, m)
		}
	}
	count("/api/v1/export", 2)
	count("/api/v1/export?year=2025&subject=Science&class=Class+10&type=papers", 1)
	count("/api/v1/export?year=2024", 0)
	for _, bad := range []string{"year=20x5", "type=nope", "difficulty=x", "date=x"} {
		if c, _ := do("GET", "/api/v1/export?"+bad, "readkey"); c != 400 {
			t.Fatalf("%s accepted: %d", bad, c)
		}
	}

	// delete: read token refused, then a write token
	if c, _ := do("DELETE", "/api/v1/files/synced1", "readkey"); c != 403 {
		t.Fatalf("read token deleted: %d", c)
	}
	const write = "upn_writetoken"
	if _, err := db.Exec(`INSERT INTO api_tokens(name,token_hash,prefix,scope,created,created_by,expires) VALUES('w',?,'upn_wr',?,?,0,'')`,
		tokenHash(write), scopeWrite, now()); err != nil {
		t.Fatal(err)
	}
	// Drive refuses (file unknown to it): the file stays listed
	if c, m := do("DELETE", "/api/v1/files/synced2", write); c != 502 {
		t.Fatalf("want 502: %d %v", c, m)
	}
	if _, err := db.getNode("synced2"); err != nil {
		t.Fatal("removed although Drive refused")
	}
	// a folder is never deleted
	if c, _ := do("DELETE", "/api/v1/files/folder1", write); c != 404 {
		t.Fatalf("folder delete: %d", c)
	}
	// a file synced from Drive goes to the Drive trash
	if c, m := do("DELETE", "/api/v1/files/synced1", write); c != 204 {
		t.Fatalf("delete: %d %v", c, m)
	}
	if md.files["synced1"]["trashed"] != true {
		t.Fatal("not trashed in Drive")
	}
	count("/api/v1/export", 1)
	// without a connected Drive nothing is removed
	a.g.client = nil
	if c, _ := do("DELETE", "/api/v1/files/synced2", write); c != 400 {
		t.Fatalf("want 400: %d", c)
	}
	count("/api/v1/export", 1)
}
