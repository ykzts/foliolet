package files

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestResizeJPEG(t *testing.T) {
	var source bytes.Buffer
	if err := jpeg.Encode(&source, image.NewRGBA(image.Rect(0, 0, 8, 2)), nil); err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	serveResizedImage(response, httptest.NewRequest(http.MethodGet, "/files/photo.jpeg?w=1", nil), &source, int64(source.Len()), 1)
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("status %d, Content-Type %s", response.Code, response.Header().Get("Content-Type"))
	}
	img, err := jpeg.Decode(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if size := img.Bounds().Size(); size != image.Pt(1, 1) {
		t.Errorf("dimensions %v, want (1,1)", size)
	}
}

func TestResizeImageRejectsUnsupportedAndOversizedSources(t *testing.T) {
	for _, tc := range []struct {
		name   string
		image  image.Image
		size   int64
		status int
	}{
		{"unsupported", nil, 0, http.StatusUnsupportedMediaType},
		{"file size", nil, maxImageBytes + 1, http.StatusRequestEntityTooLarge},
		{"dimension", image.NewGray(image.Rect(0, 0, 1, maxImageDimension+1)), 0, http.StatusRequestEntityTooLarge},
		{"pixels", image.NewGray(image.Rect(0, 0, 2001, 2000)), 0, http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var source bytes.Buffer
			if tc.image != nil {
				if err := png.Encode(&source, tc.image); err != nil {
					t.Fatal(err)
				}
			} else {
				source.WriteString(`<svg xmlns="http://www.w3.org/2000/svg"/>`)
			}
			response := httptest.NewRecorder()
			serveResizedImage(response, httptest.NewRequest(http.MethodGet, "/files/image?w=1", nil), &source, max(tc.size, int64(source.Len())), 1)
			if response.Code != tc.status {
				t.Errorf("status %d, want %d", response.Code, tc.status)
			}
		})
	}
}
