package main

import (
	"context"
	"embed"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

//go:embed static
var staticFS embed.FS

func main() {
	cfg := loadConfig()
	if err := os.MkdirAll(filepath.Dir(cfg.DBPath), 0o755); err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(cfg.CacheDir, 0o755); err != nil {
		log.Fatal(err)
	}
	db, err := openDB(cfg.DBPath)
	if err != nil {
		log.Fatalf("database: %v", err)
	}

	var src Source
	switch {
	case cfg.Demo:
		src = newDemoSource()
		log.Print("DEMO MODE: serving built-in sample library (set DEMO_MODE=0 and configure Drive for real use)")
	case cfg.FolderID == "":
		log.Print("WARNING: DRIVE_FOLDER_ID is not set; Drive sync is disabled")
	default:
		ds, err := newDriveSource(cfg.CredsFile, cfg.FolderID)
		if err != nil {
			log.Printf("WARNING: Drive sync disabled: %v", err)
		} else {
			src = ds
		}
	}

	cache := &Cache{dir: cfg.CacheDir, src: src}
	syncer := &Syncer{db: db, src: src, cache: cache}
	sub, _ := fs.Sub(staticFS, "static")
	app := &App{cfg: cfg, db: db, syncer: syncer, cache: cache, static: sub,
		limits: &limiter{max: cfg.RateLimit, wins: map[string]*struct {
			n     int
			reset time.Time
		}{}}}

	go func() {
		syncer.Start("startup")
		t := time.NewTicker(cfg.Interval)
		for range t.C {
			syncer.Start("scheduled")
		}
	}()

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           app.routes(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	go func() {
		log.Printf("GCM Study Portal listening on http://localhost:%s (sync every %s)", cfg.Port, cfg.Interval)
		if err := srv.ListenAndServe(); err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	srv.Shutdown(ctx)
}
