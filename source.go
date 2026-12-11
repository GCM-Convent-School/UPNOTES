package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"golang.org/x/oauth2/google"
)

// Remote is one file or folder as reported by the storage backend.
type Remote struct {
	ID       string
	Name     string
	IsFolder bool
	Size     int64
	Modified string
}

// Source is the invisible storage vault (Google Drive, or demo data).
type Source interface {
	RootID() string
	List(ctx context.Context, folderID string) ([]Remote, error)
	Fetch(ctx context.Context, fileID string, w io.Writer) error
}

const (
	driveScope  = "https://www.googleapis.com/auth/drive.readonly"
	folderMime  = "application/vnd.google-apps.folder"
	maxFileSize = 200 << 20
)

// Drive endpoints are variables so tests can point them at a mock server.
var driveAPI = "https://www.googleapis.com/drive/v3/files"

type driveSource struct {
	client *http.Client
	root   string
}

func newDriveSource(credsFile, folderID string) (*driveSource, error) {
	data, err := os.ReadFile(credsFile)
	if err != nil {
		return nil, fmt.Errorf("cannot read service account file %q: %w", credsFile, err)
	}
	creds, err := google.CredentialsFromJSON(context.Background(), data, driveScope)
	if err != nil {
		return nil, fmt.Errorf("invalid service account file: %w", err)
	}
	c := oauth2Client(creds)
	return &driveSource{client: c, root: folderID}, nil
}

func (s *driveSource) RootID() string { return s.root }

func (s *driveSource) List(ctx context.Context, folderID string) ([]Remote, error) {
	var out []Remote
	token := ""
	safeID := strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(folderID)
	for {
		q := url.Values{}
		q.Set("q", fmt.Sprintf("'%s' in parents and trashed=false", safeID))
		q.Set("fields", "nextPageToken,files(id,name,mimeType,size,modifiedTime)")
		q.Set("pageSize", "1000")
		q.Set("supportsAllDrives", "true")
		q.Set("includeItemsFromAllDrives", "true")
		if token != "" {
			q.Set("pageToken", token)
		}
		req, err := http.NewRequestWithContext(ctx, "GET", driveAPI+"?"+q.Encode(), nil)
		if err != nil {
			return nil, err
		}
		resp, err := s.client.Do(req)
		if err != nil {
			return nil, err
		}
		var body struct {
			NextPageToken string `json:"nextPageToken"`
			Files         []struct {
				ID, Name, MimeType, Size, ModifiedTime string
			} `json:"files"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		err = json.NewDecoder(io.LimitReader(resp.Body, 10<<20)).Decode(&body)
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("drive list: bad response (%s): %w", resp.Status, err)
		}
		if resp.StatusCode != 200 {
			msg := resp.Status
			if body.Error != nil {
				msg = body.Error.Message
			}
			return nil, fmt.Errorf("drive list failed: %s", msg)
		}
		for _, f := range body.Files {
			isFolder := f.MimeType == folderMime
			isWorkspace := strings.HasPrefix(f.MimeType, "application/vnd.google-apps.")
			isPDF := f.MimeType == "application/pdf" || (!isWorkspace && strings.HasSuffix(strings.ToLower(f.Name), ".pdf"))
			if !isFolder && !isPDF {
				continue
			}
			sz, _ := strconv.ParseInt(f.Size, 10, 64)
			out = append(out, Remote{ID: f.ID, Name: f.Name, IsFolder: isFolder, Size: sz, Modified: f.ModifiedTime})
		}
		if body.NextPageToken == "" {
			return out, nil
		}
		token = body.NextPageToken
	}
}

func (s *driveSource) Fetch(ctx context.Context, id string, w io.Writer) error {
	u := fmt.Sprintf("%s/%s?alt=media&supportsAllDrives=true", driveAPI, url.PathEscape(id))
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("drive download failed: %s", resp.Status)
	}
	n, err := io.Copy(w, io.LimitReader(resp.Body, maxFileSize+1))
	if err == nil && n > maxFileSize {
		return fmt.Errorf("file too large")
	}
	return err
}
