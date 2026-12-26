package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ykzts/foliolet/internal/seed"
)

const (
	space         = "benchmark"
	environment   = "main"
	defaultLocale = "en-US"
	otherLocale   = "ja"
	categories    = 10
	minEntries    = 100
)

// dataset is a native seed directory and the requests that suit its contents.
type dataset struct {
	dir     string
	entries int
	digest  string
	// published lists the IDs of the published articles.
	published []string
	// matches counts the published articles of each category.
	matches [categories]int
}

type fields map[string]map[string]any

type document struct {
	ID              string `json:"id"`
	ContentType     string `json:"contentType,omitempty"`
	Status          string `json:"status"`
	Fields          fields `json:"fields"`
	PublishedFields fields `json:"publishedFields,omitempty"`
}

type manifest struct {
	Version      int                `json:"version"`
	Space        string             `json:"space"`
	Environment  string             `json:"environment"`
	Locales      []seed.Locale      `json:"locales"`
	ContentTypes []seed.ContentType `json:"contentTypes"`
	Entries      []document         `json:"entries"`
	Assets       []document         `json:"assets"`
}

// generate writes a seed directory whose bytes depend only on the entry count.
// One in ten entries is an author. The others are articles that link to an
// author, an asset and three more articles.
func generate(root string, entries int) (dataset, error) {
	data := dataset{dir: filepath.Join(root, fmt.Sprintf("entries-%d", entries)), entries: entries}
	authors := entries / 10
	articles := entries - authors
	assets := authors

	output := manifest{
		Version: 1, Space: space, Environment: environment,
		Locales: []seed.Locale{
			{Code: defaultLocale, Default: true},
			{Code: otherLocale, Fallback: defaultLocale, Optional: true},
		},
		ContentTypes: contentTypes(),
	}
	for i := range articles {
		item := document{ID: articleID(i), ContentType: "article", Status: "published", Fields: article(i, articles, authors, assets)}
		// 19 shares no factor with the number of categories, so every category
		// contains drafts and unpublished changes.
		switch i % 19 {
		case 7:
			item.Status = "draft"
		case 13:
			item.Status = "changed"
			item.PublishedFields = item.Fields
			item.Fields = article(i, articles, authors, assets)
			item.Fields["title"][defaultLocale] = fmt.Sprintf("Unpublished title of article %d", i)
		}
		if item.Status != "draft" {
			data.published = append(data.published, item.ID)
			data.matches[i%categories]++
		}
		output.Entries = append(output.Entries, item)
	}
	for i := range authors {
		output.Entries = append(output.Entries, document{
			ID: fmt.Sprintf("author-%05d", i), ContentType: "author", Status: "published",
			Fields: fields{
				"name": {defaultLocale: fmt.Sprintf("Author %d", i)},
				"bio":  localized(i, 20),
			},
		})
	}
	for i := range assets {
		output.Assets = append(output.Assets, document{
			ID: fmt.Sprintf("image-%05d", i), Status: "published",
			Fields: fields{
				"title": localized(i, 3),
				"file": {defaultLocale: map[string]any{
					"url":         fmt.Sprintf("//images.example.invalid/image-%05d.jpg", i),
					"fileName":    fmt.Sprintf("image-%05d.jpg", i),
					"contentType": "image/jpeg",
					"details":     map[string]any{"size": 10000 + i, "image": map[string]int{"width": 1200, "height": 630}},
				}},
			},
		})
	}

	content, err := json.Marshal(output)
	if err != nil {
		return dataset{}, fmt.Errorf("encode seed: %w", err)
	}
	sum := sha256.Sum256(content)
	data.digest = hex.EncodeToString(sum[:])
	if err := os.MkdirAll(data.dir, 0o755); err != nil {
		return dataset{}, err
	}
	return data, os.WriteFile(filepath.Join(data.dir, "seed.json"), content, 0o644)
}

func contentTypes() []seed.ContentType {
	return []seed.ContentType{
		{ID: "article", Name: "Article", DisplayField: "title", Fields: []seed.FieldDefinition{
			{ID: "title", Type: "Symbol", Required: true, Localized: true},
			{ID: "body", Type: "Text", Localized: true},
			{ID: "category", Type: "Symbol", Required: true},
			{ID: "publishedOn", Type: "Date"},
			{ID: "author", Type: "Link", LinkType: "Entry"},
			{ID: "hero", Type: "Link", LinkType: "Asset"},
			{ID: "related", Type: "Array", Items: &seed.FieldType{Type: "Link", LinkType: "Entry"}},
		}},
		{ID: "author", Name: "Author", DisplayField: "name", Fields: []seed.FieldDefinition{
			{ID: "name", Type: "Symbol", Required: true},
			{ID: "bio", Type: "Text", Localized: true},
		}},
	}
}

func article(i, articles, authors, assets int) fields {
	// Multiplying by primes spreads the links over the dataset.
	related := make([]any, 0, 3)
	for _, prime := range []int{7, 31, 101} {
		related = append(related, link("Entry", articleID((i*prime+prime)%articles)))
	}
	published := time.Date(2020, time.January, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(i*7919%50000) * time.Hour)
	return fields{
		"title":       localized(i, 6),
		"body":        localized(i+1, 80),
		"category":    {defaultLocale: category(i % categories)},
		"publishedOn": {defaultLocale: published.Format(time.RFC3339)},
		"author":      {defaultLocale: link("Entry", fmt.Sprintf("author-%05d", i%authors))},
		"hero":        {defaultLocale: link("Asset", fmt.Sprintf("image-%05d", i%assets))},
		"related":     {defaultLocale: related},
	}
}

func articleID(i int) string { return fmt.Sprintf("article-%05d", i) }

func category(i int) string { return fmt.Sprintf("category-%d", i) }

func link(kind, id string) any {
	return map[string]any{"sys": map[string]string{"type": "Link", "linkType": kind, "id": id}}
}

var words = map[string][]string{
	defaultLocale: {"archive", "bridge", "canvas", "delta", "ember", "forest", "garden", "harbor", "island", "journal", "kettle", "lantern", "meadow"},
	otherLocale:   {"記録", "橋", "画布", "三角州", "残り火", "森", "庭", "港", "島", "日誌", "やかん", "灯り", "草原"},
}

// localized leaves a third of the translations to the fallback locale.
func localized(i, length int) map[string]any {
	values := map[string]any{defaultLocale: text(defaultLocale, i, length)}
	if i%3 != 0 {
		values[otherLocale] = text(otherLocale, i, length)
	}
	return values
}

func text(locale string, i, length int) string {
	vocabulary := words[locale]
	selected := make([]string, length)
	for position := range selected {
		selected[position] = vocabulary[(i+position*(i%11+1))%len(vocabulary)]
	}
	return fmt.Sprintf("%s %d", strings.Join(selected, " "), i)
}
