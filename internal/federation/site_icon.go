package federation

import (
	"context"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"example.com/fedispan/internal/version"
	"golang.org/x/net/html"
)

// Keep the protected transport, including the configured proxy and fetch limits.
func iconRequest(c *http.Client, r *http.Request) (*http.Response, error) {
	client := *c
	client.Jar = nil
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client.Do(r)
}

// Metadata discovery may already have used the initial per-host burst.
// Space optional requests without retrying a rejected request.
func waitIconSlot(ctx context.Context) error {
	timer := time.NewTimer(time.Second / fetchHostRate)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (m *ServerMetadata) trySiteIcon(ctx context.Context, c *http.Client, host, nodeIcon, actorIcon string) {
	if waitIconSlot(ctx) != nil {
		return
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+host+"/", nil)
	if err != nil {
		return
	}
	r.Header.Set("Accept", "text/html")
	r.Header.Set("User-Agent", version.UserAgent)
	resp, err := iconRequest(c, r)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || media != "text/html" || resp.StatusCode != http.StatusOK {
		return
	}
	target := siteIconURL(resp.Body, r.URL, nodeIcon, actorIcon)
	if target == "" || waitIconSlot(ctx) != nil {
		return
	}
	m.loadIcon(ctx, c, target)
}

// Read only the bounded head. Never guess paths or load other page resources.
func siteIconURL(body io.Reader, origin *url.URL, nodeIcon, actorIcon string) string {
	z := html.NewTokenizer(io.LimitReader(body, 256<<10))
	var fallback string
	for {
		switch z.Next() {
		case html.ErrorToken:
			return fallback
		case html.EndTagToken:
			if name, _ := z.TagName(); string(name) == "head" {
				return fallback
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			tag := z.Token()
			switch tag.Data {
			case "body":
				return fallback
			case "link":
			default:
				continue
			}
			var rel, href, media string
			for _, attr := range tag.Attr {
				switch attr.Key {
				case "rel":
					rel = strings.ToLower(strings.TrimSpace(attr.Val))
				case "href":
					href = strings.TrimSpace(attr.Val)
				case "type":
					media = strings.ToLower(attr.Val)
				}
			}
			if href == "" || strings.Contains(href, "#") || strings.Contains(href, "\\") {
				continue
			}
			u, err := origin.Parse(href)
			if err != nil || Host(u.String()) != origin.Hostname() || u.String() == nodeIcon || u.String() == actorIcon {
				continue
			}
			switch strings.ToLower(path.Ext(u.Path)) {
			case ".svg", ".ico":
				continue
			}
			if media != "" && media != "image/png" && media != "image/jpeg" && media != "image/gif" {
				continue
			}
			switch rel {
			case "apple-touch-icon", "apple-touch-icon-precomposed":
				return u.String()
			case "icon", "shortcut icon":
				if fallback == "" {
					fallback = u.String()
				}
			}
		}
	}
}
