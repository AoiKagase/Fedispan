package federation

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"net/http"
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
