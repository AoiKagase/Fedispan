package jobqueue

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestSavedJobRequiresExplicitIdentityFields(t *testing.T) {
	for _, data := range []string{`{}`, `null`, `{"delivery_id":"fixture"}`, `{"delivery_id":"fixture","generation":null}`, `{"generation":0}`, `{"delivery_id":"","generation":0}`, `{"delivery_id":"fixture","generation":-1}`} {
		var j Job
		if err := json.Unmarshal([]byte(data), &j); !errors.Is(err, ErrStoredIdentity) {
			t.Fatal("missing or invalid identity accepted", data, err)
		}
	}
	var j Job
	if err := json.Unmarshal([]byte(`{"delivery_id":"fixture","generation":0}`), &j); err != nil || j.DeliveryID != "fixture" || j.Generation != 0 {
		t.Fatal("valid zero generation rejected", err)
	}
}
