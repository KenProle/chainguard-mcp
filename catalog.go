package main

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"sync"
	"time"
)

const defaultSitemapURL = "https://images.chainguard.dev/sitemap.xml"

// imagePath matches image overview pages in the directory sitemap.
var imagePath = regexp.MustCompile(`^/directory/image/([^/]+)/overview$`)

// Catalog lists Chainguard images from the public images directory. The
// cgr.dev registry doesn't support the catalog API, so the directory's
// sitemap is the source of truth. The list is cached for TTL.
type Catalog struct {
	HTTP       *http.Client
	SitemapURL string
	TTL        time.Duration

	mu        sync.Mutex
	images    []string
	fetchedAt time.Time
}

func NewCatalog(client *http.Client) *Catalog {
	return &Catalog{HTTP: client, SitemapURL: defaultSitemapURL, TTL: time.Hour}
}

// Images returns the sorted list of image names in the Chainguard directory.
func (c *Catalog) Images(ctx context.Context) ([]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.images != nil && time.Since(c.fetchedAt) < c.TTL {
		return c.images, nil
	}
	images, err := c.fetchImages(ctx)
	if err != nil {
		if c.images != nil {
			// Serve stale data rather than failing outright.
			return c.images, nil
		}
		return nil, err
	}
	c.images, c.fetchedAt = images, time.Now()
	return images, nil
}

func (c *Catalog) fetchImages(ctx context.Context) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.SitemapURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching sitemap: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetching sitemap: unexpected status %s", resp.Status)
	}

	// Read the capped body first, so a sitemap that doesn't parse can be
	// described in the error: a 200 response that isn't XML (an error or
	// challenge page) otherwise only shows up as an XML syntax error.
	body, err := io.ReadAll(limitedReader(resp.Body, maxSitemapBytes))
	if err != nil {
		return nil, fmt.Errorf("fetching sitemap: %w", err)
	}
	images, err := parseSitemap(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("%w; %s", err, describeResponse(resp.Header.Get("Content-Type"), body))
	}
	return images, nil
}

// Bounds on how much of an unparseable response goes into an error message.
const (
	maxDescribedTypeBytes  = 100
	maxDescribedStartBytes = 64
)

// describeResponse says what kind of file a response was: its declared
// Content-Type, the type Go sniffs from its first bytes, its size and how it
// starts. Both the header and the body are untrusted, so each is cut short
// and quoted with %q, which escapes control characters and newlines.
func describeResponse(contentType string, body []byte) string {
	declared := "no Content-Type"
	if contentType != "" {
		if len(contentType) > maxDescribedTypeBytes {
			contentType = contentType[:maxDescribedTypeBytes]
		}
		declared = fmt.Sprintf("Content-Type %q", contentType)
	}
	start := body
	if len(start) > maxDescribedStartBytes {
		start = start[:maxDescribedStartBytes]
	}
	return fmt.Sprintf("the response was %s bytes with %s, sniffed as %q, starting %q",
		commas(len(body)), declared, http.DetectContentType(body), start)
}

// parseSitemap returns the sorted, de-duplicated image names listed in an
// images.chainguard.dev sitemap. The live catalog and the history backfill
// share it so both agree on what counts as an image.
func parseSitemap(r io.Reader) ([]string, error) {
	var sitemap struct {
		URLs []struct {
			Loc string `xml:"loc"`
		} `xml:"url"`
	}
	if err := xml.NewDecoder(r).Decode(&sitemap); err != nil {
		return nil, fmt.Errorf("decoding sitemap: %w", err)
	}

	seen := make(map[string]bool)
	var images []string
	for _, u := range sitemap.URLs {
		parsed, err := url.Parse(u.Loc)
		if err != nil {
			continue
		}
		m := imagePath.FindStringSubmatch(parsed.Path)
		if m == nil || seen[m[1]] {
			continue
		}
		seen[m[1]] = true
		images = append(images, m[1])
	}
	if len(images) == 0 {
		return nil, errors.New("no images found in sitemap")
	}
	sort.Strings(images)
	return images, nil
}

// Contains reports whether image is in the catalog.
func (c *Catalog) Contains(ctx context.Context, image string) (bool, error) {
	images, err := c.Images(ctx)
	if err != nil {
		return false, err
	}
	_, found := sort.Find(len(images), func(i int) int {
		switch {
		case image < images[i]:
			return -1
		case image > images[i]:
			return 1
		}
		return 0
	})
	return found, nil
}
