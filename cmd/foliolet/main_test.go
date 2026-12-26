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
		{"neither", nil, "--seed or --import must have a nonempty value"},
		{"both", []string{"--seed", "a", "--import", "b"}, "--seed and --import cannot be used together"},
		{"both with an empty value", []string{"--seed", "a", "--import", ""}, "--seed and --import cannot be used together"},
		{"empty import", []string{"--import", ""}, "--seed or --import must have a nonempty value"},
		{"empty database", []string{"--seed", "a", "--database", ""}, "--database must have a nonempty value"},
		{"reset without a database", []string{"--seed", "a", "--reset-database"}, "--reset-database requires --database"},
		{"allowed host with a port", []string{"--seed", "a", "--allow-host", "foliolet.example:8080"}, "without a scheme, port, or wildcard"},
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
