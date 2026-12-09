package federation

import (
	"bytes"
	"context"
	"encoding/json"
	"example.com/fedispan/internal/version"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"mime"
	"net/http"
	"strings"
	"unicode"
)

type ServerMetadata struct {
	Name, Software, Version, Registration string
	Icon                                  []byte
}

func metadataText(s string, limit int) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s))
	r := []rune(s)
	if len(r) > limit {
		r = r[:limit]
	}
	return string(r)
}
func fetchMetadataJSON(ctx context.Context, c *http.Client, target string, value any) error {
	if _, err := URL(target); err != nil {
		return err
	}
	r, err := http.NewRequestWithContext(ctx, "GET", target, nil)
	if err != nil {
		return err
	}
	r.Header.Set("Accept", "application/json")
	r.Header.Set("User-Agent", version.UserAgent)
	response, err := c.Do(r)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return fmt.Errorf("metadata unavailable")
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, (256<<10)+1))
	if err != nil || len(body) > 256<<10 {
		return fmt.Errorf("metadata too large or unreadable")
	}
	if err := strictJSON(body); err != nil {
		return err
	}
	return json.Unmarshal(body, value)
}
func FetchServerMetadata(ctx context.Context, c *http.Client, actor string) (ServerMetadata, error) {
	m := ServerMetadata{Registration: "unknown"}
	host := Host(actor)
	if host == "" {
		return m, fmt.Errorf("invalid metadata origin")
	}
	var discovery struct {
		Links []struct {
			Rel  string `json:"rel"`
			Href string `json:"href"`
		} `json:"links"`
	}
	if err := fetchMetadataJSON(ctx, c, "https://"+host+"/.well-known/nodeinfo", &discovery); err != nil {
		return m, err
	}
	target := ""
	for _, link := range discovery.Links {
		if (link.Rel == "http://nodeinfo.diaspora.software/ns/schema/2.1" || link.Rel == "http://nodeinfo.diaspora.software/ns/schema/2.0") && Host(link.Href) == host {
			target = link.Href
			break
		}
	}
	if target == "" {
		return m, fmt.Errorf("same-origin NodeInfo link required")
	}
	var node struct {
		Software struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"software"`
		Open     *bool `json:"openRegistrations"`
		Metadata struct {
			Name string `json:"nodeName"`
		} `json:"metadata"`
	}
	if err := fetchMetadataJSON(ctx, c, target, &node); err != nil {
		return m, err
	}
	m.Name = metadataText(node.Metadata.Name, 160)
	m.Software = metadataText(node.Software.Name, 64)
	m.Version = metadataText(node.Software.Version, 96)
	if node.Open != nil {
		if *node.Open {
			m.Registration = "open"
		} else {
			m.Registration = "restricted"
		}
	}
	var remote struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Icon struct {
			Type string `json:"type"`
			URL  string `json:"url"`
		} `json:"icon"`
	}
	if err := fetchMetadataJSON(ctx, c, actor, &remote); err == nil && remote.ID == actor {
		if m.Name == "" {
			m.Name = metadataText(remote.Name, 160)
		}
		if remote.Icon.Type == "Image" && Host(remote.Icon.URL) == host {
			m.Icon, _ = fetchRasterIcon(ctx, c, remote.Icon.URL)
		}
	}
	return m, nil
}
func fetchRasterIcon(ctx context.Context, c *http.Client, target string) ([]byte, error) {
	if _, err := URL(target); err != nil {
		return nil, err
	}
	r, err := http.NewRequestWithContext(ctx, "GET", target, nil)
	if err != nil {
		return nil, err
	}
	r.Header.Set("Accept", "image/png,image/jpeg,image/gif")
	r.Header.Set("User-Agent", version.UserAgent)
	response, err := c.Do(r)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	media, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || response.StatusCode != 200 || (media != "image/png" && media != "image/jpeg" && media != "image/gif") {
		return nil, fmt.Errorf("unsupported icon type")
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, (256<<10)+1))
	if err != nil || len(body) > 256<<10 {
		return nil, fmt.Errorf("icon too large or unreadable")
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(body))
	if err != nil || config.Width < 1 || config.Height < 1 || config.Width > 512 || config.Height > 512 {
		return nil, fmt.Errorf("invalid icon dimensions")
	}
	im, _, err := image.Decode(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, im); err != nil {
		return nil, err
	}
	if encoded.Len() > 1<<20 {
		return nil, fmt.Errorf("encoded icon too large")
	}
	return encoded.Bytes(), nil
}
