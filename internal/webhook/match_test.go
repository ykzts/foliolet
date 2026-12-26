package webhook

import (
	"encoding/json"
	"testing"

	"github.com/ykzts/foliolet/internal/seed"
)

func TestMatchCombinesActiveStateTopicsAndFilters(t *testing.T) {
	const (
		equalsMain = `{"equals":[{"doc":"sys.environment.sys.id"},"main"]}`
		inOther    = `{"in":[{"doc":"sys.environment.sys.id"},["master","staging"]]}`
	)
	for _, tc := range []struct {
		name        string
		inactive    bool
		topic       string
		filters     string
		environment string
		want        bool
	}{
		{"exact topic", false, "Entry.publish", `[]`, "main", true},
		{"other action", false, "Entry.save", `[]`, "main", false},
		{"other type", false, "Asset.publish", `[]`, "main", false},
		{"any action", false, "Entry.*", `[]`, "main", true},
		{"any action of another type", false, "Asset.*", `[]`, "main", false},
		{"any type", false, "*.publish", `[]`, "main", true},
		{"any type with another action", false, "*.unpublish", `[]`, "main", false},
		{"inactive", true, "*.*", `[]`, "main", false},
		{"no filters outside master", false, "*.*", `null`, "main", false},
		{"no filters in master", false, "*.*", `null`, "master", true},
		{"equals", false, "*.*", `[` + equalsMain + `]`, "main", true},
		{"equals another environment", false, "*.*", `[` + equalsMain + `]`, "master", false},
		{"in", false, "*.*", `[` + inOther + `]`, "staging", true},
		{"not in", false, "*.*", `[{"not":` + inOther + `}]`, "main", true},
		{"not equals", false, "*.*", `[{"not":` + equalsMain + `}]`, "main", false},
		{"every filter must match", false, "*.*", `[` + equalsMain + `,` + inOther + `]`, "main", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var filters []json.RawMessage
			if err := json.Unmarshal([]byte(tc.filters), &filters); err != nil {
				t.Fatal(err)
			}
			webhook := seed.Webhook{Active: !tc.inactive, Topics: []string{tc.topic}, Filters: filters}
			if got := len(Match([]seed.Webhook{webhook}, tc.environment, "Entry.publish")) == 1; got != tc.want {
				t.Errorf("matched = %v, want %v", got, tc.want)
			}
		})
	}
}
