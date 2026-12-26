package seed

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"mime"
	"net/url"
	"path"
	"slices"
	"strings"
)

// FilePrefix is the URL path below which local asset files are served.
const FilePrefix = "/files/"

// LocalFile is a file on the local disk that an asset refers to.
type LocalFile struct {
	// Name is a slash-separated path relative to the directory of asset files.
	Name        string
	ContentType string
	// Source names the seed file and field for error messages.
	Source string
}

// localFiles collects the local files of a seed by their unescaped URL path.
type localFiles map[string]LocalFile

// resolve replaces each localFile property of an asset with a url that holds
// only a path. The address of the server is not known when a seed is loaded.
func (files localFiles) resolve(asset *Resource, source string) error {
	if err := files.resolveFields(asset.ID, asset.Draft, source+": fields"); err != nil {
		return err
	}
	if asset.Published == nil {
		return nil
	}
	return files.resolveFields(asset.ID, asset.Published.Fields, source+": publishedFields")
}

func (files localFiles) resolveFields(id string, fields Fields, source string) error {
	translations := fields["file"]
	for _, code := range slices.Sorted(maps.Keys(translations)) {
		// Values that are not objects cannot refer to a local file.
		var properties map[string]json.RawMessage
		if json.Unmarshal(translations[code], &properties) != nil {
			continue
		}
		if _, found := properties["localFile"]; !found {
			continue
		}
		location := source + ".file." + code
		file, err := localFile(properties)
		if err != nil {
			return fmt.Errorf("%s%w", location, err)
		}
		file.Source = location + ".localFile"
		delete(properties, "localFile")
		if translations[code], err = files.refer(id, file, properties); err != nil {
			return fmt.Errorf("%s: %w", location, err)
		}
	}
	return nil
}

// refer records a file and returns the properties with a url that refers to it.
func (files localFiles) refer(id string, file LocalFile, properties map[string]json.RawMessage) (json.RawMessage, error) {
	urlPath := file.urlPath(id)
	if _, found := files[urlPath]; !found {
		files[urlPath] = file
	}
	location, err := json.Marshal((&url.URL{Path: urlPath}).EscapedPath())
	if err != nil {
		return nil, err
	}
	properties["url"] = location
	return json.Marshal(properties)
}

// resolveDownloads replaces the url of each exported file that contentful-export
// also saved. It returns a problem for every locale whose url it keeps, except
// for values without a url, such as unprocessed uploads.
func (files localFiles) resolveDownloads(id string, fields Fields, source string, check func(name string) error) []string {
	var problems []string
	translations := fields["file"]
	for _, code := range slices.Sorted(maps.Keys(translations)) {
		var properties map[string]json.RawMessage
		var location string
		if json.Unmarshal(translations[code], &properties) != nil ||
			json.Unmarshal(properties["url"], &location) != nil || location == "" {
			continue
		}
		file, err := download(location, properties["contentType"])
		if err == nil {
			err = check(file.Name)
		}
		if err == nil {
			file.Source = source + ": fields.file." + code + ".url"
			var value json.RawMessage
			if value, err = files.refer(id, file, properties); err == nil {
				translations[code] = value
				continue
			}
		}
		problems = append(problems, fmt.Sprintf("locale %q: no usable downloaded file: %v", code, err))
	}
	return problems
}

// download names the file in which contentful-export saves a URL: the host
// followed by the decoded path. The query is not part of the name.
func download(location string, contentType json.RawMessage) (LocalFile, error) {
	parsed, err := url.Parse(location)
	if err != nil {
		return LocalFile{}, err
	}
	if parsed.Host == "" {
		return LocalFile{}, fmt.Errorf("url %q has no host", location)
	}
	// The leading slash keeps parent directories in the path below the host.
	file := LocalFile{Name: path.Join(strings.ToLower(parsed.Host), path.Clean("/"+parsed.Path))}
	if !fs.ValidPath(file.Name) {
		return LocalFile{}, fmt.Errorf("url %q does not name a file inside the directory of asset files", location)
	}
	if json.Unmarshal(contentType, &file.ContentType) != nil || file.ContentType == "" {
		return LocalFile{}, errors.New("contentType is missing")
	}
	if _, _, err := mime.ParseMediaType(file.ContentType); err != nil {
		return LocalFile{}, fmt.Errorf("invalid contentType %q", file.ContentType)
	}
	return file, nil
}

// localFile reads the properties that are needed to serve a file. Its errors
// start with the name of the property.
func localFile(properties map[string]json.RawMessage) (LocalFile, error) {
	var file LocalFile
	var fileName string
	for _, property := range []struct {
		name  string
		value *string
	}{
		{"localFile", &file.Name},
		{"contentType", &file.ContentType},
		{"fileName", &fileName},
	} {
		if json.Unmarshal(properties[property.name], property.value) != nil || *property.value == "" {
			return LocalFile{}, fmt.Errorf(".%s: expected a nonempty string for a local file", property.name)
		}
	}
	if _, found := properties["url"]; found {
		return LocalFile{}, errors.New(".url: cannot be combined with localFile")
	}
	if !fs.ValidPath(file.Name) || file.Name == "." {
		return LocalFile{}, fmt.Errorf(".localFile: expected a relative path inside the directory of asset files, got %q", file.Name)
	}
	if _, _, err := mime.ParseMediaType(file.ContentType); err != nil {
		return LocalFile{}, fmt.Errorf(".contentType: invalid media type %q", file.ContentType)
	}
	return file, nil
}

// urlPath is the same in every process that loads the same seed, so that a
// database file can store it. An asset can use several files in its locales,
// draft, and publication, and one file with different content types.
func (file LocalFile) urlPath(assetID string) string {
	sum := sha256.Sum256([]byte(file.Name + "\x00" + file.ContentType))
	return FilePrefix + assetID + "/" + hex.EncodeToString(sum[:8]) + "/" + path.Base(file.Name)
}
