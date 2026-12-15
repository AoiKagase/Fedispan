package federation

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
)

type metadataTransport func(*http.Request) (*http.Response, error)

func (f metadataTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestMetadataAndRasterIcon(t *testing.T) {
	var icon bytes.Buffer
	if err := png.Encode(&icon, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: metadataTransport(func(r *http.Request) (*http.Response, error) {
		var body []byte
		media := "application/json"
		switch r.URL.Path {
		case "/.well-known/nodeinfo":
			body = []byte(`{"links":[{"rel":"http://nodeinfo.diaspora.software/ns/schema/2.1","href":"https://remote.example/nodeinfo"}]}`)
		case "/nodeinfo":
			body = []byte(`{"software":{"name":"example-software","version":"test"},"openRegistrations":false,"metadata":{"nodeName":"Example Social"}}`)
		case "/actor":
			body = []byte(`{"id":"https://remote.example/actor","icon":{"type":"Image","url":"https://remote.example/icon.png"}}`)
		case "/icon.png":
			media = "image/png"
			body = icon.Bytes()
		default:
			t.Fatalf("unexpected metadata request: %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {media}}, Body: io.NopCloser(bytes.NewReader(body))}, nil
	})}
	m, err := FetchServerMetadata(context.Background(), client, "https://remote.example/actor")
	if err != nil || m.Name != "Example Social" || m.Registration != "restricted" || len(m.Icon) == 0 {
		t.Fatalf("metadata: %+v %v", m, err)
	}
}
func TestServerIconSources(t *testing.T) {
	var pngBody bytes.Buffer
	if err := png.Encode(&pngBody, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	const actor = "https://remote.example/actor"
	const fallback = `{"id":"https://remote.example/actor","icon":{"type":"Image","url":"https://remote.example/image"}}`
	for _, tc := range []struct{ name, node, api, remote, reason string }{
		{"node", `{"metadata":{"nodeName":"test","iconUrl":"https://remote.example/image"}}`, "", "", ""},
		{"mastodon", `{"software":{"name":"mastodon"},"metadata":{"nodeName":"test"}}`, `{"icon":[{"src":"https://cdn.example/image"},{"src":"https://remote.example/image"}]}`, "", ""},
		{"misskey", `{"software":{"name":"misskey"},"metadata":{"nodeName":"test"}}`, `{"iconUrl":"https://remote.example/image"}`, "", ""},
		{"cdn-node", `{"metadata":{"nodeName":"test","iconUrl":"https://cdn.example/image"}}`, "", "", ""},
		{"cdn-mastodon", `{"software":{"name":"mastodon"},"metadata":{"nodeName":"test"}}`, `{"icon":[{"src":"https://cdn.example/image"}]}`, "", ""},
		{"cdn-misskey", `{"software":{"name":"misskey"},"metadata":{"nodeName":"test"}}`, `{"iconUrl":"https://cdn.example/image"}`, "", ""},
		{"cdn-fallback", `{"metadata":{"iconUrl":"https://cdn.example/svg"}}`, "", fallback, ""},
		{"no-nodeinfo", "", "", fallback, ""},
		{"cdn-actor", `{}`, "", `{"id":"https://remote.example/actor","icon":{"type":"Image","url":"https://cdn.example/image"}}`, ""},
		{"blocked", `{}`, "", `{"id":"https://remote.example/actor","icon":{"type":"Image","url":"http://cdn.example/image"}}`, "invalid_url"},
		{"wrong-id", `{}`, "", `{"id":"https://remote.example/other","icon":{"type":"Image","url":"https://remote.example/image"}}`, "actor_unavailable"},
		{"svg", `{"metadata":{"iconUrl":"https://remote.example/svg"}}`, "", `{"id":"https://remote.example/actor"}`, "unsupported_type"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cdnRequests := 0
			client := &http.Client{Transport: metadataTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "cdn.example" {
					cdnRequests++
					if r.Method != http.MethodGet || (r.URL.Path != "/image" && r.URL.Path != "/svg") {
						t.Fatal("only image GETs may use the CDN")
					}
				} else if r.URL.Host != "remote.example" {
					t.Fatal("unexpected host")
				}
				if r.URL.Scheme != "https" {
					t.Fatal("unsafe fetch")
				}
				media, body, status := "application/json", "", 200
				switch r.Method + " " + r.URL.Path {
				case "GET /.well-known/nodeinfo":
					body = `{"links":[{"rel":"http://nodeinfo.diaspora.software/ns/schema/2.0","href":"https://remote.example/node"}]}`
					if tc.node == "" {
						status = 404
					}
				case "GET /node":
					body = tc.node
				case "GET /api/v2/instance":
					body = tc.api
				case "POST /api/meta":
					b, err := io.ReadAll(r.Body)
					if err != nil || string(b) != `{"detail":false}` || r.Header.Get("Content-Type") != "application/json" {
						t.Fatal("invalid meta request")
					}
					body = tc.api
				case "GET /actor":
					if r.Header.Get("Accept") != MediaType {
						t.Fatal("wrong actor media type")
					}
					body = tc.remote
				case "GET /image":
					media, body = "image/png", pngBody.String()
				case "GET /svg":
					media, body = "image/svg+xml", "<svg/>"
				default:
					t.Fatal("unexpected request")
				}
				if body == "" {
					t.Fatal("unexpected source")
				}
				return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {media}}, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			m, err := FetchServerMetadata(context.Background(), client, actor)
			wantCDN := 0
			if strings.HasPrefix(tc.name, "cdn-") {
				wantCDN = 1
			}
			if cdnRequests != wantCDN {
				t.Fatalf("CDN requests: got %d, want %d", cdnRequests, wantCDN)
			}
			if err != nil || m.IconFailure != tc.reason || (len(m.Icon) > 0) != (tc.reason == "") {
				t.Fatal(m.IconFailure, err)
			}
		})
	}
}

func TestExternalIconRequestBoundaries(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	target, err := url.Parse("https://cdn.example/image")
	if err != nil {
		t.Fatal(err)
	}
	jar.SetCookies(target, []*http.Cookie{{Name: "fixture", Value: "test"}})
	requests := 0
	client := WithFetchLimits(&http.Client{Jar: jar, Transport: metadataTransport(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.URL.String() != target.String() || r.Method != http.MethodGet {
			t.Fatal("unexpected icon request")
		}
		for _, h := range []string{"Cookie", "Authorization", "Signature", "Referer"} {
			if r.Header.Get(h) != "" {
				t.Fatalf("unexpected %s header", h)
			}
		}
		return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {"https://other.example/image"}}, Body: http.NoBody}, nil
	})})
	for _, raw := range []string{"http://cdn.example/image", "https://192.0.2.1/image", "https://cdn.example:8080/image", "https://user@cdn.example/image", "https://cdn.example/image#part"} {
		if _, err := fetchRasterIcon(context.Background(), client, raw); err != iconError("invalid_url") {
			t.Fatal("unsafe image URL was not rejected before transport")
		}
	}
	if _, err := fetchRasterIcon(context.Background(), client, target.String()); err != iconError("http_status") || requests != 1 {
		t.Fatal("icon redirect must stop at the first response")
	}
	if client.Jar != jar || client.CheckRedirect != nil {
		t.Fatal("shared client modified")
	}
}

func TestRejectSVGAndOversizedIcons(t *testing.T) {
	client := &http.Client{Transport: metadataTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"image/svg+xml"}}, Body: io.NopCloser(strings.NewReader(`<svg onload="alert(1)"/>`))}, nil
	})}
	if _, err := fetchRasterIcon(context.Background(), client, "https://remote.example/icon.svg"); err == nil {
		t.Fatal("SVG accepted")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 513, 1))); err != nil {
		t.Fatal(err)
	}
	client.Transport = metadataTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"image/png"}}, Body: io.NopCloser(bytes.NewReader(buf.Bytes()))}, nil
	})
	if _, err := fetchRasterIcon(context.Background(), client, "https://remote.example/icon.png"); err == nil {
		t.Fatal("oversized dimensions accepted")
	}
}
