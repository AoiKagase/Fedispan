package federation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
	IconFailure                           string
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
func fetchMetadataJSON(ctx context.Context, c *http.Client, target, accept string, bodyJSON string, value any) error {
	if _, err := URL(target); err != nil {
		return err
	}
	method := http.MethodGet
	var payload io.Reader
	if bodyJSON != "" {
		method = http.MethodPost
		payload = strings.NewReader(bodyJSON)
	}
	r, err := http.NewRequestWithContext(ctx, method, target, payload)
	if err != nil {
		return err
	}
	if bodyJSON != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	r.Header.Set("Accept", accept)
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
	nodeIcon, err := fetchNodeInfo(ctx, c, host, &m)
	if errors.Is(err, ErrFetchLimited) || ctx.Err() != nil {
		return m, err
	}
	if err != nil {
		m.IconFailure = "nodeinfo_unavailable"
	}
	if nodeIcon == "" && err == nil {
		nodeIcon, err = instanceIcon(ctx, c, host, m.Software)
		if err != nil {
			m.IconFailure = "instance_unavailable"
		}
	}
	if err == nil && nodeIcon != "" {
		err = m.loadIcon(ctx, c, nodeIcon)
	}
	if errors.Is(err, ErrFetchLimited) || ctx.Err() != nil {
		m.IconFailure = "fetch_budget"
		return m, nil
	}
	if len(m.Icon) > 0 && m.Name != "" {
		return m, nil
	}
	// Discovery, instance API and an unsuccessful local image can use all
	// four initial requests before the actor is reached.
	if len(m.Icon) == 0 && nodeIcon != "" && strings.EqualFold(m.Software, "misskey") && Host(nodeIcon) == host {
		if waitIconSlot(ctx) != nil {
			return m, nil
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
	err = fetchMetadataJSON(ctx, c, actor, MediaType, "", &remote)
	if err != nil || remote.ID != actor {
		if len(m.Icon) == 0 && m.IconFailure == "" {
			m.IconFailure = "actor_unavailable"
		}
		remote.Icon.URL = ""
	} else {
		if m.Name == "" {
			m.Name = metadataText(remote.Name, 160)
		}
		if len(m.Icon) == 0 {
			if remote.Icon.Type == "Image" && remote.Icon.URL != "" && remote.Icon.URL != nodeIcon {
				err = m.loadIcon(ctx, c, remote.Icon.URL)
			} else if m.IconFailure == "" {
				m.IconFailure = "missing"
			}
		}
	}
	if len(m.Icon) == 0 && !errors.Is(err, ErrFetchLimited) && ctx.Err() == nil {
		switch strings.ToLower(m.Software) {
		case "friendica", "iceshrimp.net", "misskey":
			m.trySiteIcon(ctx, c, host, nodeIcon, remote.Icon.URL)
		}
	}
	return m, nil
}

func fetchNodeInfo(ctx context.Context, c *http.Client, host string, m *ServerMetadata) (string, error) {
	var discovery struct {
		Links []struct {
			Rel  string `json:"rel"`
			Href string `json:"href"`
		} `json:"links"`
	}
	if err := fetchMetadataJSON(ctx, c, "https://"+host+"/.well-known/nodeinfo", "application/json", "", &discovery); err != nil {
		return "", err
	}
	target := ""
	for _, link := range discovery.Links {
		if (link.Rel == "http://nodeinfo.diaspora.software/ns/schema/2.1" || link.Rel == "http://nodeinfo.diaspora.software/ns/schema/2.0") && Host(link.Href) == host {
			target = link.Href
			break
		}
	}
	if target == "" {
		return "", fmt.Errorf("same-origin NodeInfo link required")
	}
	var node struct {
		Software struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"software"`
		Open     *bool `json:"openRegistrations"`
		Metadata struct {
			Name    string `json:"nodeName"`
			IconURL string `json:"iconUrl"`
		} `json:"metadata"`
	}
	if err := fetchMetadataJSON(ctx, c, target, "application/json", "", &node); err != nil {
		return "", err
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
	return node.Metadata.IconURL, nil
}

func instanceIcon(ctx context.Context, c *http.Client, host, software string) (string, error) {
	origin := "https://" + host
	switch strings.ToLower(software) {
	case "mastodon":
		var instance struct {
			Icon []struct {
				Src string `json:"src"`
			} `json:"icon"`
		}
		if err := fetchMetadataJSON(ctx, c, origin+"/api/v2/instance", "application/json", "", &instance); err != nil {
			return "", err
		}
		for _, icon := range instance.Icon {
			if Host(icon.Src) == host {
				return icon.Src, nil
			}
		}
		if len(instance.Icon) > 0 {
			return instance.Icon[0].Src, nil
		}
	case "misskey":
		var meta struct {
			IconURL string `json:"iconUrl"`
		}
		if err := fetchMetadataJSON(ctx, c, origin+"/api/meta", "application/json", `{"detail":false}`, &meta); err != nil {
			return "", err
		}
		return meta.IconURL, nil
	}
	return "", nil
}

func (m *ServerMetadata) loadIcon(ctx context.Context, c *http.Client, target string) error {
	body, err := fetchRasterIcon(ctx, c, target)
	if err != nil {
		m.IconFailure = "image_unavailable"
		var reason iconError
		if errors.As(err, &reason) {
			m.IconFailure = string(reason)
		}
		return err
	}
	m.Icon = body
	m.IconFailure = ""
	return nil
}

type iconError string

func (e iconError) Error() string { return string(e) }
func fetchRasterIcon(ctx context.Context, c *http.Client, target string) ([]byte, error) {
	if _, err := URL(target); err != nil {
		return nil, iconError("invalid_url")
	}
	r, err := http.NewRequestWithContext(ctx, "GET", target, nil)
	if err != nil {
		return nil, err
	}
	r.Header.Set("Accept", "image/png,image/jpeg,image/gif")
	r.Header.Set("User-Agent", version.UserAgent)
	response, err := iconRequest(c, r)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	media, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if response.StatusCode != 200 {
		return nil, iconError("http_status")
	}
	if err != nil || (media != "image/png" && media != "image/jpeg" && media != "image/gif") {
		return nil, iconError("unsupported_type")
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, (256<<10)+1))
	if err != nil || len(body) > 256<<10 {
		return nil, iconError("size_or_read")
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(body))
	if err != nil || config.Width < 1 || config.Height < 1 || config.Width > 512 || config.Height > 512 {
		return nil, iconError("invalid_image_or_dimensions")
	}
	im, _, err := image.Decode(bytes.NewReader(body))
	if err != nil {
		return nil, iconError("decode_failed")
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, im); err != nil {
		return nil, err
	}
	if encoded.Len() > 1<<20 {
		return nil, iconError("encoded_too_large")
	}
	return encoded.Bytes(), nil
}
