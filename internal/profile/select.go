package profile

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// maxProfileBytes bounds a Profile fetched over HTTP.
const maxProfileBytes = 1 << 20

// Select resolves the value of profile= on the kernel command line: an
// http:// or https:// URL is fetched from the PXE server; anything else names a
// built-in Profile. An empty selector selects Default.
func Select(ctx context.Context, selector string) (Profile, error) {
	switch {
	case selector == "":
		return BuiltIn(Default)
	case strings.HasPrefix(selector, "http://"), strings.HasPrefix(selector, "https://"):
		return fetch(ctx, selector)
	default:
		return BuiltIn(selector)
	}
}

func fetch(ctx context.Context, url string) (Profile, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Profile{}, fmt.Errorf("fetching Profile %s: %w", url, err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return Profile{}, fmt.Errorf("fetching Profile: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Profile{}, fmt.Errorf("fetching Profile %s: server answered %s", url, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxProfileBytes+1))
	if err != nil {
		return Profile{}, fmt.Errorf("fetching Profile %s: %w", url, err)
	}
	if len(data) > maxProfileBytes {
		return Profile{}, fmt.Errorf("fetching Profile %s: larger than %d bytes", url, maxProfileBytes)
	}
	p, err := Parse(data)
	if err != nil {
		return Profile{}, fmt.Errorf("%s: %w", url, err)
	}
	return p, nil
}
