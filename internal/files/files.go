// Package files serves the local asset files that a seed refers to.
package files

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/ykzts/foliolet/internal/seed"
)

// Library holds the local files of one seed or database. The zero value has no files.
type Library struct {
	root      *os.Root
	files     map[string]seed.LocalFile
	publicURL string
	warnings  *log.Logger
}

// Open checks that every file can be read from the directory. Paths and
// symbolic links that lead out of it are rejected, also when files change
// later. The directory does not have to exist if the seed has no local files.
func Open(directory string, files map[string]seed.LocalFile, publicURL string, stderr io.Writer) (*Library, error) {
	library := &Library{files: files, publicURL: publicURL, warnings: log.New(stderr, "foliolet: warning: ", 0)}
	if len(files) == 0 {
		return library, nil
	}
	root, err := OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	library.root = root
	for _, path := range slices.Sorted(maps.Keys(files)) {
		file, _, err := open(root.FS(), files[path].Name)
		if err != nil {
			return nil, errors.Join(fmt.Errorf("%s: read from the directory of asset files %q: %w", files[path].Source, directory, err), library.Close())
		}
		file.Close()
	}
	return library, nil
}

// OpenExisting is Open for the files that a database refers to. It keeps files
// that cannot be read, so that their URLs stay local, and returns a warning for
// each of them. They can become available later unless the directory is empty or
// the file has no name. A directory that is given must exist.
func OpenExisting(directory string, files map[string]seed.LocalFile, publicURL string, stderr io.Writer) (*Library, []string, error) {
	library := &Library{files: files, publicURL: publicURL, warnings: log.New(stderr, "foliolet: warning: ", 0)}
	if len(files) == 0 {
		return library, nil, nil
	}
	if directory != "" {
		root, err := OpenRoot(directory)
		if err != nil {
			return nil, nil, err
		}
		library.root = root
	}
	var warnings []string
	for _, path := range slices.Sorted(maps.Keys(files)) {
		content, _, err := library.open(files[path])
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: this asset file is unavailable and returns HTTP 404: %v", path, err))
			continue
		}
		content.Close()
	}
	return library, warnings, nil
}

func (library *Library) open(file seed.LocalFile) (io.ReadSeekCloser, fs.FileInfo, error) {
	if file.Name == "" {
		return nil, nil, errors.New("an earlier release created the database without the name of the file; start once with --seed or --import to add it")
	}
	if library.root == nil {
		return nil, nil, fmt.Errorf("pass --asset-files with the directory that contains %q", file.Name)
	}
	return open(library.root.FS(), file.Name)
}

func (library *Library) Close() error {
	if library.root == nil {
		return nil
	}
	return library.root.Close()
}

// OpenRoot opens the directory of asset files. Paths and symbolic links cannot
// lead out of it.
func OpenRoot(directory string) (*os.Root, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, fmt.Errorf("open the directory of asset files: %w", err)
	}
	return root, nil
}

// CheckDownload reports why a file saved by contentful-export cannot be served.
// The exporter leaves an empty file when a download fails.
func CheckDownload(directory fs.FS, name string) error {
	file, info, err := open(directory, name)
	if err != nil {
		return err
	}
	file.Close()
	if info.Size() == 0 {
		return fmt.Errorf("%s: the file is empty", name)
	}
	return nil
}

func open(directory fs.FS, name string) (io.ReadSeekCloser, fs.FileInfo, error) {
	// Check the type first because opening a named pipe waits for a writer.
	info, err := fs.Stat(directory, name)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%s: expected a regular file", name)
	}
	file, err := directory.Open(name)
	if err != nil {
		return nil, nil, err
	}
	content, ok := file.(io.ReadSeekCloser)
	if !ok {
		file.Close()
		return nil, nil, fmt.Errorf("%s: expected a seekable file", name)
	}
	return content, info, nil
}

// Register adds the route for local files and their transformed variants.
func (library *Library) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET "+seed.FilePrefix, func(w http.ResponseWriter, r *http.Request) {
		allowOrigins(w.Header())
		file, found := library.files[r.URL.Path]
		if !found {
			http.NotFound(w, r)
			return
		}
		content, info, err := library.open(file)
		if err != nil {
			http.Error(w, "The asset file is unavailable.", http.StatusNotFound)
			return
		}
		defer content.Close()
		options, ignored, err := parseImageOptions(r.URL.RawQuery)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var source io.Reader = content
		if options.quality > 0 {
			var applies bool
			source, applies, err = imageQualitySource(options.format, content)
			if err != nil {
				http.Error(w, "Could not read the source image.", http.StatusInternalServerError)
				return
			}
			if !applies {
				options.quality = 0
				ignored = append(ignored, "q")
				slices.Sort(ignored)
			}
		}
		if len(ignored) > 0 {
			library.warnings.Printf("local asset request ignored Images API parameters: %s", strings.Join(ignored, ", "))
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// Files can change between runs that use the same address.
		w.Header().Set("Cache-Control", "no-cache")
		if options.size.X > 0 || options.size.Y > 0 || options.format != "" || options.quality > 0 {
			options.serve(w, r, source, info.Size())
			return
		}
		if source != content {
			if _, err := content.Seek(0, io.SeekStart); err != nil {
				http.Error(w, "Could not read the asset file.", http.StatusInternalServerError)
				return
			}
		}
		w.Header().Set("Content-Type", file.ContentType)
		http.ServeContent(w, r, "", info.ModTime(), content)
	})
	mux.HandleFunc("OPTIONS "+seed.FilePrefix, func(w http.ResponseWriter, r *http.Request) {
		allowOrigins(w.Header())
		w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD")
		w.Header().Set("Access-Control-Allow-Headers", "*")
		w.WriteHeader(http.StatusNoContent)
	})
}

func allowOrigins(header http.Header) {
	header.Set("Access-Control-Allow-Origin", "*")
	header.Set("Access-Control-Expose-Headers", "Accept-Ranges, Content-Length, Content-Range")
	header.Set("Cross-Origin-Resource-Policy", "cross-origin")
}

// Base returns the address that a client can use for local files. Without a
// configured address, it is the one that the client used for this request.
func (library *Library) Base(r *http.Request) string {
	if library.publicURL != "" {
		return library.publicURL
	}
	return RequestBase(r)
}

// RequestBase returns the address that the client used for this request.
func RequestBase(r *http.Request) string {
	host := r.Host
	if host == "" {
		// HTTP/1.0 clients can omit the Host header.
		if address, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
			host = address.String()
		}
	}
	return "http://" + host
}

// Expand returns a file value whose url starts with base if it refers to a
// local file. Other values are returned as they are.
func (library *Library) Expand(base string, value json.RawMessage) json.RawMessage {
	return library.replaceURL(value, func(location *url.URL) string {
		if location.Host != "" {
			return ""
		}
		return base + location.EscapedPath()
	})
}

// Collapse reverses Expand for any address, because clients can read and write
// an asset through different ones.
func (library *Library) Collapse(value json.RawMessage) json.RawMessage {
	return library.replaceURL(value, (*url.URL).EscapedPath)
}

// ExpandFields applies Expand to every translation without changing fields.
func (library *Library) ExpandFields(base string, fields seed.Fields) seed.Fields {
	return library.mapFiles(fields, func(value json.RawMessage) json.RawMessage {
		return library.Expand(base, value)
	})
}

// CollapseFields applies Collapse to every translation without changing fields.
func (library *Library) CollapseFields(fields seed.Fields) seed.Fields {
	return library.mapFiles(fields, library.Collapse)
}

func (library *Library) mapFiles(fields seed.Fields, convert func(json.RawMessage) json.RawMessage) seed.Fields {
	translations, found := fields["file"]
	if len(library.files) == 0 || !found {
		return fields
	}
	converted := make(map[string]json.RawMessage, len(translations))
	for code, value := range translations {
		converted[code] = convert(value)
	}
	result := maps.Clone(fields)
	result["file"] = converted
	return result
}

// replaceURL changes the url of a value that refers to a local file. An empty
// replacement keeps the value.
func (library *Library) replaceURL(value json.RawMessage, replace func(*url.URL) string) json.RawMessage {
	if len(library.files) == 0 {
		return value
	}
	var file map[string]json.RawMessage
	var current string
	if json.Unmarshal(value, &file) != nil || json.Unmarshal(file["url"], &current) != nil {
		return value
	}
	location, err := url.Parse(current)
	if err != nil || location.RawQuery != "" || location.Fragment != "" {
		return value
	}
	if _, found := library.files[location.Path]; !found {
		return value
	}
	replacement := replace(location)
	if replacement == "" {
		return value
	}
	if file["url"], err = json.Marshal(replacement); err != nil {
		return value
	}
	result, err := json.Marshal(file)
	if err != nil {
		return value
	}
	return result
}
