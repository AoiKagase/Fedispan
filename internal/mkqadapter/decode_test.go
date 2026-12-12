package mkqadapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"example.com/fedispan/internal/jobqueue"
	"github.com/elythia-network/mkq"
)

func TestStoredDecodeErrorsArePermanentAndTyped(t *testing.T) {
	if !storedDecodeError(fmt.Errorf("wrapped: %w", mkq.ErrJobDecode)) {
		t.Fatal("mkq v1.8 typed decode category lost")
	}
	for _, data := range []string{`{`, `{"generation":"broken"}`} {
		var j jobqueue.Job
		err := json.Unmarshal([]byte(data), &j)
		if err == nil || !storedDecodeError(fmt.Errorf("wrapped: %w", err)) {
			t.Fatal("decode corruption not classified", err)
		}
	}
	for _, err := range []error{context.Canceled, context.DeadlineExceeded, errors.New("redis unavailable"), errors.New("json syntax error")} {
		if storedDecodeError(err) {
			t.Fatal("transient or untyped error classified as corruption", err)
		}
	}
}
