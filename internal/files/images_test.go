package files

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/ykzts/foliolet/internal/seed"
)

func TestResizeJPEG(t *testing.T) {
	var source bytes.Buffer
	if err := jpeg.Encode(&source, image.NewRGBA(image.Rect(0, 0, 8, 2)), nil); err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	options := imageOptions{size: image.Pt(1, 0)}
	options.serve(response, httptest.NewRequest(http.MethodGet, "/files/photo.jpeg?w=1", nil), bytes.NewReader(source.Bytes()), int64(source.Len()))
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
	response = httptest.NewRecorder()
	options = imageOptions{format: "png"}
	options.serve(response, httptest.NewRequest(http.MethodGet, "/files/photo.jpeg?fm=png", nil), &source, int64(source.Len()))
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("status %d, Content-Type %s", response.Code, response.Header().Get("Content-Type"))
	}
	converted, err := png.Decode(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if size := converted.Bounds().Size(); size != image.Pt(8, 2) {
		t.Errorf("dimensions %v, want (8,2)", size)
	}
}

func TestJPEGQualityWithoutResizing(t *testing.T) {
	directory := t.TempDir()
	var source bytes.Buffer
	if err := jpeg.Encode(&source, image.NewRGBA(image.Rect(0, 0, 8, 2)), nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "photo.jpg"), source.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	const path = "/files/photo/0/photo.jpg"
	library, err := Open(directory, map[string]seed.LocalFile{
		path: {Name: "photo.jpg", ContentType: "image/jpeg"},
	}, "", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer library.Close()
	mux := http.NewServeMux()
	library.Register(mux)
	for _, query := range []string{"?q=1", "?q=100"} {
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path+query, nil))
		if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "image/jpeg" || response.Header().Get("ETag") == "" {
			t.Fatalf("%s: status %d, headers %v", query, response.Code, response.Header())
		}
		if bytes.Equal(response.Body.Bytes(), source.Bytes()) {
			t.Fatalf("%s: expected the JPEG to be re-encoded", query)
		}
		output, err := jpeg.Decode(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		if size := output.Bounds().Size(); size != image.Pt(8, 2) {
			t.Errorf("%s: dimensions %v, want (8,2)", query, size)
		}
	}
}

func TestImageFitting(t *testing.T) {
	const opaque = 255
	red := color.NRGBA{R: opaque, A: opaque}
	img := image.NewNRGBA(image.Rect(0, 0, 60, 20))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.NRGBA{B: opaque, A: opaque}), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(20, 0, 40, 20), image.NewUniform(red), image.Point{}, draw.Src)
	var input bytes.Buffer
	if err := png.Encode(&input, img); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		options imageOptions
		at      image.Point
		want    color.NRGBA
	}{
		{"fill crops to center", imageOptions{size: image.Pt(20, 20), fit: "fill"}, image.Pt(0, 0), red},
		{"pad uses transparent PNG", imageOptions{size: image.Pt(60, 60), fit: "pad"}, image.Pt(30, 0), color.NRGBA{}},
		{"pad centers the source", imageOptions{size: image.Pt(60, 60), fit: "pad"}, image.Pt(30, 30), red},
		{"pad uses white JPEG", imageOptions{size: image.Pt(60, 60), fit: "pad", format: "jpeg"}, image.Pt(30, 0), color.NRGBA{R: opaque, G: opaque, B: opaque, A: opaque}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			tc.options.serve(response, httptest.NewRequest(http.MethodGet, "/files/photo.png", nil), bytes.NewReader(input.Bytes()), int64(input.Len()))
			if response.Code != http.StatusOK {
				t.Fatalf("status %d, want %d", response.Code, http.StatusOK)
			}
			output, _, err := image.Decode(response.Body)
			if err != nil {
				t.Fatal(err)
			}
			if got := color.NRGBAModel.Convert(output.At(tc.at.X, tc.at.Y)); got != tc.want {
				t.Errorf("pixel at %v is %v, want %v", tc.at, got, tc.want)
			}
		})
	}
}

func TestImageTransformRejectsUnsupportedAndOversizedSources(t *testing.T) {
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
			options := imageOptions{size: image.Pt(1, 0)}
			options.serve(response, httptest.NewRequest(http.MethodGet, "/files/image?w=1", nil), &source, max(tc.size, int64(source.Len())))
			if response.Code != tc.status {
				t.Errorf("status %d, want %d", response.Code, tc.status)
			}
		})
	}
}
