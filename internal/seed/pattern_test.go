package seed

import (
	"strings"
	"testing"
)

// The expected matches are those of JavaScript.
func TestPatternsKeepTheirJavaScriptMeaning(t *testing.T) {
	for _, tc := range []struct {
		source, flags     string
		matches, mismatch []string
	}{
		{`^[a-z0-9]+(?:-[a-z0-9]+)*$`, "", []string{"river-walk", "a"}, []string{"", "River", "a--b", "a\n"}},
		{`such`, "", []string{"as such"}, []string{"Such"}},
		{`^a|b$`, "i", []string{"Axe", "cB"}, []string{"cbc"}},
		{`^b$`, "m", []string{"a\nb\nc"}, []string{"ab"}},
		{`^b$`, "", []string{"b"}, []string{"a\nb"}},
		{`^a.b$`, "", []string{"a-b", "aéb"}, []string{"a\nb", "a\rb", "a\u2028b"}},
		{`^a.b$`, "s", []string{"a\nb", "a\rb"}, []string{"ab"}},
		{`^\s\S$`, "", []string{"\va", "\u00a0a", "\ufeffé"}, []string{"a\u3000", "  "}},
		{`^[^\s,]+$`, "", []string{"a"}, []string{"a\u00a0", "a,"}},
		{`^[\S]$`, "", []string{"é"}, []string{"\u2029"}},
		{`^\u00e9\x41\cJ\0\/\-$`, "", []string{"éA\n\x00/-"}, nil},
		{`^\u{1F600}\uD83D\uDE00$`, "u", []string{"😀😀"}, nil},
		{`^.$`, "u", []string{"😀"}, nil},
		{`^\p{L}\p{Script=Greek}\p{gc=Lu}[\P{L}]$`, "u", []string{"éαA1"}, []string{"éaA1", "éαAA"}},
		{`^(?<year>\d{4})$`, "g", []string{"2026"}, []string{"٢٠٢٦"}},
		{`[]`, "", nil, []string{"", "a"}},
		{`^[^]$`, "", []string{"\n", "a"}, []string{""}},
		{`^[]a]$`, "", nil, []string{"a", "]"}},
		{`^[[a\]\b&&^-]+$`, "", []string{"[a]\b&^-"}, []string{"b", "\\"}},
		{`^[\w-.]+$`, "", []string{"a-."}, []string{",", "/"}},
		{`^[\d-a-z]+$`, "", []string{"1-az"}, []string{"b"}},
		{`^a{01}b{00,02}c{002,}d{000}$`, "", []string{"acc", "abbccc"}, []string{"a{01}", "abbbcc", "abc", "accd"}},
		{`^a{0010}$`, "", []string{"aaaaaaaaaa"}, []string{"a"}},
		{`^a{,01}[{02}]$`, "", []string{"a{,01}2"}, []string{"a", "aa"}},
		{`^{a}]$`, "", []string{"{a}]"}, nil},
	} {
		pattern, err := compilePattern(tc.source, tc.flags)
		if err != nil {
			t.Errorf("/%s/%s: %v", tc.source, tc.flags, err)
			continue
		}
		for _, text := range tc.matches {
			if !pattern.MatchString(text) {
				t.Errorf("/%s/%s does not match %q", tc.source, tc.flags, text)
			}
		}
		for _, text := range tc.mismatch {
			if pattern.MatchString(text) {
				t.Errorf("/%s/%s matches %q", tc.source, tc.flags, text)
			}
		}
	}
}

func TestPatternsWithAnotherMeaningAreReported(t *testing.T) {
	for _, tc := range []struct{ source, flags, diagnostic string }{
		{`a(?=b)`, "", "lookahead `(?=`"},
		{`a(?!b)`, "", "lookahead `(?!`"},
		{`(?<=a)b`, "", "lookbehind `(?<=`"},
		{`(?<!a)b`, "", "lookbehind `(?<!`"},
		{`(a)\1`, "", "backreference or octal escape `\\1`"},
		{`(?<a>b)\k<a>`, "", "backreference or octal escape `\\k`"},
		{`\012`, "", "backreference or octal escape `\\0`"},
		{`(?i)a`, "", "group syntax `(?`"},
		{`(?i:a)`, "", "group syntax `(?`"},
		{`(?P<a>b)`, "", "group syntax `(?`"},
		{`\Aa\z`, "", "escape sequence `\\A`"},
		{`\Q.\E`, "", "escape sequence `\\Q`"},
		{`\x{41}`, "", "escape sequence `\\x`"},
		{`\u{41}`, "", "escape sequence `\\u{41}`"},
		{`\u{110000}`, "u", "escape sequence `\\u{110`"},
		{`[\uD800-\uDBFF]`, "", "escape sequence `\\uD800`"},
		{`\cé`, "", "escape sequence `\\c`"},
		{`\p{L}`, "", "`\\p` requires the flag 'u'"},
		{`\P{L}`, "iu", "`\\P` with the flag 'i'"},
		{`\pL`, "u", "escape sequence `\\p`"},
		{`\p{Emoji}`, "u", "invalid character class range"},
		{`\p{Script_Extensions=Greek}`, "u", "invalid character class range"},
		{`[[:alpha:]]`, "", "character class syntax `[:`"},
		{`[\d-z]`, "u", "cannot limit a range"},
		{`[z-a]`, "", "invalid character class range"},
		{`[a`, "", "missing closing `]`"},
		{`[a-`, "", "missing closing `]`"},
		{`a\`, "", "trailing backslash"},
		{`(a`, "", "missing closing )"},
		{`a{1001}`, "", "invalid repeat count"},
		{`a{01001}`, "", "invalid repeat count"},
		{`a**`, "", "invalid nested repetition operator"},
		{`a`, "ii", "flag 'i' is repeated"},
		{`a`, "y", "flag 'y' is not supported"},
		{`a`, "v", "flag 'v' is not supported"},
	} {
		if _, err := compilePattern(tc.source, tc.flags); err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
			t.Errorf("/%s/%s returned %v, want diagnostic %q", tc.source, tc.flags, err, tc.diagnostic)
		}
	}
}
