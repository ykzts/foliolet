package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateSeed(t *testing.T) {
	const missingTranslation = `entry "intro" published snapshot at ["fields","title","en-GB"]: required`
	for _, tc := range []struct {
		name       string
		required   string
		entry      string
		diagnostic string
	}{
		{
			name: "Delivery fallback cannot satisfy publication", required: "true",
			entry:      `"status":"published","fields":{"title":{"en-US":"Original title"}}`,
			diagnostic: missingTranslation,
		},
		{
			name: "complete translation", required: "true",
			entry: `"status":"published","fields":{"title":{"en-US":"Original title","en-GB":"Local title"}}`,
		},
		{
			name: "optional field with a missing translation", required: "false",
			entry: `"status":"published","fields":{"title":{"en-US":"Original title"}}`,
		},
		{
			name: "complete draft cannot satisfy publication", required: "true",
			entry: `"status":"changed","fields":{"title":{"en-US":"Draft","en-GB":"Local draft"}},` +
				`"publishedFields":{"title":{"en-US":"Original title"}}`,
			diagnostic: missingTranslation,
		},
		{
			name: "incomplete draft with a complete snapshot", required: "true",
			entry: `"status":"changed","fields":{},` +
				`"publishedFields":{"title":{"en-US":"Original title","en-GB":"Local title"}}`,
		},
		{
			name: "draft only", required: "true",
			entry: `"status":"draft","fields":{}`,
		},
		{
			name: "field type", required: "true",
			entry:      `"status":"published","fields":{"title":{"en-US":42,"en-GB":"Local title"}}`,
			diagnostic: `entry "intro" published snapshot at ["fields","title","en-US"]: type`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			manifest := `{
				"version":1,"space":"fixtures","environment":"main",
				"locales":[{"code":"en-US","default":true},{"code":"en-GB","fallback":"en-US"}],
				"contentTypes":[{"id":"article","fields":[
					{"id":"title","type":"Symbol","localized":true,"required":` + tc.required + `}
				]}],
				"entries":[{"id":"intro","contentType":"article",` + tc.entry + `}]
			}`
			if err := os.WriteFile(filepath.Join(root, "seed.json"), []byte(manifest), 0600); err != nil {
				t.Fatal(err)
			}
			err := run(t.Context(), []string{"validate-seed", "--seed", root}, io.Discard, io.Discard)
			if tc.diagnostic == "" {
				if err != nil {
					t.Fatalf("validate-seed failed: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
				t.Fatalf("validate-seed returned %v, want %q", err, tc.diagnostic)
			}
		})
	}
}

func TestValidateSeedChecksOtherEntries(t *testing.T) {
	root := t.TempDir()
	const manifest = `{
		"version":1,"space":"fixtures","environment":"main",
		"locales":[{"code":"en-US","default":true}],
		"contentTypes":[
			{"id":"article","fields":[
				{"id":"slug","type":"Symbol","validations":[{"unique":true}]},
				{"id":"related","type":"Link","linkType":"Entry","validations":[{"linkContentType":["article"]}]}
			]},
			{"id":"page"}
		],
		"entries":[
			{"id":"intro","contentType":"article","status":"published","fields":{
				"slug":{"en-US":"shared"},
				"related":{"en-US":{"sys":{"type":"Link","linkType":"Entry","id":"wrong-type"}}}
			}},
			{"id":"other","contentType":"article","status":"changed",
				"fields":{"slug":{"en-US":"different"}},"publishedFields":{"slug":{"en-US":"shared"}}},
			{"id":"wrong-type","contentType":"page","status":"draft","fields":{}}
		]
	}`
	if err := os.WriteFile(filepath.Join(root, "seed.json"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	err := run(t.Context(), []string{"validate-seed", "--seed", root}, io.Discard, io.Discard)
	for _, diagnostic := range []string{
		`entry "intro" published snapshot at ["fields","slug","en-US"]: unique`,
		`entry "other" published snapshot at ["fields","slug","en-US"]: unique`,
		`entry "intro" published snapshot at ["fields","related","en-US"]: linkContentType`,
	} {
		if err == nil || !strings.Contains(err.Error(), diagnostic) {
			t.Errorf("validate-seed returned %v, want %q", err, diagnostic)
		}
	}
}
