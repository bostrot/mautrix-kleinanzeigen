package kleinanzeigen

import (
	"crypto/md5"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
)

// digestAuth implements HTTP Digest Authentication client
type digestAuth struct {
	username string
	password string
}

// newDigestAuth creates a new digest auth handler
func newDigestAuth(username, password string) *digestAuth {
	return &digestAuth{
		username: username,
		password: password,
	}
}

// hash computes MD5 hash (used in digest auth)
func hash(s string) string {
	h := md5.Sum([]byte(s))
	return fmt.Sprintf("%x", h)
}

// parseWWWAuthenticate parses Www-Authenticate header
func parseWWWAuthenticate(header string) map[string]string {
	result := make(map[string]string)
	
	// Remove "Digest " prefix
	if strings.HasPrefix(header, "Digest ") {
		header = header[7:]
	}
	
	// Parse key=value pairs
	parts := strings.Split(header, ", ")
	for _, part := range parts {
		if idx := strings.Index(part, "="); idx > -1 {
			key := strings.TrimSpace(part[:idx])
			value := strings.TrimSpace(part[idx+1:])
			// Remove quotes
			value = strings.Trim(value, `"`)
			result[key] = value
		}
	}
	
	return result
}

// createDigestAuth generates the Authorization header for digest authentication
func (d *digestAuth) createAuthHeader(method, path string, challenge map[string]string) string {
	realm := challenge["realm"]
	nonce := challenge["nonce"]
	qop := challenge["qop"]
	
	// Compute response hash
	ha1 := hash(d.username + ":" + realm + ":" + d.password)
	ha2 := hash(method + ":" + path)
	
	var response string
	if qop != "" {
		cnonce := "0a4f113b"
		nc := "00000001"
		response = hash(ha1 + ":" + nonce + ":" + nc + ":" + cnonce + ":" + qop + ":" + ha2)
		return fmt.Sprintf(`Digest username="%s", realm="%s", nonce="%s", uri="%s", response="%s", opaque="%s", qop=%s, nc=%s, cnonce="%s"`,
			d.username, realm, nonce, path, response, challenge["opaque"], qop, nc, cnonce)
	} else {
		response = hash(ha1 + ":" + nonce + ":" + ha2)
		return fmt.Sprintf(`Digest username="%s", realm="%s", nonce="%s", uri="%s", response="%s", opaque="%s"`,
			d.username, realm, nonce, path, response, challenge["opaque"])
	}
}

// digestHTTPClient makes requests with digest authentication
func digestHTTPClient(username, password string, timeout int) *http.Client {
	transport := &digestAuthTransport{
		username: username,
		password: password,
	}
	
	return &http.Client{
		Transport: transport,
	}
}

// digestAuthTransport is a custom HTTP transport that handles digest auth
type digestAuthTransport struct {
	username string
	password string
	// Wrap the default transport
	fallback http.RoundTripper
}

func (t *digestAuthTransport) getFallback() http.RoundTripper {
	if t.fallback == nil {
		t.fallback = http.DefaultTransport
	}
	return t.fallback
}

// RoundTrip implements http.RoundTripper for digest auth
func (t *digestAuthTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	fmt.Fprintf(os.Stderr, "[digestauth] Starting RoundTrip for %s %s\n", req.Method, req.URL)
	
	// Make initial request using the default transport
	resp, err := t.getFallback().RoundTrip(req)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[digestauth] First request failed: %v\n", err)
		return nil, err
	}
	
	fmt.Fprintf(os.Stderr, "[digestauth] First request status: %d\n", resp.StatusCode)
	
	// If not 401, return response
	if resp.StatusCode != http.StatusUnauthorized {
		fmt.Fprintf(os.Stderr, "[digestauth] Not a 401, returning response\n")
		return resp, nil
	}
	
	// Get WWW-Authenticate header
	wwwAuth := resp.Header.Get("Www-Authenticate")
	fmt.Fprintf(os.Stderr, "[digestauth] Www-Authenticate header: %s\n", wwwAuth)
	if wwwAuth == "" {
		// No auth challenge, return the 401
		fmt.Fprintf(os.Stderr, "[digestauth] No auth challenge, returning 401\n")
		return resp, nil
	}
	
	// Drain and close the response body
	bodyBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	fmt.Fprintf(os.Stderr, "[digestauth] Response body: %s\n", string(bodyBytes))
	
	// Re-read the original request body (if any)
	var newBody io.Reader
	if req.Body != nil {
		// Try to seek if possible
		if seeker, ok := req.Body.(io.Seeker); ok {
			seeker.Seek(0, 0)
			newBody = req.Body
		} else {
			// If not seekable, we need to save the body
			newBody = nil
		}
	}
	
	// Parse challenge
	challenge := parseWWWAuthenticate(wwwAuth)
	fmt.Fprintf(os.Stderr, "[digestauth] Challenge: %v\n", challenge)
	
	// Create digest auth
	da := newDigestAuth(t.username, t.password)
	
	// Get path from URL
	path := req.URL.RequestURI()
	if path == "" {
		path = req.URL.Path
		if req.URL.RawQuery != "" {
			path += "?" + req.URL.RawQuery
		}
	}
	
	fmt.Fprintf(os.Stderr, "[digestauth] Creating digest for %s %s\n", req.Method, path)
	authHeader := da.createAuthHeader(req.Method, path, challenge)
	fmt.Fprintf(os.Stderr, "[digestauth] Auth header: %s\n", authHeader[:min(100, len(authHeader))])
	
	// Create new request with auth header
	authReq := req.Clone(req.Context())
	if newBody != nil {
		authReq.Body = io.NopCloser(newBody)
	}
	authReq.Header.Set("Authorization", authHeader)
	
	// Make authenticated request using the same transport
	resp2, err := t.getFallback().RoundTrip(authReq)
	fmt.Fprintf(os.Stderr, "[digestauth] Second request status: %d, err: %v\n", resp2.StatusCode, err)
	return resp2, err
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

