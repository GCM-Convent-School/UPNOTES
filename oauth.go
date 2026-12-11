package main

import (
	"context"
	"net/http"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

func oauth2Client(creds *google.Credentials) *http.Client {
	ctx := context.WithValue(context.Background(), oauth2.HTTPClient, &http.Client{Timeout: 3 * time.Minute})
	return oauth2.NewClient(ctx, creds.TokenSource)
}
