package management

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ykzts/foliolet/internal/files"
	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

func TestWebhookWritesAcceptOnlyTheSupportedSubset(t *testing.T) {
	db, err := store.Open(t.Context(), &seed.Seed{Space: "fixtures", Environment: "main"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	const url, topics = `"url":"http://127.0.0.1:9000"`, `"topics":["Entry.publish"]`
	with := func(properties string) string { return `{"name":"a",` + url + `,` + topics + properties + `}` }
	filter := func(expression string) string { return with(`,"filters":[` + expression + `]`) }
	for _, tc := range []struct {
		name, body string
		external   bool
		status     int
		message    string
	}{
		{"minimal", with(""), false, http.StatusCreated, `"filters":null,"headers":[],"active":true`},
		{"unused settings", with(`,"active":false,"headers":[],"transformation":null,"httpBasicUsername":null,"filters":[]`), false, http.StatusCreated, `"filters":[],"headers":[],"active":false`},
		{"wildcards", `{"name":"a",` + url + `,"topics":["Entry.*","*.publish","*.*"]}`, false, http.StatusCreated, ""},
		{"equals", filter(`{"equals":[{"doc":"sys.environment.sys.id"},"main"]}`), false, http.StatusCreated, ""},
		{"not in", filter(`{"not":{"in":[{"doc":"sys.environment.sys.id"},["main","staging"]]}}`), false, http.StatusCreated, ""},
		{"external opt-in", `{"name":"a","url":"https://receiver.example/","topics":["Entry.publish"]}`, true, http.StatusCreated, ""},

		{"external", `{"name":"a","url":"https://receiver.example/","topics":["Entry.publish"]}`, false, http.StatusBadRequest, "--allow-external-webhooks"},
		{"URL credentials", `{"name":"a","url":"http://user:secret@127.0.0.1/","topics":["Entry.publish"]}`, true, http.StatusBadRequest, "user credentials"},
		{"URL template", `{"name":"a","url":"http://127.0.0.1/{ /payload/sys/id }","topics":["Entry.publish"]}`, false, http.StatusBadRequest, "templates"},
		{"no URL", `{"name":"a",` + topics + `}`, false, http.StatusBadRequest, "absolute HTTP or HTTPS URL"},
		{"no name", `{` + url + `,` + topics + `}`, false, http.StatusBadRequest, "name"},
		{"no topics", `{"name":"a",` + url + `,"topics":[]}`, false, http.StatusBadRequest, "topic"},
		{"unsupported type", `{"name":"a",` + url + `,"topics":["ContentType.publish"]}`, false, http.StatusBadRequest, "ContentType.publish"},
		{"unsupported action", `{"name":"a",` + url + `,"topics":["Entry.archive"]}`, false, http.StatusBadRequest, "Entry.archive"},
		{"prefixed topic", `{"name":"a",` + url + `,"topics":["ContentManagement.Entry.publish"]}`, false, http.StatusBadRequest, "ContentManagement.Entry.publish"},
		{"headers", with(`,"headers":[{"key":"X-Token","value":"secret"}]`), false, http.StatusBadRequest, "headers"},
		{"transformation", with(`,"transformation":{"method":"GET"}`), false, http.StatusBadRequest, "transformations"},
		{"basic credentials", with(`,"httpBasicUsername":"user","httpBasicPassword":"secret"`), false, http.StatusBadRequest, "credentials"},
		{"unknown property", with(`,"retryPolicy":"contentful"`), false, http.StatusBadRequest, "retryPolicy"},
		{"trailing data", with("") + `{}`, false, http.StatusBadRequest, "one JSON object"},
		{"other document", filter(`{"equals":[{"doc":"sys.contentType.sys.id"},"article"]}`), false, http.StatusBadRequest, "filter 1"},
		{"regexp", filter(`{"regexp":[{"doc":"sys.environment.sys.id"},{"pattern":"main"}]}`), false, http.StatusBadRequest, "filter 1"},
		{"two operators", filter(`{"equals":[{"doc":"sys.environment.sys.id"},"main"],"in":[{"doc":"sys.environment.sys.id"},["main"]]}`), false, http.StatusBadRequest, "filter 1"},
		{"empty in", filter(`{"in":[{"doc":"sys.environment.sys.id"},[]]}`), false, http.StatusBadRequest, "filter 1"},
		{"double not", filter(`{"not":{"not":{"equals":[{"doc":"sys.environment.sys.id"},"main"]}}}`), false, http.StatusBadRequest, "filter 1"},
		{"null filter", filter(`null`), false, http.StatusBadRequest, "filter 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost,
				"/spaces/fixtures/webhook_definitions", strings.NewReader(tc.body))
			req.Host = "localhost"
			req.Header.Set("Accept", mediaType)
			result := httptest.NewRecorder()
			Handler(http.NotFoundHandler(), db, &files.Library{}, "main", tc.external).ServeHTTP(result, req)
			if result.Code != tc.status || !strings.Contains(result.Body.String(), tc.message) {
				t.Fatalf("got %d, want %d with %q: %s", result.Code, tc.status, tc.message, result.Body)
			}
			if strings.Contains(result.Body.String(), "secret") {
				t.Errorf("response repeats a credential: %s", result.Body)
			}
		})
	}
}
