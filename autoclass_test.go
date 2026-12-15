package main

import (
	"bytes"
	"mime/multipart"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestDetectNotes(t *testing.T) {
	cases := []struct{ file, class, subject, typ string }{
		{"Class 10 Science Chapter 3 Notes.pdf", "Class 10", "Science", ""},
		{"class_9_maths_worksheet_2.pdf", "Class 9", "Mathematics", "worksheets"},
		{"Grade-12 Physics Sample Paper.pdf", "Class 12", "Physics", "papers"},
		{"8th SST revision summary.pdf", "Class 8", "Social Science", "revision"},
		{"Class X English grammar.pdf", "Class 10", "English", ""},
		{"Class 10 History ch1.pdf", "Class 10", "Social Science", ""},
		{"Class 12 History ch1.pdf", "Class 12", "History", ""},
		{"UKG Evs.pdf", "UKG", "EVS", ""},
		{"random scan 001.pdf", "", "", ""},
		{"Class 11 Computer Science Python.pdf", "Class 11", "Computer Science", ""},
	}
	for _, c := range cases {
		cl, su, ty := detectNotes(c.file, "")
		if cl != c.class || su != c.subject || ty != c.typ {
			t.Errorf("%q = (%q,%q,%q), want (%q,%q,%q)", c.file, cl, su, ty, c.class, c.subject, c.typ)
		}
	}
}

func TestAutoFiledUpload(t *testing.T) {
	clearFolderCache()
	t.Cleanup(clearFolderCache)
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

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for _, name := range []string{"Class 9 Maths worksheet 1.pdf", "scan0001.pdf"} {
		fw, _ := mw.CreateFormFile("file", name)
		fw.Write([]byte("%PDF-1.4\nx\n%%EOF"))
	}
	mw.Close()
	req := httptest.NewRequest("POST", "/api/admin/uploads", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Admin-Token", "tok")
	rec := httptest.NewRecorder()
	a.adminUpload(rec, req)
	if rec.Code != 201 {
		t.Fatalf("upload failed: %d %s", rec.Code, rec.Body.String())
	}
	got := rec.Body.String()
	for _, want := range []string{"Class 9 › Mathematics › Worksheets", "Unsorted › General › Class Notes"} {
		if !strings.Contains(got, want) {
			t.Errorf("response missing %q: %s", want, got)
		}
	}
	names := map[string]bool{}
	for _, f := range md.files {
		names[f["name"].(string)] = true
	}
	for _, want := range []string{"Class 9", "Mathematics", "Worksheets", "Unsorted", "General", "Class Notes"} {
		if !names[want] {
			t.Errorf("Drive folder %q was not created", want)
		}
	}
}
