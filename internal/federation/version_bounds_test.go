package federation

import "testing"

func TestObjectVersionRejectsNanosecondOverflow(t *testing.T) {
	for _, date := range []string{"0002-01-01T00:00:00Z", "1600-01-01T00:00:00Z", "9999-01-01T00:00:00Z"} {
		if _, err := (Note{Updated: date}).Version(); err == nil {
			t.Fatalf("overflow-prone date accepted: %s", date)
		}
	}
}
