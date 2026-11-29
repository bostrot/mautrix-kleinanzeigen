package connector

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"
)

// fetchImage downloads bytes from url with a 30-second timeout.
// An optional bearer token or cookie string may be provided for authenticated endpoints.
func fetchImage(ctx context.Context, url, auth string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if auth != "" {
		req.Header.Set("Cookie", auth)
	}
	req.Header.Set("User-Agent", "mautrix-kleinanzeigen/0.1.0")

	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d fetching %s", resp.StatusCode, url)
	}
	return io.ReadAll(resp.Body)
}
