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

func TestSiteIconFallback(t *testing.T) {
	const origin = "https://remote.example"
	var small, large bytes.Buffer
	if err := png.Encode(&small, image.NewGray(image.Rect(0, 0, 128, 128))); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&large, image.NewGray(image.Rect(0, 0, 1600, 1600))); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ software, links string }{
		{"Iceshrimp.NET", `<link type="image/png" rel="icon" href="/small.png">`},
		{"friendica", `<link rel="icon" href="/logo.svg"><link rel="apple-touch-icon" href="small.png">`},
		{"misskey", `<link rel="icon" href="https://cdn.example/large.png"><link href="/small.png" rel="apple-touch-icon">`},
	} {
		t.Run(tc.software, func(t *testing.T) {
			t.Parallel()
			var images, pages int
			c := WithFetchLimits(&http.Client{Transport: metadataTransport(func(r *http.Request) (*http.Response, error) {
				media, body := "application/json", ""
				switch r.URL.String() {
				case origin + "/.well-known/nodeinfo":
					body = `{"links":[{"rel":"http://nodeinfo.diaspora.software/ns/schema/2.1","href":"https://remote.example/node"}]}`
				case origin + "/node":
					body = `{"software":{"name":"` + tc.software + `"},"metadata":{"nodeName":"Example"}}`
				case origin + "/api/meta":
					body = `{"iconUrl":"https://cdn.example/large.png"}`
				case "https://cdn.example/large.png":
					images++
					media, body = "image/png", large.String()
				case origin + "/actor":
					body = `{"id":"https://remote.example/actor"}`
				case origin + "/":
					pages++
					media, body = "text/html; charset=utf-8", "<html><head>"+tc.links+"</head></html>"
				case origin + "/small.png":
					images++
					media, body = "image/png", small.String()
				default:
					t.Fatal("unexpected site request")
				}
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {media}}, Body: io.NopCloser(strings.NewReader(body))}, nil
			})})
			m, err := FetchServerMetadata(context.Background(), c, origin+"/actor")
			want := 1
			if tc.software == "misskey" {
				want = 2
			}
			if err != nil || pages != 1 || images != want || m.IconFailure != "" || !bytes.Equal(m.Icon, small.Bytes()) {
				t.Fatalf("fallback failed: pages=%d images=%d reason=%s", pages, images, m.IconFailure)
			}
		})
	}
}

func TestSiteIconScope(t *testing.T) {
	origin, err := URL("https://remote.example/")
	if err != nil {
		t.Fatal(err)
	}
	for _, markup := range []string{
		`<link rel="icon" href="//other.example/icon.png">`,
		`<link rel="icon" href="http://remote.example/icon.png">`,
		`<link rel="icon" href="/old.png"><link rel="icon" href="/actor.png">`,
		`<link rel="icon" type="image/svg+xml" href="/icon">`,
		`<script>'<link rel="icon" href="/script.png">'</script><body><link rel="icon" href="/body.png">`,
		strings.Repeat(" ", 256<<10) + `<link rel="icon" href="/late.png">`,
	} {
		if siteIconURL(strings.NewReader(markup), origin, "https://remote.example/old.png", "https://remote.example/actor.png") != "" {
			t.Error("unexpected image candidate")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if waitIconSlot(ctx) != context.Canceled {
		t.Error("wait did not stop")
	}
}
