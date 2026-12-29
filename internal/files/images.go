package files

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/draw"
)

const (
	maxImageDimension = 4000
	maxImagePixels    = 4_000_000
	maxImageBytes     = 32 << 20
)

func imageWidth(rawQuery string) (int, error) {
	// URL.Query silently drops malformed values. Check w directly and leave
	// unrelated query parameters alone, as for requests for the original file.
	var width uint64
	for part := range strings.SplitSeq(rawQuery, "&") {
		key, value, _ := strings.Cut(part, "=")
		name, err := url.QueryUnescape(key)
		if err != nil || name != "w" {
			continue
		}
		if width != 0 {
			return 0, errors.New("specify w only once")
		}
		decoded, err := url.QueryUnescape(value)
		if err != nil {
			return 0, errors.New("invalid escaping in w")
		}
		width, err = strconv.ParseUint(decoded, 10, 16)
		if err != nil || width == 0 || width > maxImageDimension {
			return 0, fmt.Errorf("w must be an integer from 1 to %d", maxImageDimension)
		}
	}
	return int(width), nil
}

func serveResizedImage(w http.ResponseWriter, r *http.Request, source io.Reader, size int64, width int) {
	if size > maxImageBytes {
		http.Error(w, "The source image exceeds 32 MiB.", http.StatusRequestEntityTooLarge)
		return
	}
	// Decode the same bounded snapshot whose dimensions were checked, even if
	// the local file is edited during the request.
	input, err := io.ReadAll(io.LimitReader(source, maxImageBytes+1))
	if err != nil {
		http.Error(w, "Could not read the source image.", http.StatusInternalServerError)
		return
	}
	if len(input) > maxImageBytes {
		http.Error(w, "The source image exceeds 32 MiB.", http.StatusRequestEntityTooLarge)
		return
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(input))
	if err != nil || (format != "png" && format != "jpeg") {
		http.Error(w, "Image transformations require a valid PNG or JPEG source.", http.StatusUnsupportedMediaType)
		return
	}
	if config.Width <= 0 || config.Height <= 0 || config.Width > maxImageDimension ||
		config.Height > maxImageDimension || config.Width*config.Height > maxImagePixels {
		http.Error(w, "The source image exceeds the dimension or pixel limit.", http.StatusRequestEntityTooLarge)
		return
	}
	img, _, err := image.Decode(bytes.NewReader(input))
	if err != nil {
		http.Error(w, "Could not decode the source image.", http.StatusUnsupportedMediaType)
		return
	}
	output := input
	if bounds := img.Bounds(); width < bounds.Dx() {
		height := max(1, (bounds.Dy()*width+bounds.Dx()/2)/bounds.Dx())
		resized := image.NewNRGBA(image.Rect(0, 0, width, height))
		draw.BiLinear.Scale(resized, resized.Bounds(), img, bounds, draw.Src, nil)
		var encoded bytes.Buffer
		if format == "jpeg" {
			err = jpeg.Encode(&encoded, resized, &jpeg.Options{Quality: 90})
		} else {
			err = png.Encode(&encoded, resized)
		}
		if err != nil {
			http.Error(w, "Could not encode the resized image.", http.StatusInternalServerError)
			return
		}
		output = encoded.Bytes()
	}
	w.Header().Set("Content-Type", "image/"+format)
	w.Header().Set("ETag", fmt.Sprintf(`"%x"`, sha256.Sum256(output)))
	w.Header().Add("Access-Control-Expose-Headers", "ETag")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(output))
}
