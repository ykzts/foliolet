package webhook

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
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

func TestConfigSelectsDeliveryPolicy(t *testing.T) {
	for _, tc := range []struct {
		options string
		want    *subscription
	}{
		{``, &subscription{timeout: 2 * time.Second}},
		{`,"retryPolicy":"none","timeoutMs":50`, &subscription{timeout: 50 * time.Millisecond}},
		{`,"retryPolicy":"contentful"`, &subscription{timeout: 2 * time.Second, retries: 2, retryDelay: 30 * time.Second}},
		{`,"retryPolicy":"contentful","retryDelayMs":0,"duplicates":1`, &subscription{timeout: 2 * time.Second, retries: 2, duplicates: 1}},
		{`,"retryPolicy":"forever"`, nil},
		{`,"retryDelayMs":10`, nil},
		{`,"retryPolicy":"contentful","retryDelayMs":-1`, nil},
		{`,"retryPolicy":"contentful","retryDelayMs":30001`, nil},
		{`,"timeoutMs":0`, nil},
		{`,"timeoutMs":30001`, nil},
		{`,"duplicates":-1`, nil},
		{`,"duplicates":11`, nil},
	} {
		t.Run(tc.options, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "webhooks.json")
			data := `[{"name":"test","url":"http://127.0.0.1:9000","topics":["ContentManagement.Entry.publish"]` + tc.options + `}]`
			if err := os.WriteFile(path, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			config, err := Load(path, false)
			if tc.want == nil {
				if err == nil {
					t.Fatal("expected an invalid delivery policy")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got := config.subscriptions[0]
			if got.timeout != tc.want.timeout || got.retries != tc.want.retries ||
				got.retryDelay != tc.want.retryDelay || got.duplicates != tc.want.duplicates {
				t.Errorf("policy = %+v, want %+v", got, *tc.want)
			}
		})
	}
}
