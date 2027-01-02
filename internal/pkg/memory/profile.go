package memory

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	nameStatement       = regexp.MustCompile(`(?i)^(?:my name is|namaku|nama saya|nama aku)(?: adalah)?\s+([\p{L}][\p{L}'’.-]*(?:\s+[\p{L}][\p{L}'’.-]*){0,3})[.!]?$`)
	favoriteStatement   = regexp.MustCompile(`(?i)^(?:my (.{2,32}?) favou?rite is|my favou?rite (.{2,32}?) is|(.{2,32}?) favorit(?:ku| saya| aku)(?: adalah)?)\s+([^.!?\n]{2,80})[.!]?$`)
	preferenceStatement = regexp.MustCompile(`(?i)^(?:i like|aku suka|saya suka)\s+([^.!?\n]{2,36})[.!]?$`)
)

// Observe saves narrowly recognized first-person profile statements from the current turn.
func (s *Store) Observe(message string) error {
	message = strings.TrimSpace(message)
	if parts := nameStatement.FindStringSubmatch(message); parts != nil {
		name := strings.TrimSpace(strings.TrimRight(parts[1], "."))
		if utf8.RuneCountInString(name) <= 40 {
			return s.Remember("name", name)
		}
	}
	if parts := favoriteStatement.FindStringSubmatch(message); parts != nil {
		return s.Remember("favorite "+parts[1]+parts[2]+parts[3], parts[4])
	}
	if parts := preferenceStatement.FindStringSubmatch(message); parts != nil {
		return s.Remember("likes "+parts[1], parts[1])
	}
	return nil
}
