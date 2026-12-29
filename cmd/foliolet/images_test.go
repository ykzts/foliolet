package main

import (
	"bytes"
	"encoding/json"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/ykzts/foliolet/internal/store"
)

func TestLocalImageResizing(t *testing.T) {
	seedPath := filepath.Join("..", "..", "examples", "nextjs", "seed")
	assetFiles := filepath.Join(seedPath, "files")
	var stderr bytes.Buffer
	fixture, err := loadFixture(seedPath, "", assetFiles, &stderr)
	if err != nil {
		t.Fatal(err)
	}
	instance := instance{startup: fixture, stderr: &stderr}
	if err := instance.open(t.Context(), "", assetFiles, "", store.FileOptions{}); err != nil {
		t.Fatal(err)
	}
	app := instance.application(t.Context())
	t.Cleanup(func() {
		if err := app.Close(); err != nil {
			t.Error(err)
		}
	})

	for _, listener := range []struct {
		name    string
		handler http.Handler
	}{
		{"Delivery", app.Handler},
		{"Preview", app.Preview},
	} {
		t.Run(listener.name, func(t *testing.T) {
			server := httptest.NewServer(listener.handler)
			defer server.Close()
			get := func(method, path string, headers http.Header, status int) (http.Header, []byte) {
				t.Helper()
				req, err := http.NewRequestWithContext(t.Context(), method, server.URL+path, nil)
				if err != nil {
					t.Fatal(err)
				}
				req.Header = headers
				res, err := server.Client().Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer res.Body.Close()
				body, err := io.ReadAll(res.Body)
				if err != nil {
					t.Fatal(err)
				}
				if res.StatusCode != status {
					t.Fatalf("%s %s: status %d, want %d: %q", method, path, res.StatusCode, status, body)
				}
				return res.Header, body
			}
			_, asset := get(http.MethodGet, "/spaces/demo/environments/main/assets/cover", nil, http.StatusOK)
			var cover struct {
				Fields struct{ File struct{ URL string } }
			}
			if err := json.Unmarshal(asset, &cover); err != nil {
				t.Fatal(err)
			}
			assetURL, err := url.Parse(cover.Fields.File.URL)
			if err != nil || !strings.HasPrefix(cover.Fields.File.URL, server.URL+"/files/") {
				t.Fatalf("unexpected asset URL %q: %v", cover.Fields.File.URL, err)
			}
			path := assetURL.EscapedPath()
			assertPNG := func(header http.Header, body []byte, width, height int) {
				t.Helper()
				img, format, err := image.Decode(bytes.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				if format != "png" || header.Get("Content-Type") != "image/png" || img.Bounds().Size() != image.Pt(width, height) {
					t.Fatalf("image is %s (%s), %v", format, header.Get("Content-Type"), img.Bounds().Size())
				}
			}
			originalHeader, original := get(http.MethodGet, path, nil, http.StatusOK)
			assertPNG(originalHeader, original, 480, 270)
			_, unchanged := get(http.MethodGet, path+"?fm=webp&w=600", nil, http.StatusOK)
			if !bytes.Equal(unchanged, original) {
				t.Error("a width larger than the source should preserve the original bytes")
			}

			resizedPath := path + "?w=100"
			resizedHeader, resized := get(http.MethodGet, resizedPath, nil, http.StatusOK)
			assertPNG(resizedHeader, resized, 100, 56)
			mixedHeader, mixed := get(http.MethodGet, path+"?%77=100&fm=webp", nil, http.StatusOK)
			assertPNG(mixedHeader, mixed, 100, 56)
			etag := resizedHeader.Get("ETag")
			if etag == "" || etag != mixedHeader.Get("ETag") || resizedHeader.Get("Cache-Control") != "no-cache" || resizedHeader.Get("Last-Modified") != "" {
				t.Fatalf("unexpected headers for resized image: %v", resizedHeader)
			}
			head, body := get(http.MethodHead, resizedPath, nil, http.StatusOK)
			if head.Get("Content-Length") != strconv.Itoa(len(resized)) || head.Get("ETag") != etag || head.Get("Content-Type") != "image/png" || len(body) != 0 {
				t.Fatalf("unexpected HEAD headers or body: %v, %d bytes", head, len(body))
			}
			rangeHeader, fragment := get(http.MethodGet, resizedPath, http.Header{"Range": {"bytes=0-7"}}, http.StatusPartialContent)
			if rangeHeader.Get("Content-Range") != "bytes 0-7/"+strconv.Itoa(len(resized)) || !bytes.Equal(fragment, resized[:8]) {
				t.Fatalf("unexpected byte range: %v, %x", rangeHeader, fragment)
			}
			get(http.MethodGet, resizedPath, http.Header{"If-None-Match": {etag}}, http.StatusNotModified)
			get(http.MethodGet, path+"?w=101", http.Header{"If-None-Match": {etag}}, http.StatusOK)
			for _, invalid := range []string{"w=", "w=0", "w=-1", "w=100.5", "w=4001", "w=%zz", "w=100&%77=100"} {
				get(http.MethodGet, path+"?"+invalid, nil, http.StatusBadRequest)
			}
		})
	}
}
