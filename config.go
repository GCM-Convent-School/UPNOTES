package main

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"log"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Port       string
	DBPath     string
	CacheDir   string
	FolderID   string
	CredsFile  string
	AdminToken string
	Interval   time.Duration
	Demo       bool
	APIKeys    []string
	CORSOrigin string
	BaseURL    string
	RateLimit  int
	TrustProxy bool
	UploadDir  string
	GoogleID   string
	GoogleSec  string
}

// loadDotEnv reads KEY=VALUE lines from path; real environment variables win.
func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if os.Getenv(k) == "" {
			os.Setenv(k, v)
		}
	}
}

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func loadConfig() Config {
	loadDotEnv(".env")
	mins, err := strconv.Atoi(env("SYNC_INTERVAL_MINUTES", "15"))
	if err != nil || mins < 1 {
		mins = 15
	}
	c := Config{
		Port:       env("PORT", "8080"),
		DBPath:     env("DB_PATH", "data/portal.db"),
		CacheDir:   env("CACHE_DIR", "data/cache"),
		FolderID:   env("DRIVE_FOLDER_ID", ""),
		CredsFile:  env("GOOGLE_SERVICE_ACCOUNT_FILE", "credentials.json"),
		AdminToken: env("ADMIN_TOKEN", ""),
		Interval:   time.Duration(mins) * time.Minute,
		Demo:       env("DEMO_MODE", "") == "1",
		CORSOrigin: env("CORS_ORIGINS", ""),
		BaseURL:    strings.TrimRight(env("PUBLIC_BASE_URL", ""), "/"),
		TrustProxy: env("TRUST_PROXY", "") == "1",
		UploadDir:  env("UPLOAD_DIR", "data/uploads"),
		GoogleID:   env("GOOGLE_CLIENT_ID", ""),
		GoogleSec:  env("GOOGLE_CLIENT_SECRET", ""),
	}
	for _, k := range strings.Split(env("API_KEYS", ""), ",") {
		if k = strings.TrimSpace(k); k != "" {
			c.APIKeys = append(c.APIKeys, k)
		}
	}
	c.RateLimit, _ = strconv.Atoi(env("RATE_LIMIT_PER_MINUTE", "120"))
	if c.RateLimit < 1 {
		c.RateLimit = 120
	}
	if c.AdminToken == "" {
		b := make([]byte, 12)
		rand.Read(b)
		c.AdminToken = hex.EncodeToString(b)
		log.Printf("ADMIN_TOKEN not set; temporary token for this run: %s (set ADMIN_TOKEN in .env to keep it fixed)", c.AdminToken)
	}
	return c
}
