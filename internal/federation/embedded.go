package federation

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
)

// MatchEmbeddedNote is a conservative semantic comparison of the compact AP
// profile. It never alters forwarded bytes. Metadata/proof wrappers can differ,
// but every other field (including content, attachments and visibility) must
// match the independently fetched origin representation. No lossy fallback.
func MatchEmbeddedNote(ctx context.Context, embedded json.RawMessage, canonical Note) error {
	var a, b map[string]any
	if strictJSON(embedded) != nil || strictJSON(canonical.Raw) != nil || json.Unmarshal(embedded, &a) != nil || json.Unmarshal(canonical.Raw, &b) != nil || a == nil || b == nil {
		return fmt.Errorf("invalid embedded comparison")
	}
	if err := originalSemantics(ctx, a); err != nil {
		return err
	}
	if err := originalSemantics(ctx, b); err != nil {
		return err
	}
	for _, m := range []map[string]any{a, b} {
		delete(m, "@context")
		delete(m, "signature")
		delete(m, "proof")
		for _, k := range []string{"attributedTo", "to", "cc", "bto", "bcc"} {
			raw, exists := m[k]
			if !exists || raw == nil {
				m[k] = []string{}
				continue
			}
			var ids IRIs
			body, err := json.Marshal(raw)
			if err != nil {
				return err
			}
			if err = json.Unmarshal(body, &ids); err != nil {
				return err
			}
			sort.Strings(ids)
			unique := []string{}
			for _, id := range ids {
				if len(unique) == 0 || unique[len(unique)-1] != id {
					unique = append(unique, id)
				}
			}
			m[k] = unique
		}
	}
	if !reflect.DeepEqual(a, b) {
		return fmt.Errorf("embedded Note differs from origin")
	}
	return nil
}
