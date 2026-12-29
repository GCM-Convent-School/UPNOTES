package main

import (
	"bytes"
	"context"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestTwoWaySync(t *testing.T) {
	md := &mockDrive{files: map[string]map[string]any{}}
	srv := httptest.NewServer(md.handler())
	defer srv.Close()
	driveAPI, driveUploadAPI = srv.URL+"/drive/v3/files", srv.URL+"/upload/drive/v3/files"
	clearFolderCache()

	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &App{cfg: Config{UploadDir: dir}, db: db, syncer: &Syncer{db: db}, cache: &Cache{dir: dir}}
	a.g.client = srv.Client()

	// uploaded while Drive had no edit access: lives only on this server
	pdf := "%PDF-1.4\nhello"
	old, err := a.storeUpload(strings.NewReader(pdf), "w.pdf", "Old sheet", "Class 10", "Science", "worksheets", "")
	if err != nil {
		t.Fatal(err)
	}
	db.bump(old, "views")
	db.setSetting("google_scope", "rw")
	db.setSetting("google_folder_id", "ROOT")
	db.setSetting("google_refresh", "x")

	a.pushLocalUploads(context.Background())
	n, err := db.getNode(old) // the old link still opens the file
	if err != nil || n.ID == old || n.Views != 1 || n.Material != "worksheets" {
		t.Fatalf("not carried over: %+v %v", n, err)
	}
	f := md.files[n.ID]
	if f == nil || !bytes.Equal(f["content"].([]byte), []byte(pdf)) {
		t.Fatalf("not in Drive: %v", f)
	}
	before := len(md.files)
	a.pushLocalUploads(context.Background())
	if len(md.files) != before {
		t.Fatal("copied twice")
	}

	// re-assigned in the portal -> moved in Drive
	if err := a.refile(context.Background(), n, "Class 10", "Science", "revision"); err != nil {
		t.Fatal(err)
	}
	if got := md.files[f["parent"].(string)]["name"]; got != typeLabel("revision") {
		t.Fatalf("not moved: %v", got)
	}

	// later moved by hand in Drive -> Drive wins over the earlier choice
	db.applySync([]Node{{ID: n.ID, ParentID: "elsewhere", Name: n.Name, Material: "notes", Class: "Class 12", Subject: "Physics"}})
	if got, _ := db.getNode(n.ID); got.Class != "Class 12" || got.Subject != "Physics" || got.Material != "notes" {
		t.Fatalf("Drive change ignored: %+v", got)
	}
}
