package i18n

import (
	"embed"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/BurntSushi/toml"
)

//go:embed locales/*.toml
var localeFS embed.FS

var (
	mu           sync.RWMutex
	translations map[string]string
	tag          = "en"
	// En reports whether the active UI language is English.
	// Kept for compatibility (e.g. template selection); new code
	// should prefer T/Tf, which follow the active locale.
	En = true
)

func init() {
	translations = make(map[string]string)
	if data, err := localeFS.ReadFile("locales/zh.toml"); err == nil {
		var messages map[string]struct {
			Other string `toml:"other"`
		}
		if _, err := toml.Decode(string(data), &messages); err == nil {
			for id, message := range messages {
				if message.Other != "" {
					translations[id] = message.Other
				}
			}
		}
	}
	SetLocale(detectTag())
}

// T returns the localized message for msg, falling back to its English source.
func T(msg string) string {
	mu.RLock()
	defer mu.RUnlock()
	if En {
		return msg
	}
	if translated, ok := translations[msg]; ok {
		return translated
	}
	return msg
}

// Tf localizes format with T and applies fmt.Sprintf.
func Tf(format string, args ...any) string {
	return fmt.Sprintf(T(format), args...)
}

// TID returns the localized message for an explicit message ID.
// Use it only when the same English text needs different translations
// in different contexts; otherwise prefer T.
func TID(id, fallback string) string {
	mu.RLock()
	defer mu.RUnlock()
	if !En {
		if translated, ok := translations[id]; ok {
			return translated
		}
	}
	return fallback
}

// SetEnglish switches the UI language (tests / special cases).
func SetEnglish(en bool) {
	if en {
		SetLocale("en")
		return
	}
	SetLocale("zh-CN")
}

// SetLocale switches the UI language by BCP 47 tag, locale name or
// LANG-style value (e.g. "zh-CN", "zh_CN.UTF-8", "en_US.UTF-8").
// Unrecognized tags fall back to English.
func SetLocale(name string) {
	next := matchTag(name)
	mu.Lock()
	tag = next
	En = next == "en"
	mu.Unlock()
}

// Tag returns the active BCP 47 language tag ("en" or "zh").
func Tag() string {
	mu.RLock()
	defer mu.RUnlock()
	return tag
}

func matchTag(name string) string {
	norm := strings.ToLower(normalizeTag(name))
	if norm == "zh" {
		return "zh"
	}
	if !strings.HasPrefix(norm, "zh-") {
		return "en"
	}
	for _, subtag := range strings.Split(strings.TrimPrefix(norm, "zh-"), "-") {
		if len(subtag) == 0 || len(subtag) > 8 {
			return "en"
		}
		for _, c := range subtag {
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
				return "en"
			}
		}
	}
	return "zh"
}

// normalizeTag converts LANG-style values ("zh_CN.UTF-8") to BCP 47
// ("zh-CN").
func normalizeTag(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if i := strings.Index(s, "."); i >= 0 {
		s = s[:i]
	}
	if i := strings.Index(s, "@"); i >= 0 {
		s = s[:i]
	}
	s = strings.ReplaceAll(s, "_", "-")
	return strings.TrimSpace(s)
}

// detectTag returns the system locale tag, or "" for English default.
func detectTag() string {
	if loc := systemLocale(); loc != "" {
		return loc
	}
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}
