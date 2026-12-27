package seed

import (
	"errors"
	"fmt"
	"regexp"
	"regexp/syntax"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// The white space of JavaScript and its complement, as class contents. In RE2,
// \s has fewer characters.
const (
	whiteSpace    = `\x{9}-\x{D}\x{20}\x{A0}\x{1680}\x{2000}-\x{200A}\x{2028}\x{2029}\x{202F}\x{205F}\x{3000}\x{FEFF}`
	notWhiteSpace = `\x{0}-\x{8}\x{E}-\x{1F}\x{21}-\x{9F}\x{A1}-\x{167F}\x{1681}-\x{1FFF}\x{200B}-\x{2027}` +
		`\x{202A}-\x{202E}\x{2030}-\x{205E}\x{2060}-\x{2FFF}\x{3001}-\x{FEFE}\x{FF00}-\x{10FFFF}`
)

// repetition matches a counted quantifier and captures its counts without
// leading zeros, which RE2 would read as literal text.
var repetition = regexp.MustCompile(`^\{0*?(0|[1-9][0-9]*)(?:(,)(?:0*?(0|[1-9][0-9]*))?)?\}`)

// compilePattern translates a JavaScript regular expression for the RE2 engine
// of Go. Contentful also uses RE2. An error means that the expression is
// invalid, has no counterpart in RE2, or would silently change its meaning.
func compilePattern(source, flags string) (*regexp.Regexp, error) {
	translator := patternTranslator{rest: source}
	var options string
	for i, flag := range flags {
		if strings.ContainsRune(flags[:i], flag) {
			return nil, fmt.Errorf("flag %q is repeated", flag)
		}
		switch flag {
		case 'i':
			options += "i"
			translator.ignoreCase = true
		case 'm':
			options += "m"
		case 's':
			options += "s"
			translator.dotAll = true
		case 'u':
			translator.unicode = true
		case 'g':
			// It only affects repeated searches.
		default:
			return nil, fmt.Errorf("flag %q is not supported", flag)
		}
	}
	if options != "" {
		translator.output.WriteString("(?" + options + ")")
	}
	if err := translator.translate(); err != nil {
		return nil, err
	}
	compiled, err := regexp.Compile(translator.output.String())
	var failure *syntax.Error
	if errors.As(err, &failure) {
		return nil, fmt.Errorf("%s: `%s`", failure.Code, failure.Expr)
	}
	return compiled, err
}

type patternTranslator struct {
	rest   string
	output strings.Builder

	ignoreCase, dotAll, unicode bool
}

// skip consumes the prefix if the rest starts with it.
func (translator *patternTranslator) skip(prefix string) bool {
	rest, found := strings.CutPrefix(translator.rest, prefix)
	translator.rest = rest
	return found
}

func (translator *patternTranslator) next() rune {
	char, size := utf8.DecodeRuneInString(translator.rest)
	translator.rest = translator.rest[size:]
	return char
}

func (translator *patternTranslator) translate() error {
	for translator.rest != "" {
		switch {
		case translator.skip(`\b`):
			translator.output.WriteString(`\b`)
		case translator.skip(`\B`):
			translator.output.WriteString(`\B`)
		case strings.HasPrefix(translator.rest, `\`):
			atom, err := translator.atom()
			if err != nil {
				return err
			}
			if atom.set {
				translator.output.WriteString("[" + atom.text + "]")
			} else {
				translator.output.WriteString(atom.text)
			}
		case translator.skip("["):
			if err := translator.class(); err != nil {
				return err
			}
		case translator.skip("(?"):
			if err := translator.group(); err != nil {
				return err
			}
		case strings.HasPrefix(translator.rest, "{"):
			if counts := repetition.FindStringSubmatch(translator.rest); counts != nil {
				translator.skip(counts[0])
				translator.output.WriteString("{" + counts[1] + counts[2] + counts[3] + "}")
			} else {
				translator.output.WriteRune(translator.next())
			}
		case !translator.dotAll && translator.skip("."):
			translator.output.WriteString(`[^\n\r\x{2028}\x{2029}]`)
		default:
			translator.output.WriteRune(translator.next())
		}
	}
	return nil
}

func (translator *patternTranslator) group() error {
	for _, assertion := range []struct{ prefix, name string }{
		{"=", "lookahead"}, {"!", "lookahead"}, {"<=", "lookbehind"}, {"<!", "lookbehind"},
	} {
		if strings.HasPrefix(translator.rest, assertion.prefix) {
			return fmt.Errorf("%s `(?%s` is not supported", assertion.name, assertion.prefix)
		}
	}
	for _, prefix := range []string{":", "<"} {
		if translator.skip(prefix) {
			translator.output.WriteString("(?" + prefix)
			return nil
		}
	}
	return errors.New("group syntax `(?` is only supported in `(?:` and `(?<name>`")
}

// class translates a character class after its opening bracket. It writes one
// atom at a time, because RE2 reads some brackets and hyphens differently.
func (translator *patternTranslator) class() error {
	negated := translator.skip("^")
	if translator.skip("]") {
		if negated {
			translator.output.WriteString(`[\x{0}-\x{10FFFF}]`)
		} else {
			translator.output.WriteString(`[^\x{0}-\x{10FFFF}]`)
		}
		return nil
	}
	translator.output.WriteString("[")
	if negated {
		translator.output.WriteString("^")
	}
	for !translator.skip("]") {
		first, err := translator.classAtom()
		if err != nil {
			return err
		}
		translator.output.WriteString(first.text)
		if !strings.HasPrefix(translator.rest, "-") || strings.HasPrefix(translator.rest, "-]") {
			continue
		}
		translator.next()
		last, err := translator.classAtom()
		if err != nil {
			return err
		}
		if !first.set && !last.set {
			translator.output.WriteString("-" + last.text)
		} else if translator.unicode {
			return errors.New("a character class escape cannot limit a range")
		} else {
			translator.output.WriteString(`\-` + last.text)
		}
	}
	translator.output.WriteString("]")
	return nil
}

func (translator *patternTranslator) classAtom() (patternAtom, error) {
	switch {
	case translator.rest == "":
		return patternAtom{}, errors.New("missing closing `]`")
	case translator.skip(`\b`):
		return character('\b'), nil
	case strings.HasPrefix(translator.rest, `\`):
		return translator.atom()
	case strings.HasPrefix(translator.rest, "[:") && strings.Contains(translator.rest, ":]"):
		return patternAtom{}, errors.New("character class syntax `[:` is not supported")
	default:
		return character(translator.next()), nil
	}
}

// patternAtom is an escape sequence or a character that can be a class member.
// A set has more than one character and is only valid within brackets.
type patternAtom struct {
	text string
	set  bool
}

func character(char rune) patternAtom {
	return patternAtom{text: fmt.Sprintf(`\x{%X}`, char)}
}

// atom translates an escape sequence that starts at the backslash.
func (translator *patternTranslator) atom() (patternAtom, error) {
	source := translator.rest
	translator.next()
	if translator.rest == "" {
		return patternAtom{}, errors.New("trailing backslash")
	}
	unsupported := func(size int) (patternAtom, error) {
		return patternAtom{}, fmt.Errorf("escape sequence `%s` is not supported", source[:min(size, len(source))])
	}
	switch char := translator.next(); {
	case strings.ContainsRune("dDwW", char):
		return patternAtom{text: `\` + string(char), set: true}, nil
	case char == 's':
		return patternAtom{text: whiteSpace, set: true}, nil
	case char == 'S':
		return patternAtom{text: notWhiteSpace, set: true}, nil
	case strings.ContainsRune("fnrtv", char):
		return patternAtom{text: `\` + string(char)}, nil
	case char == 'p' || char == 'P':
		if !translator.unicode {
			return patternAtom{}, fmt.Errorf("`\\%c` requires the flag 'u'", char)
		}
		if char == 'P' && translator.ignoreCase {
			// JavaScript folds the complement and RE2 the property itself.
			return patternAtom{}, errors.New("`\\P` with the flag 'i' is not supported")
		}
		name, rest, found := strings.Cut(translator.rest, "}")
		if !found || !strings.HasPrefix(name, "{") {
			return unsupported(2)
		}
		translator.rest = rest
		return patternAtom{text: fmt.Sprintf(`\%c{%s}`, char, propertyName(name[1:])), set: true}, nil
	case char == '0' && (translator.rest == "" || !unicode.IsDigit(rune(translator.rest[0]))):
		return character(0), nil
	case char >= '0' && char <= '9', char == 'k':
		return patternAtom{}, fmt.Errorf("backreference or octal escape `\\%c` is not supported", char)
	case char == 'c':
		if letter := translator.rest; letter != "" && (letter[0] >= 'a' && letter[0] <= 'z' || letter[0] >= 'A' && letter[0] <= 'Z') {
			return character(translator.next() % 32), nil
		}
		return unsupported(2)
	case char == 'x':
		if value, ok := translator.hex(2); ok {
			return character(value), nil
		}
		return unsupported(2)
	case char == 'u':
		value, ok := translator.codePoint()
		if !ok {
			return unsupported(6)
		}
		return character(value), nil
	case char < utf8.RuneSelf && !unicode.IsLetter(char):
		return character(char), nil
	default:
		// RE2 gives other letters a different meaning or none.
		return unsupported(1 + utf8.RuneLen(char))
	}
}

// hex consumes the given number of hexadecimal digits.
func (translator *patternTranslator) hex(digits int) (rune, bool) {
	if len(translator.rest) < digits {
		return 0, false
	}
	value, err := strconv.ParseUint(translator.rest[:digits], 16, 32)
	if err != nil {
		return 0, false
	}
	translator.rest = translator.rest[digits:]
	return rune(value), true
}

// codePoint reads a Unicode escape sequence after \u. RE2 matches code points,
// so it needs both halves of a surrogate pair.
func (translator *patternTranslator) codePoint() (rune, bool) {
	if translator.unicode && translator.skip("{") {
		digits, rest, found := strings.Cut(translator.rest, "}")
		value, err := strconv.ParseUint(digits, 16, 32)
		translator.rest = rest
		return rune(value), found && err == nil && value <= unicode.MaxRune && !utf16.IsSurrogate(rune(value))
	}
	value, ok := translator.hex(4)
	if !ok || !utf16.IsSurrogate(value) {
		return value, ok
	}
	if !translator.skip(`\u`) {
		return 0, false
	}
	low, ok := translator.hex(4)
	value = utf16.DecodeRune(value, low)
	return value, ok && value != unicode.ReplacementChar
}

// propertyName removes the property from names such as Script=Greek. RE2 has
// general categories and scripts in one namespace.
func propertyName(name string) string {
	property, value, found := strings.Cut(name, "=")
	if !found {
		return name
	}
	switch _, script := unicode.Scripts[value]; {
	case script && (property == "Script" || property == "sc"),
		!script && (property == "General_Category" || property == "gc"):
		return value
	}
	return name
}
