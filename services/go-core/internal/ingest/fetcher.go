package ingest

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/microcosm-cc/bluemonday"
	"golang.org/x/net/html"
	"golang.org/x/sync/singleflight"
)

// FetchedPage holds sanitized HTML and extracted clean text from a webpage or DOM snapshot.
type FetchedPage struct {
	URL           string
	NormalizedURL string
	Title         string
	SanitizedHTML string
	CleanText     string
	Summary       string
	StatusCode    int
}

// BookmarkEntry represents one bookmark parsed from Netscape bookmarks.html.
type BookmarkEntry struct {
	URL   string
	Title string
}

// URLFetcher coalesces concurrent fetches via singleflight under strict SSRF and 10 MB caps.
type URLFetcher struct {
	client    *http.Client
	maxBytes  int64
	sf        singleflight.Group
	sanitizer *bluemonday.Policy
}

// NewURLFetcher constructs a URLFetcher using an SSRF-safe HTTP client by default.
func NewURLFetcher(client *http.Client, maxBytes int64) *URLFetcher {
	if client == nil {
		client = NewSSRFSafeHTTPClient(10 * time.Second)
	}
	if maxBytes <= 0 {
		maxBytes = 10 << 20
	}
	return &URLFetcher{
		client:    client,
		maxBytes:  maxBytes,
		sanitizer: bluemonday.UGCPolicy(),
	}
}

// NormalizeURL strips fragments and tracking parameters (utm_*, fbclid, gclid, spm) for dedup.
func NormalizeURL(rawURL string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", err
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Fragment = ""
	if u.Path == "/" {
		u.Path = ""
	}
	q := u.Query()
	for k := range q {
		kl := strings.ToLower(k)
		if strings.HasPrefix(kl, "utm_") || kl == "fbclid" || kl == "gclid" || kl == "spm" || kl == "ref" {
			q.Del(k)
		}
	}
	if len(q) > 0 {
		keys := make([]string, 0, len(q))
		for k := range q {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			for _, v := range q[k] {
				parts = append(parts, url.QueryEscape(k)+"="+url.QueryEscape(v))
			}
		}
		u.RawQuery = strings.Join(parts, "&")
	} else {
		u.RawQuery = ""
	}
	return u.String(), nil
}

// Fetch downloads and sanitizes rawURL, coalescing identical concurrent requests via singleflight.
func (f *URLFetcher) Fetch(ctx context.Context, rawURL string) (FetchedPage, error) {
	if _, err := ValidateOutboundURL(rawURL); err != nil {
		return FetchedPage{}, err
	}
	normURL, err := NormalizeURL(rawURL)
	if err != nil {
		return FetchedPage{}, fmt.Errorf("normalize url: %w", err)
	}

	v, err, _ := f.sf.Do(normURL, func() (any, error) {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if reqErr != nil {
			return FetchedPage{}, fmt.Errorf("build request: %w", reqErr)
		}
		req.Header.Set("User-Agent", "RecallVaultBot/1.0 (+self-hosted)")
		req.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain;q=0.9,*/*;q=0.5")

		resp, doErr := f.client.Do(req)
		if doErr != nil {
			return FetchedPage{}, fmt.Errorf("fetch url: %w", doErr)
		}
		defer func() { _ = resp.Body.Close() }()

		body, readErr := io.ReadAll(io.LimitReader(resp.Body, f.maxBytes))
		if readErr != nil {
			return FetchedPage{}, fmt.Errorf("read response body: %w", readErr)
		}
		page := f.SanitizeDOM(rawURL, normURL, "", string(body))
		page.StatusCode = resp.StatusCode
		return page, nil
	})
	if err != nil {
		return FetchedPage{}, err
	}
	return v.(FetchedPage), nil
}

// SanitizeDOM strips scripts/event handlers via bluemonday and extracts readable title & text.
func (f *URLFetcher) SanitizeDOM(rawURL, normURL, fallbackTitle, rawHTML string) FetchedPage {
	sanitized := f.sanitizer.Sanitize(rawHTML)
	extractedTitle, cleanText := extractTitleAndText(rawHTML)
	title := strings.TrimSpace(fallbackTitle)
	if title == "" {
		title = extractedTitle
	}
	if title == "" {
		title = rawURL
	}
	summary := cleanText
	if len([]rune(summary)) > 240 {
		summary = string([]rune(summary)[:240]) + "..."
	}
	return FetchedPage{
		URL:           rawURL,
		NormalizedURL: normURL,
		Title:         title,
		SanitizedHTML: sanitized,
		CleanText:     cleanText,
		Summary:       summary,
		StatusCode:    http.StatusOK,
	}
}

func extractTitleAndText(rawHTML string) (title, cleanText string) {
	doc, err := html.Parse(strings.NewReader(rawHTML))
	if err != nil {
		return "", strings.TrimSpace(rawHTML)
	}
	var textBuf bytes.Buffer
	var walk func(*html.Node, bool)
	walk = func(n *html.Node, inTitle bool) {
		if n.Type == html.ElementNode {
			tag := strings.ToLower(n.Data)
			if tag == "script" || tag == "style" || tag == "noscript" || tag == "svg" {
				return
			}
			if tag == "title" {
				inTitle = true
			}
		}
		if n.Type == html.TextNode {
			t := strings.TrimSpace(n.Data)
			if t != "" {
				if inTitle && title == "" {
					title = t
				} else if !inTitle {
					if textBuf.Len() > 0 {
						textBuf.WriteByte(' ')
					}
					textBuf.WriteString(t)
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, inTitle)
		}
	}
	walk(doc, false)
	return title, strings.Join(strings.Fields(textBuf.String()), " ")
}

// ParseBookmarksHTML extracts all http/https bookmarks from a Netscape bookmarks.html export.
func ParseBookmarksHTML(r io.Reader, maxEntries int) ([]BookmarkEntry, error) {
	if maxEntries <= 0 {
		maxEntries = 10000
	}
	doc, err := html.Parse(io.LimitReader(r, 20<<20))
	if err != nil {
		return nil, fmt.Errorf("parse bookmarks html: %w", err)
	}
	var out []BookmarkEntry
	seen := make(map[string]struct{})
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if len(out) >= maxEntries {
			return
		}
		if n.Type == html.ElementNode && strings.EqualFold(n.Data, "a") {
			var href string
			for _, attr := range n.Attr {
				if strings.EqualFold(attr.Key, "href") {
					href = strings.TrimSpace(attr.Val)
					break
				}
			}
			if strings.HasPrefix(strings.ToLower(href), "http://") || strings.HasPrefix(strings.ToLower(href), "https://") {
				if _, dup := seen[href]; !dup {
					seen[href] = struct{}{}
					title := ""
					if n.FirstChild != nil && n.FirstChild.Type == html.TextNode {
						title = strings.TrimSpace(n.FirstChild.Data)
					}
					if title == "" {
						title = href
					}
					out = append(out, BookmarkEntry{URL: href, Title: title})
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return out, nil
}
