package main

import (
	"context"
	"io"
	"strings"
	"testing"
)

func TestServeRejectsInvalidStateOptions(t *testing.T) {
	for _, tc := range []struct {
		name       string
		args       []string
		diagnostic string
	}{
		{"neither", nil, "--seed or --import is required without an existing --database file"},
		{"empty seed with a database", []string{"--seed", "", "--database", "a"}, "--seed or --import must have a nonempty value"},
		{"reset without a seed", []string{"--database", "testdata/missing.db", "--reset-database"}, "--reset-database requires --seed or --import"},
		{"upgrade without a seed", []string{"--database", "testdata/missing.db", "--upgrade-database"}, "--upgrade-database requires --seed or --import"},
		{"missing database without a seed", []string{"--database", "testdata/missing.db"}, "the file does not exist; pass --seed or --import"},
		{"both", []string{"--seed", "a", "--import", "b"}, "--seed and --import cannot be used together"},
		{"both with an empty value", []string{"--seed", "a", "--import", ""}, "--seed and --import cannot be used together"},
		{"empty import", []string{"--import", ""}, "--seed or --import must have a nonempty value"},
		{"empty database", []string{"--seed", "a", "--database", ""}, "--database must have a nonempty value"},
		{"empty preview address", []string{"--seed", "a", "--preview-addr", ""}, "--preview-addr must have a nonempty value"},
		{"reset without a database", []string{"--seed", "a", "--reset-database"}, "--reset-database requires --database"},
		{"upgrade without a database", []string{"--seed", "a", "--upgrade-database"}, "--upgrade-database requires --database"},
		{"upgrade and reset", []string{"--seed", "a", "--database", "b", "--upgrade-database", "--reset-database"}, "--upgrade-database and --reset-database cannot be used together"},
		{"allowed host with a port", []string{"--seed", "a", "--allow-host", "foliolet.example:8080"}, "without a scheme, port, or wildcard"},
		{"missing asset files of an import", []string{"--import", "a", "--asset-files", "testdata/missing"}, "open the directory of asset files"},
		{"empty asset files of an import", []string{"--import", "a", "--asset-files", ""}, "--asset-files must have a nonempty value"},
		{"empty asset files", []string{"--seed", "a", "--asset-files", ""}, "--asset-files must have a nonempty value"},
		{"public URL without a scheme", []string{"--seed", "a", "--public-url", "localhost:8080"}, "expected an http or https URL"},
		{"public URL with a path", []string{"--seed", "a", "--public-url", "http://localhost:8080/cms"}, "expected an http or https URL"},
		{"public URL with credentials", []string{"--seed", "a", "--public-url", "http://user@localhost"}, "expected an http or https URL"},
		{"missing file", []string{"--import", "testdata/missing.json"}, "missing.json: no such file"},
		{"directory", []string{"--import", "."}, "expected a regular JSON file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout strings.Builder
			args := append([]string{"serve", "--addr", "127.0.0.1:0"}, tc.args...)
			err := run(context.Background(), args, &stdout, io.Discard)
			if err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
				t.Errorf("run() = %v, want diagnostic %q", err, tc.diagnostic)
			}
			if stdout.Len() != 0 {
				t.Errorf("unexpected stdout %q", stdout.String())
			}
		})
	}
}
