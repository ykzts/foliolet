package delivery

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"

	"github.com/ykzts/foliolet/internal/files"
	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
	"github.com/ykzts/foliolet/internal/systime"
)

var errInvalidSyncToken = errors.New("sync_token is invalid or was issued before a reset; " +
	"discard the local copy and synchronize again with initial=true")

// syncCursor is the state in a sync token. A traversal returns the changes
// after After and up to Until in commit order. Changes committed while a client
// pages have later sequences, so they belong to the next synchronization.
type syncCursor struct {
	Type        string `json:"type,omitempty"`
	ContentType string `json:"contentType,omitempty"`
	Limit       int    `json:"limit"`
	// Initial leaves out earlier deletions, unless Type selects them.
	Initial bool  `json:"initial,omitempty"`
	After   int64 `json:"after"`
	// Until is zero in the token of a nextSyncUrl.
	Until int64 `json:"until,omitempty"`
}

type syncPage struct {
	Sys         responseSys `json:"sys"`
	Items       []any       `json:"items"`
	NextPageURL string      `json:"nextPageUrl,omitempty"`
	NextSyncURL string      `json:"nextSyncUrl,omitempty"`
}

type deletedResource struct {
	Sys deletedSys `json:"sys"`
}

type deletedSys struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Space       link   `json:"space"`
	Environment link   `json:"environment"`
	Revision    int    `json:"revision"`
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt"`
	DeletedAt   string `json:"deletedAt"`
}

func (api delivery) sync(w http.ResponseWriter, r *http.Request) {
	scope := api.scope(r)
	token, cursor, err := parseSyncQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "InvalidQuery", "The query was invalid.", errorDetails{Reason: err.Error()})
		return
	}

	var page syncPage
	err = api.database.Transact(r.Context(), func(tx *store.Tx) error {
		catalog, err := tx.Catalog(scope)
		if err != nil {
			return err
		}
		key, latest, err := tx.SyncState(scope)
		if err != nil {
			return err
		}
		if token != "" {
			if cursor, err = decodeSyncToken(key, token); err != nil {
				return err
			}
			// A file restored from an older copy has fewer changes.
			if max(cursor.After, cursor.Until) > latest {
				return errInvalidSyncToken
			}
		} else if cursor.ContentType != "" && !slices.ContainsFunc(catalog.ContentTypes, func(model seed.ContentType) bool {
			return model.ID == cursor.ContentType
		}) {
			return fmt.Errorf("%w: unknown content type %q", errInvalidSearch, cursor.ContentType)
		}
		if cursor.Until == 0 {
			cursor.Until = latest
		}

		items, next, err := api.readChanges(r, tx, scope, catalog, cursor)
		if err != nil {
			return err
		}
		location := files.RequestBase(r) + r.URL.EscapedPath() + "?sync_token=" + encodeSyncToken(key, next)
		page = syncPage{Sys: responseSys{Type: "Array"}, Items: items}
		if next.Until != 0 {
			page.NextPageURL = location
		} else {
			page.NextSyncURL = location
		}
		return nil
	})
	switch {
	case errors.Is(err, errInvalidSyncToken), errors.Is(err, errInvalidSearch):
		writeError(w, http.StatusBadRequest, "InvalidQuery", "The query was invalid.", errorDetails{Reason: err.Error()})
	case errors.Is(err, sql.ErrNoRows):
		writeError(w, http.StatusNotFound, "NotFound", "The resource could not be found.",
			errorDetails{Space: scope.Space, Environment: scope.Environment})
	case err != nil:
		writeError(w, http.StatusInternalServerError, "ServerError", "The request could not be completed.", errorDetails{})
	default:
		writeJSON(w, http.StatusOK, page)
	}
}

// readChanges returns one page and the cursor that follows it.
func (api delivery) readChanges(r *http.Request, tx *store.Tx, scope store.Scope, catalog store.Catalog, cursor syncCursor) ([]any, syncCursor, error) {
	locale, err := selectLocale(catalog, "*")
	if err != nil {
		return nil, syncCursor{}, err
	}
	changes, err := tx.Changes(scope, cursor.filter(), cursor.After, cursor.Until, cursor.Limit+1)
	if err != nil {
		return nil, syncCursor{}, err
	}
	next := cursor
	if len(changes) > cursor.Limit {
		changes = changes[:cursor.Limit]
		next.After = changes[len(changes)-1].Sequence
	} else {
		next.After, next.Until, next.Initial = cursor.Until, 0, false
	}

	items := make([]any, 0, len(changes))
	for _, change := range changes {
		if !change.DeletedAt.IsZero() {
			items = append(items, deletedItem(scope, change))
			continue
		}
		item, err := readResource(tx, store.PublishedView, scope, change.Kind, change.ID, locale)
		if err != nil {
			// The change names a published resource, so this is not a client error.
			return nil, syncCursor{}, fmt.Errorf("read changed %s %q: %v", change.Kind, change.ID, err)
		}
		published := []resource{item}
		api.expandFiles(r, published)
		items = append(items, published[0])
	}
	return items, next, nil
}

func deletedItem(scope store.Scope, change store.Change) deletedResource {
	deletedAt := systime.Format(change.DeletedAt)
	return deletedResource{Sys: deletedSys{
		ID: change.ID, Type: "Deleted" + string(change.Kind),
		Space: resourceLink("Space", scope.Space), Environment: resourceLink("Environment", scope.Environment),
		Revision: change.Revision, CreatedAt: systime.Format(change.FirstPublishedAt),
		UpdatedAt: deletedAt, DeletedAt: deletedAt,
	}}
}

func (cursor syncCursor) filter() store.ChangeFilter {
	switch cursor.Type {
	case "Entry":
		return store.ChangeFilter{Kind: store.Entry, ContentType: cursor.ContentType, Published: true}
	case "Asset":
		return store.ChangeFilter{Kind: store.Asset, Published: true}
	case "Deletion":
		return store.ChangeFilter{Deleted: true}
	case "DeletedEntry":
		return store.ChangeFilter{Kind: store.Entry, Deleted: true}
	case "DeletedAsset":
		return store.ChangeFilter{Kind: store.Asset, Deleted: true}
	default:
		return store.ChangeFilter{Published: true, Deleted: !cursor.Initial}
	}
}

// parseSyncQuery returns the token of a continued synchronization or the cursor
// of an initial one.
func parseSyncQuery(raw string) (string, syncCursor, error) {
	query, err := url.ParseQuery(raw)
	if err != nil {
		return "", syncCursor{}, fmt.Errorf("malformed query parameters: %w", err)
	}
	query.Del("access_token")
	for _, name := range slices.Sorted(maps.Keys(query)) {
		if len(query[name]) != 1 {
			return "", syncCursor{}, fmt.Errorf("%s expects one value", name)
		}
	}
	if query.Has("sync_token") {
		if len(query) != 1 {
			return "", syncCursor{}, errors.New("sync_token keeps the options of the initial synchronization and cannot be combined with others")
		}
		if query.Get("sync_token") == "" {
			return "", syncCursor{}, errInvalidSyncToken
		}
		return query.Get("sync_token"), syncCursor{}, nil
	}
	if query.Get("initial") != "true" {
		return "", syncCursor{}, errors.New("sync expects initial=true or a sync_token")
	}

	cursor := syncCursor{Initial: true, Limit: collectionLimit}
	for _, name := range slices.Sorted(maps.Keys(query)) {
		value := query.Get(name)
		switch name {
		case "initial":
		case "limit":
			limit, err := boundedInteger(name, value, maxCollectionLimit)
			if err != nil || limit == 0 {
				return "", syncCursor{}, fmt.Errorf("limit expects an integer from 1 to %d", maxCollectionLimit)
			}
			cursor.Limit = limit
		case "type":
			switch value {
			case "all":
			case "Entry", "Asset", "Deletion", "DeletedEntry", "DeletedAsset":
				cursor.Type = value
			default:
				return "", syncCursor{}, fmt.Errorf("unsupported type %q", value)
			}
		case "content_type":
			if !seed.ValidID(value) {
				return "", syncCursor{}, errors.New("content_type expects one content type ID")
			}
			cursor.ContentType = value
		default:
			return "", syncCursor{}, fmt.Errorf("unsupported query option %q", name)
		}
	}
	if cursor.ContentType != "" && cursor.Type != "Entry" {
		return "", syncCursor{}, errors.New("content_type requires type=Entry")
	}
	return "", cursor, nil
}

// syncTokenEncoding only uses characters that need no escaping in a query,
// because the Delivery SDK does not decode the token of a URL.
var syncTokenEncoding = base64.RawURLEncoding.Strict()

// encodeSyncToken authenticates the cursor with the key of its scope, so that a
// token cannot be altered or used in another scope or after a reset.
func encodeSyncToken(key string, cursor syncCursor) string {
	data, _ := json.Marshal(cursor) // Its field types cannot fail to encode.
	return syncTokenEncoding.EncodeToString(append(syncSignature(key, data), data...))
}

func decodeSyncToken(key, token string) (syncCursor, error) {
	signed, err := syncTokenEncoding.DecodeString(token)
	if err != nil || len(signed) < sha256.Size {
		return syncCursor{}, errInvalidSyncToken
	}
	signature, data := signed[:sha256.Size], signed[sha256.Size:]
	if !hmac.Equal(signature, syncSignature(key, data)) {
		return syncCursor{}, errInvalidSyncToken
	}
	var cursor syncCursor
	if err := json.Unmarshal(data, &cursor); err != nil {
		return syncCursor{}, errInvalidSyncToken
	}
	return cursor, nil
}

func syncSignature(key string, data []byte) []byte {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write(data)
	return mac.Sum(nil)
}
