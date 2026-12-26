package delivery

import (
	"strings"
	"testing"

	"github.com/ykzts/foliolet/internal/seed"
)

func TestSelectLocaleRejectsFallbackCycle(t *testing.T) {
	locales := []seed.Locale{
		{Code: "en-US", Default: true},
		{Code: "en-GB", Fallback: "fr-CA"},
		{Code: "fr-CA", Fallback: "en-GB"},
	}
	if _, err := selectLocale(locales, "fr-CA"); err == nil || !strings.Contains(err.Error(), "fallback cycle") {
		t.Fatalf("selecting cyclic locale returned %v, want a fallback cycle error", err)
	}
}
