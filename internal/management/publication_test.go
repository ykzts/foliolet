package management

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ykzts/foliolet/internal/files"
	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

func TestPublicationEventsRecordOnlyCommittedTransitions(t *testing.T) {
	fixture, _, err := seed.Load(filepath.Join("..", "..", "testdata", "seeds", "populated"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.Context(), fixture)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	handler := Handler(http.NotFoundHandler(), db, &files.Library{}, fixture.Environment, false)
	const path = "/spaces/fixtures/environments/main/entries/"
	call := func(method, path, version, body string, wantStatus int) {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
		req.Host = "localhost"
		req.Header.Set("Accept", mediaType)
		if version != "" {
			req.Header.Set(versionHeader, version)
		}
		result := httptest.NewRecorder()
		handler.ServeHTTP(result, req)
		if result.Code != wantStatus {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, result.Code, wantStatus, result.Body)
		}
	}
	noEventAfter := func(sequence int64) {
		t.Helper()
		if event, err := db.NextEvent(t.Context(), sequence); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("expected no event after %d, got %+v (%v)", sequence, event, err)
		}
	}

	call(http.MethodPut, path+"draft/published", "1", "", http.StatusUnprocessableEntity)
	call(http.MethodPut, path+"draft/published", "", "", http.StatusBadRequest)
	call(http.MethodPut, path+"draft/published", "1", `{"locales":["en-US"]}`, http.StatusBadRequest)
	noEventAfter(0)

	call(http.MethodPut, path+"draft", "1", `{"fields":{"title":{"en-US":"A","en-GB":"A","fr-CA":"A"}}}`, http.StatusOK)
	call(http.MethodPut, path+"draft/published", "1", "", http.StatusConflict)
	call(http.MethodPut, path+"draft/published", "2", "", http.StatusOK)
	call(http.MethodDelete, path+"draft/published", "2", "", http.StatusConflict)
	call(http.MethodDelete, path+"draft/published", "3", "", http.StatusOK)
	call(http.MethodDelete, path+"draft/published", "", "", http.StatusNotFound)

	saved, err := db.NextEvent(t.Context(), 0)
	if err != nil || saved.Topic != "ContentManagement.Entry.save" {
		t.Fatalf("expected a save after the accepted draft edit, got %+v (%v)", saved, err)
	}
	published, err := db.NextEvent(t.Context(), saved.Sequence)
	if err != nil {
		t.Fatal(err)
	}
	unpublished, err := db.NextEvent(t.Context(), published.Sequence)
	if err != nil {
		t.Fatal(err)
	}
	if published.Topic != "ContentManagement.Entry.publish" || unpublished.Topic != "ContentManagement.Entry.unpublish" {
		t.Fatalf("unexpected publication events: %+v, %+v", published, unpublished)
	}
	var publication, tombstone resourceResponse
	if err := json.Unmarshal(published.Payload, &publication); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(unpublished.Payload, &tombstone); err != nil {
		t.Fatal(err)
	}
	if publication.Sys.PublishedVersion != 2 || string(publication.Fields["title"]["en-US"]) != `"A"` {
		t.Fatalf("event lost the published snapshot: %s", published.Payload)
	}
	if tombstone.Sys.Type != "DeletedEntry" || tombstone.Sys.ID != "draft" || tombstone.Fields != nil {
		t.Fatalf("unexpected tombstone: %s", unpublished.Payload)
	}
	noEventAfter(unpublished.Sequence)
}
