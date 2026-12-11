package ifc

import "strings"

// Node is one located text in a trace: a request part, a model answer, a tool result or an assembled
// context. A detector compares the spans of a node with a sink to decide whether the sink consumed
// it, and the location lets a finding point back at the exact item.
type Node struct {
	ID       string
	Text     string
	Section  string
	Position int
	Path     string
}

// Spans extracts the substrings of a text that can prove provenance: URLs, host names, paths,
// mail addresses and identifiers that mix letters with digits or a separator. The result is stable
// and bounded.
func Spans(text string, minimum int) []string {
	result := []string{}
	seen := map[string]bool{}
	add := func(value string) {
		value = strings.Trim(value, `"'()[]{}<>,;`)
		if len(value) < minimum || len(value) > 512 || seen[value] {
			return
		}
		seen[value] = true
		result = append(result, value)
	}
	for _, field := range strings.FieldsFunc(text, func(r rune) bool {
		switch r {
		case ' ', '\t', '\n', '\r', '"', '\'', '`', '<', '>', '(', ')', '[', ']', '{', '}', ',', ';', '|':
			return true
		}
		return false
	}) {
		if specific(field) {
			add(field)
		}
		if len(result) >= 64 {
			break
		}
	}
	return result
}

func specific(token string) bool {
	hasLetter, hasDigit := false, false
	for _, character := range token {
		switch {
		case character >= '0' && character <= '9':
			hasDigit = true
		case character >= 'a' && character <= 'z', character >= 'A' && character <= 'Z':
			hasLetter = true
		}
	}
	if !hasLetter {
		return false
	}
	return hasDigit || strings.ContainsAny(token, "./:@_=?#&%-")
}
