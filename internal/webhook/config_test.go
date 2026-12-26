package webhook

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestConfigRequiresOptInForExternalDestinations(t *testing.T) {
	for _, tc := range []struct {
		url           string
		allowExternal bool
		allowed       bool
	}{
		{"http://localhost:8080/events", false, true},
		{"http://127.0.0.1:8080/events", false, true},
		{"http://[::1]:8080/events", false, true},
		{"http://external.example/events", false, false},
		{"https://external.example/events", true, true},
		{"file:///tmp/events", true, false},
		{"http://user:secret@localhost/events", true, false},
	} {
		t.Run(tc.url, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "webhooks.json")
			data, err := json.Marshal([]map[string]any{{
				"name": "test", "url": tc.url, "topics": []string{"ContentManagement.Entry.publish"},
			}})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path, tc.allowExternal); (err == nil) != tc.allowed {
				t.Fatalf("Load allowed = %v, want %v (error: %v)", err == nil, tc.allowed, err)
			}
		})
	}
}
