package store

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Tag is a hashtag found in a post. Key is the normalised form used for
// grouping (#ANO, #ano and #Áno are one tag); Label is how it was written.
type Tag struct{ Key, Label string }

const (
	maxTagsPerPost = 5
	minTagRunes    = 2
	maxTagRunes    = 30
)

// ExtractTags finds hashtags in text: unique by key, at most
// maxTagsPerPost, in order of appearance.
func ExtractTags(text string) []Tag {
	var out []Tag
	seen := map[string]bool{}
	for _, sp := range ExtractTagSpans(text) {
		label := text[sp[0]+1 : sp[1]]
		key := NormalizeTag(label)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, Tag{key, label})
		if len(out) == maxTagsPerPost {
			break
		}
	}
	return out
}

// ExtractTagSpans returns the byte ranges [start,end) of every hashtag in
// text, '#' included. A tag starts with # at the beginning or after a
// non-word character and continues with letters, digits or _. One pass.
func ExtractTagSpans(text string) [][2]int {
	var out [][2]int
	prevWord := false
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		if r == '#' && !prevWord {
			j, n := i+size, 0
			for j < len(text) {
				r2, s2 := utf8.DecodeRuneInString(text[j:])
				if !isTagRune(r2) {
					break
				}
				j += s2
				n++
			}
			if n >= minTagRunes && n <= maxTagRunes {
				out = append(out, [2]int{i, j})
			}
			prevWord = n > 0
			i = j
			continue
		}
		prevWord = isTagRune(r)
		i += size
	}
	return out
}

func isTagRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }

// NormalizeTag lowercases and strips Central European diacritics so that
// "#Škoda" and "#skoda" are the same tag. Returns "" for invalid input.
func NormalizeTag(s string) string {
	s = strings.TrimPrefix(s, "#")
	var b strings.Builder
	n := 0
	for _, r := range strings.ToLower(s) {
		if !isTagRune(r) {
			return ""
		}
		if m, ok := fold[r]; ok {
			r = m
		}
		b.WriteRune(r)
		n++
	}
	if n < minTagRunes || n > maxTagRunes {
		return ""
	}
	return b.String()
}

var fold = map[rune]rune{
	'á': 'a', 'ä': 'a', 'ą': 'a', 'č': 'c', 'ć': 'c', 'ď': 'd', 'é': 'e', 'ě': 'e', 'ę': 'e', 'ë': 'e',
	'í': 'i', 'ĺ': 'l', 'ľ': 'l', 'ł': 'l', 'ň': 'n', 'ń': 'n', 'ó': 'o', 'ô': 'o', 'ö': 'o', 'ő': 'o',
	'ř': 'r', 'ŕ': 'r', 'š': 's', 'ś': 's', 'ß': 's', 'ť': 't', 'ú': 'u', 'ů': 'u', 'ü': 'u', 'ű': 'u',
	'ý': 'y', 'ž': 'z', 'ź': 'z', 'ż': 'z',
}
