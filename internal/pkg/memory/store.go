// Package memory stores a small set of facts for a personal Utsei instance.
package memory

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const (
	maxFacts      = 64
	maxKeyRunes   = 64
	maxValueRunes = 280
	maxMatches    = 3
)

var (
	ErrInvalidFact = errors.New("memory requires a key up to 64 characters and a value up to 280 characters")
	ErrFull        = errors.New("memory is full; forget an entry before adding another")
)

type Fact struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type Store struct {
	mu    sync.Mutex
	path  string
	facts map[string]string
}

func Open(path string) (*Store, error) {
	s := &Store{path: path, facts: make(map[string]string)}
	file, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(file, &s.facts); err != nil {
		return nil, err
	}
	if s.facts == nil || len(s.facts) > maxFacts {
		return nil, errors.New("invalid memory file")
	}
	return s, nil
}

func (s *Store) Remember(key, value string) error {
	key = normalize(key)
	value = strings.TrimSpace(value)
	if key == "" || value == "" || utf8.RuneCountInString(key) > maxKeyRunes || utf8.RuneCountInString(value) > maxValueRunes {
		return ErrInvalidFact
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old, exists := s.facts[key]
	if old == value {
		return nil
	}
	if !exists && len(s.facts) >= maxFacts {
		return ErrFull
	}
	s.facts[key] = value
	if err := s.save(); err != nil {
		if exists {
			s.facts[key] = old
		} else {
			delete(s.facts, key)
		}
		return err
	}
	return nil
}

func (s *Store) Forget(key string) (bool, error) {
	key = normalize(key)
	s.mu.Lock()
	defer s.mu.Unlock()
	value, exists := s.facts[key]
	if !exists {
		return false, nil
	}
	delete(s.facts, key)
	if err := s.save(); err != nil {
		s.facts[key] = value
		return false, err
	}
	return true, nil
}

func (s *Store) Search(query string) []Fact {
	normalized := normalize(query)
	tokens := words(normalized)
	type match struct {
		fact  Fact
		score int
	}
	var matches []match
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, value := range s.facts {
		score := 0
		switch {
		case key == normalized:
			score = 100
		case key == "name":
			if mentionsOwnName(normalized) {
				score = 90
			}
		default:
			for _, word := range words(key + " " + value) {
				if slices.Contains(tokens, word) {
					score++
				}
			}
		}
		if score > 0 {
			matches = append(matches, match{Fact{Key: key, Value: value}, score})
		}
	}
	slices.SortFunc(matches, func(a, b match) int {
		if a.score != b.score {
			return b.score - a.score
		}
		return strings.Compare(a.fact.Key, b.fact.Key)
	})
	facts := make([]Fact, 0, min(maxMatches, len(matches)))
	for _, item := range matches[:min(maxMatches, len(matches))] {
		facts = append(facts, item.fact)
	}
	return facts
}

func mentionsOwnName(query string) bool {
	for _, phrase := range []string{"namaku", "nama saya", "nama aku", "my name", "call me", "panggil aku", "panggil saya"} {
		if strings.Contains(" "+query+" ", " "+phrase+" ") {
			return true
		}
	}
	return false
}

func normalize(text string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	}), " ")
}

func words(text string) []string {
	var out []string
	for _, word := range strings.Fields(normalize(text)) {
		if utf8.RuneCountInString(word) < 3 || slices.Contains(out, word) {
			continue
		}
		switch word {
		case "aku", "saya", "kamu", "yang", "dan", "dari", "untuk", "apa", "gimana", "tolong", "suka", "favorit", "prefer", "favorite", "like", "the", "for", "and", "with", "about", "you", "what", "please", "can":
			continue
		}
		out = append(out, word)
	}
	return out
}

// save replaces the file only after a complete write.
func (s *Store) save() error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".memory-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := json.NewEncoder(file).Encode(s.facts); err != nil {
		file.Close()
		return err
	}
	syncErr := file.Sync()
	closeErr := file.Close()
	if err := errors.Join(syncErr, closeErr); err != nil {
		return fmt.Errorf("flush memory: %w", err)
	}
	return os.Rename(file.Name(), s.path)
}
