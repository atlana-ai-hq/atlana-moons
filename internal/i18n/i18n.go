// Package i18n translates the moons messages. English is the source language:
// each message is written in English in the code, and that text is the key in
// the Portuguese catalog (pt_br.go). A missing translation falls back to English.
package i18n

import (
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
)

// Lang is a supported output language.
type Lang string

const (
	English    Lang = "en"
	Portuguese Lang = "pt-BR"
)

var current atomic.Value // Lang

func init() { current.Store(English) }

// Set changes the output language.
func Set(l Lang) { current.Store(l) }

// Current returns the output language.
func Current() Lang { return current.Load().(Lang) }

// Detect picks the language from MOONS_LANG, then LC_ALL, LC_MESSAGES and
// LANG, like most Unix tools. Anything starting with "pt" means Portuguese.
func Detect(getenv func(string) string) Lang {
	if getenv == nil {
		return English
	}
	for _, k := range []string{"MOONS_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		v := strings.ToLower(strings.TrimSpace(getenv(k)))
		if v == "" || v == "c" || v == "posix" {
			continue
		}
		if strings.HasPrefix(v, "pt") {
			return Portuguese
		}
		return English
	}
	return English
}

// T translates a fixed message.
func T(msg string) string {
	if Current() == Portuguese {
		if t, ok := ptBR[msg]; ok {
			return t
		}
	}
	return msg
}

// Sprintf translates format and then formats it.
func Sprintf(format string, args ...any) string { return fmt.Sprintf(T(format), args...) }

// Errorf translates format and then builds the error (%w works as in fmt.Errorf).
func Errorf(format string, args ...any) error { return fmt.Errorf(T(format), args...) }

// New translates msg and returns it as an error.
func New(msg string) error { return errors.New(T(msg)) }

// sentinel is an error whose text is translated when it's printed, so package
// level error values follow the language chosen at startup.
type sentinel struct{ msg string }

func (s *sentinel) Error() string { return T(s.msg) }

// Sentinel returns a comparable error value (for errors.Is) with a translated message.
func Sentinel(msg string) error { return &sentinel{msg} }

// add merges a part of the Portuguese catalog; each file of the catalog calls it from init.
func add(m map[string]string) {
	for k, v := range m {
		ptBR[k] = v
	}
}
