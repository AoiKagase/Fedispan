package federation

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/piprate/json-gold/ld"
	"strings"
	"testing"
	"time"
)

// Synthetic serializer-shaped documents, not captured or upstream-signed posts.
func review3RDFDocument(kind string) map[string]any {
	d := map[string]any{"@context": AS, "id": "https://author.example/note", "type": "Note", "attributedTo": "https://author.example/actor", "to": []string{Public}, "content": "<p>example</p>"}
	attachment := func(n int) {
		a := []any{}
		for i := 0; i < n; i++ {
			a = append(a, map[string]any{"type": "Document", "mediaType": "image/png", "url": fmt.Sprintf("https://author.example/image/%d", i), "name": "example"})
		}
		d["attachment"] = a
	}
	switch kind {
	case "image":
		attachment(1)
	case "four-images":
		attachment(4)
	case "video":
		d["attachment"] = []any{map[string]any{"type": "Document", "mediaType": "video/mp4", "url": "https://author.example/video"}}
	case "emoji":
		d["tag"] = []any{map[string]any{"id": "https://author.example/emoji/one", "type": "Image", "name": ":example:", "url": "https://author.example/emoji.png"}}
	case "mention":
		d["tag"] = []any{map[string]any{"type": "Mention", "href": "https://other.example/actor", "name": "@example"}}
	case "hashtag":
		d["tag"] = []any{map[string]any{"type": "Link", "href": "https://author.example/tags/example", "name": "#example"}}
	case "attachments-and-tags":
		attachment(4)
		d["tag"] = []any{map[string]any{"type": "Link", "href": "https://author.example/tag", "name": "#example"}}
	case "interaction-policy":
		d["@context"] = []any{AS, map[string]any{"gts": "https://gotosocial.org/ns#", "interactionPolicy": map[string]any{"@id": "gts:interactionPolicy", "@type": "@id"}, "canQuote": map[string]any{"@id": "gts:canQuote", "@type": "@id"}, "automaticApproval": map[string]any{"@id": "gts:automaticApproval", "@type": "@id"}}}
		d["interactionPolicy"] = map[string]any{"canQuote": map[string]any{"automaticApproval": []string{Public}}}
	case "quote":
		d["@context"] = []any{AS, map[string]any{"quote": map[string]any{"@id": "https://w3id.org/fep/044f#quote", "@type": "@id"}}}
		d["quote"] = "https://other.example/note"
	case "edited":
		d["updated"] = "2026-01-01T00:00:01Z"
	case "delete":
		d["type"] = "Tombstone"
		delete(d, "content")
	case "announce", "undo":
		d["type"] = "Announce"
		d["actor"] = "https://author.example/actor"
		d["object"] = "https://other.example/note"
		if kind == "undo" {
			d["type"] = "Undo"
		}
	}
	raw, err := json.Marshal(d)
	if err != nil {
		panic(err)
	}
	var decoded map[string]any
	if err = json.Unmarshal(raw, &decoded); err != nil {
		panic(err)
	}
	return decoded
}

func TestReview3RDFShapesAndLimits(t *testing.T) {
	for _, kind := range []string{"text", "image", "four-images", "video", "emoji", "mention", "hashtag", "attachments-and-tags", "interaction-policy", "quote", "edited", "delete", "announce", "undo"} {
		t.Run(kind, func(t *testing.T) {
			doc := review3RDFDocument(kind)
			opts := ld.NewJsonLdOptions("")
			opts.Format = "application/n-quads"
			opts.DocumentLoader = originalLoader{}
			rdf, err := ld.NewJsonLdProcessor().ToRDF(doc, opts)
			if err != nil {
				t.Fatal(err)
			}
			nq := rdf.(string)
			blank := map[string]bool{}
			for _, id := range originalBlankNode.FindAllString(nq, -1) {
				blank[id] = true
			}
			start := time.Now()
			_, err = originalRDF(context.Background(), doc)
			t.Logf("quads=%d blank_nodes=%d elapsed_us=%d rejected=%t", strings.Count(nq, "\n"), len(blank), time.Since(start).Microseconds(), err != nil)
			if len(blank) > 4 {
				if err == nil {
					t.Fatal("normalization limit bypassed")
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func BenchmarkReview3RDFParallel(b *testing.B) {
	doc := review3RDFDocument("four-images")
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, err := originalRDF(context.Background(), doc); err != nil {
				b.Fatal(err)
			}
		}
	})
}
