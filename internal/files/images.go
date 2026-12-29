package files

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/draw"
)

const (
	maxImageDimension  = 4000
	maxImagePixels     = 4_000_000
	maxImageBytes      = 32 << 20
	defaultJPEGQuality = 90
)

type imageOptions struct {
	size    image.Point
	fit     string
	format  string
	quality int
}

func parseImageOptions(rawQuery string) (imageOptions, []string, error) {
	// URL.Query silently drops malformed values. Parse the options we handle
	// explicitly and leave unrelated query parameters alone.
	values := make(map[string]string)
	ignored := make(map[string]bool)
	for part := range strings.SplitSeq(rawQuery, "&") {
		key, value, _ := strings.Cut(part, "=")
		name, err := url.QueryUnescape(key)
		if err != nil {
			continue
		}
		switch name {
		case "w", "h", "fit", "fm", "q":
			if _, exists := values[name]; exists {
				return imageOptions{}, nil, fmt.Errorf("specify %s only once", name)
			}
			decoded, err := url.QueryUnescape(value)
			if err != nil || strings.Contains(value, ";") {
				return imageOptions{}, nil, fmt.Errorf("invalid query encoding for %s", name)
			}
			values[name] = decoded
		case "bg", "f", "fl", "r":
			ignored[name] = true
		}
	}
	var options imageOptions
	for _, dimension := range []struct {
		name string
		axis *int
	}{{"w", &options.size.X}, {"h", &options.size.Y}} {
		if value, ok := values[dimension.name]; ok {
			pixels, err := strconv.ParseUint(value, 10, 16)
			if err != nil || pixels == 0 || pixels > maxImageDimension {
				return imageOptions{}, nil, fmt.Errorf("%s must be an integer from 1 to %d", dimension.name, maxImageDimension)
			}
			*dimension.axis = int(pixels)
		}
	}
	if value, ok := values["fit"]; ok {
		switch value {
		case "fill", "pad":
			options.fit = value
		default:
			ignored["fit"] = true
		}
	}
	if value, ok := values["fm"]; ok {
		switch value {
		case "jpg":
			options.format = "jpeg"
		case "png":
			options.format = "png"
		default:
			ignored["fm"] = true
		}
	}
	if value, ok := values["q"]; ok {
		quality, err := strconv.ParseUint(value, 10, 8)
		if err != nil || quality == 0 || quality > 100 {
			return imageOptions{}, nil, errors.New("q must be an integer from 1 to 100")
		}
		options.quality = int(quality)
	}
	return options, slices.Sorted(maps.Keys(ignored)), nil
}

// imageQualitySource determines whether q applies and keeps any inspected bytes
// in the stream that will be decoded for a transformation.
func imageQualitySource(format string, source io.Reader) (io.Reader, bool, error) {
	if format != "" {
		return source, format == "jpeg", nil
	}
	buffered := bufio.NewReaderSize(source, 16)
	prefix, err := buffered.Peek(3)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, false, err
	}
	return buffered, http.DetectContentType(prefix) == "image/jpeg", nil
}

type imageLayout struct {
	window image.Rectangle
	canvas image.Point
	area   image.Rectangle
}

func (options imageOptions) layout(bounds image.Rectangle) imageLayout {
	source := bounds.Size()
	frame := options.size
	if frame.X > 0 && frame.Y > 0 {
		switch options.fit {
		case "fill":
			crop := source
			if source.X*frame.Y > source.Y*frame.X {
				crop.X = proportionalSize(source.Y, frame.X, frame.Y)
			} else {
				crop.Y = proportionalSize(source.X, frame.Y, frame.X)
			}
			return imageLayout{centeredRect(crop, source).Add(bounds.Min), frame, image.Rectangle{Max: frame}}
		case "pad":
			return imageLayout{bounds, frame, centeredRect(scaleToFit(source, frame), frame)}
		}
	}
	if (frame.X > 0 && frame.X < source.X) || (frame.Y > 0 && frame.Y < source.Y) ||
		(options.fit != "" && frame != (image.Point{})) {
		frame = scaleToFit(source, frame)
	} else {
		frame = source
	}
	return imageLayout{bounds, frame, image.Rectangle{Max: frame}}
}

func scaleToFit(source, frame image.Point) image.Point {
	if frame.Y == 0 || (frame.X > 0 && frame.X*source.Y <= frame.Y*source.X) {
		return image.Pt(frame.X, proportionalSize(source.Y, frame.X, source.X))
	}
	return image.Pt(proportionalSize(source.X, frame.Y, source.Y), frame.Y)
}

func proportionalSize(otherAxis, targetAxis, originalAxis int) int {
	return max(1, (otherAxis*targetAxis+originalAxis/2)/originalAxis)
}

func centeredRect(size, frame image.Point) image.Rectangle {
	offset := image.Pt((frame.X-size.X)/2, (frame.Y-size.Y)/2)
	return image.Rectangle{Min: offset, Max: offset.Add(size)}
}

func validImageSize(size image.Point) bool {
	return size.X > 0 && size.Y > 0 && size.X <= maxImageDimension &&
		size.Y <= maxImageDimension && size.X*size.Y <= maxImagePixels
}

func (options imageOptions) serve(w http.ResponseWriter, r *http.Request, source io.Reader, size int64) {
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
	if !validImageSize(image.Pt(config.Width, config.Height)) {
		http.Error(w, "The source image exceeds the dimension or pixel limit.", http.StatusRequestEntityTooLarge)
		return
	}
	layout := options.layout(image.Rect(0, 0, config.Width, config.Height))
	if !validImageSize(layout.canvas) {
		http.Error(w, "The output image exceeds the dimension or pixel limit.", http.StatusRequestEntityTooLarge)
		return
	}
	img, _, err := image.Decode(bytes.NewReader(input))
	if err != nil {
		http.Error(w, "Could not decode the source image.", http.StatusUnsupportedMediaType)
		return
	}
	outputFormat := options.format
	if outputFormat == "" {
		outputFormat = format
	}
	output := input
	if layout.canvas != img.Bounds().Size() || layout.window != img.Bounds() || outputFormat != format || options.quality > 0 {
		result := image.NewNRGBA(image.Rectangle{Max: layout.canvas})
		op := draw.Src
		if outputFormat == "jpeg" {
			draw.Draw(result, result.Bounds(), image.White, image.Point{}, draw.Src)
			op = draw.Over
		}
		draw.BiLinear.Scale(result, layout.area, img, layout.window, op, nil)
		var encoded bytes.Buffer
		if outputFormat == "jpeg" {
			quality := options.quality
			if quality == 0 {
				quality = defaultJPEGQuality
			}
			err = jpeg.Encode(&encoded, result, &jpeg.Options{Quality: quality})
		} else {
			err = png.Encode(&encoded, result)
		}
		if err != nil {
			http.Error(w, "Could not encode the transformed image.", http.StatusInternalServerError)
			return
		}
		output = encoded.Bytes()
	}
	w.Header().Set("Content-Type", "image/"+outputFormat)
	w.Header().Set("ETag", fmt.Sprintf(`"%x"`, sha256.Sum256(output)))
	w.Header().Add("Access-Control-Expose-Headers", "ETag")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(output))
}
