package delivery

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// minMatchLength is the number of characters below which Contentful ignores a
// search term.
const minMatchLength = 2

// matchTerm is a sequence of words that a text must contain side by side.
type matchTerm struct {
	words  []string
	prefix bool // the last word only needs to start with the term's last word
}

// parseMatch splits the operand of [match] into the terms that a text must all
// contain. Text in double quotes is one term, and white space separates the
// others. A quote without a counterpart is punctuation.
func parseMatch(operand string) []matchTerm {
	var terms []matchTerm
	add := func(text string, phrase bool) {
		words := splitWords(text)
		length := 0
		for _, word := range words {
			length += utf8.RuneCountInString(word)
		}
		if length < minMatchLength {
			return
		}
		// Punctuation can leave a single character at the end, as in "Q&A".
		// It would be the start of too many words.
		last := words[len(words)-1]
		terms = append(terms, matchTerm{
			words: words, prefix: !phrase && utf8.RuneCountInString(last) >= minMatchLength,
		})
	}
	parts := strings.Split(operand, `"`)
	if len(parts)%2 == 0 {
		last := len(parts) - 1
		parts = append(parts[:last-1], parts[last-1]+`"`+parts[last])
	}
	for i, part := range parts {
		if i%2 == 1 {
			add(part, true)
			continue
		}
		for _, text := range strings.Fields(part) {
			add(text, false)
		}
	}
	return terms
}

// splitWords returns the runs of letters, digits, and their marks in lower case.
func splitWords(text string) []string {
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r)
	})
	// Marks can also follow symbols, such as the variation selector of an emoji.
	for i, word := range words {
		words[i] = strings.TrimLeftFunc(word, unicode.IsMark)
	}
	return slices.DeleteFunc(words, func(word string) bool { return word == "" })
}

func matchesText(terms []matchTerm, text string) bool {
	words := splitWords(text)
	for _, term := range terms {
		if !term.occursIn(words) {
			return false
		}
	}
	return true
}

func (term matchTerm) occursIn(words []string) bool {
	last := len(term.words) - 1
	for start := 0; start+last < len(words); start++ {
		word := words[start+last]
		if !slices.Equal(words[start:start+last], term.words[:last]) {
			continue
		}
		if word == term.words[last] || term.prefix && strings.HasPrefix(word, term.words[last]) {
			return true
		}
	}
	return false
}
