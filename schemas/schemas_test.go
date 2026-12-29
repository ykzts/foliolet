package schemas_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

func schemaCompiler() *jsonschema.Compiler {
	compiler := jsonschema.NewCompiler()
	// Resolve relative references from the checkout without network access.
	compiler.UseLoader(jsonschema.FileLoader{})
	compiler.AssertFormat()
	return compiler
}

func readFixture(t *testing.T, path string) any {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	document, err := jsonschema.UnmarshalJSON(file)
	if err != nil {
		t.Fatal(err)
	}
	return document
}

func TestNativeFixtures(t *testing.T) {
	compiler := schemaCompiler()
	for _, kind := range []struct {
		schema   string
		patterns []string
	}{
		{"seed", []string{
			"../testdata/seeds/*/seed.json",
			"../testdata/upgrades/*/seed/seed.json",
			"../examples/nextjs/seed/seed.json",
		}},
		{"entry", []string{"../testdata/seeds/*/entries/*.json"}},
		{"asset", []string{"../testdata/seeds/*/assets/*.json"}},
	} {
		schema, err := compiler.Compile(kind.schema + ".schema.json")
		if err != nil {
			t.Fatal(err)
		}
		for _, pattern := range kind.patterns {
			fixtures, err := filepath.Glob(pattern)
			if err != nil {
				t.Fatal(err)
			}
			if len(fixtures) == 0 {
				t.Fatalf("no fixtures match %s", pattern)
			}
			for _, path := range fixtures {
				t.Run(path, func(t *testing.T) {
					if err := schema.Validate(readFixture(t, path)); err != nil {
						t.Fatal(err)
					}
				})
			}
		}
	}
}

func TestMalformedNativeFixtures(t *testing.T) {
	compiler := schemaCompiler()
	for _, tt := range []struct {
		name     string
		schema   string
		document string
	}{
		{"changed entry without published fields", "entry", `{"id":"entry","contentType":"article","status":"changed","fields":{}}`},
		{"changed asset with null published fields", "asset", `{"id":"asset","status":"changed","publishedFields":null}`},
		{"published asset with separate published tags", "asset", `{"id":"asset","status":"published","publishedTags":[]}`},
		{"draft entry with publication metadata", "entry", `{"id":"entry","contentType":"article","sys":{"publishedVersion":1}}`},
		{"asset with invalid timestamp", "asset", `{"id":"asset","sys":{"createdAt":"yesterday"}}`},
		{"entry with unknown status", "entry", `{"id":"entry","contentType":"article","status":"archived"}`},
		{"entry with non-string schema association", "entry", `{"id":"entry","contentType":"article","$schema":42}`},
		{"entry with unlocalized fields", "entry", `{"id":"entry","contentType":"article","fields":{"title":"Missing locale"}}`},
		{"asset with invalid locale key", "asset", `{"id":"asset","fields":{"title":{"not a locale":"Example"}}}`},
		{"inline entry without content type", "seed", `{"version":1,"space":"fixtures","environment":"main","locales":[{"code":"en-US","default":true}],"entries":[{"id":"entry"}]}`},
		{"inline asset with content type", "seed", `{"version":1,"space":"fixtures","environment":"main","locales":[{"code":"en-US","default":true}],"assets":[{"id":"asset","contentType":"article"}]}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			schema, err := compiler.Compile(tt.schema + ".schema.json")
			if err != nil {
				t.Fatal(err)
			}
			document, err := jsonschema.UnmarshalJSON(strings.NewReader(tt.document))
			if err != nil {
				t.Fatal(err)
			}
			if err := schema.Validate(document); err == nil {
				t.Fatal("expected schema validation to fail")
			}
		})
	}
}
