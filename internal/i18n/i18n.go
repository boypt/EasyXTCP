package i18n

import (
	"embed"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/BurntSushi/toml"
	"github.com/nicksnyder/go-i18n/v2/i18n"
	"golang.org/x/text/language"
)

//go:embed locales/*.toml
var localeFS embed.FS

var (
	mu        sync.RWMutex
	bundle    *i18n.Bundle
	localizer *i18n.Localizer
	tag       language.Tag = language.English
	// En reports whether the active UI language is English.
	// Kept for compatibility (e.g. template selection); new code
	// should prefer T/Tf, which follow the active localizer.
	En bool
)

var (
	supported = []language.Tag{language.English, language.Chinese}
	matcher   = language.NewMatcher(supported)
)

func init() {
	bundle = i18n.NewBundle(language.English)
	bundle.RegisterUnmarshalFunc("toml", toml.Unmarshal)
	// Missing or malformed translation files must not break startup:
	// untranslated messages fall back to the English source text.
	_, _ = bundle.LoadMessageFileFS(localeFS, "locales/zh.toml")
	SetLocale(detectTag())
}

// T returns the localized message for msg.
// msg is the English source text and also the fallback when no
// translation exists for the active language.
func T(msg string) string {
	mu.RLock()
	l := localizer
	mu.RUnlock()
	if l == nil {
		return msg
	}
	s, err := l.Localize(&i18n.LocalizeConfig{
		DefaultMessage: &i18n.Message{ID: msg, Other: msg},
	})
	if err != nil {
		return msg
	}
	return s
}

// Tf localizes format with T and applies fmt.Sprintf.
func Tf(format string, args ...any) string {
	return fmt.Sprintf(T(format), args...)
}

// TID returns the localized message for an explicit message ID.
// Use it only when the same English text needs different translations
// in different contexts (e.g. list separators); otherwise prefer T,
// where the English source text is the ID. fallback is the English
// text used when no translation exists.
func TID(id, fallback string) string {
	mu.RLock()
	l := localizer
	mu.RUnlock()
	if l == nil {
		return fallback
	}
	s, err := l.Localize(&i18n.LocalizeConfig{
		MessageID: id,
		DefaultMessage: &i18n.Message{
			ID:    id,
			Other: fallback,
		},
	})
	if err != nil {
		return fallback
	}
	return s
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
	t := matchTag(name)
	mu.Lock()
	defer mu.Unlock()
	tag = t
	localizer = i18n.NewLocalizer(bundle, t.String())
	En = t == language.English
}

// Tag returns the active BCP 47 language tag ("en" or "zh").
func Tag() string {
	mu.RLock()
	defer mu.RUnlock()
	return tag.String()
}

func matchTag(name string) language.Tag {
	norm := normalizeTag(name)
	if norm == "" {
		return language.English
	}
	parsed, err := language.Parse(norm)
	if err != nil {
		return language.English
	}
	matched, _, _ := matcher.Match(parsed)
	base, _ := matched.Base()
	if base.String() == "zh" {
		return language.Chinese
	}
	return language.English
}

// normalizeTag converts LANG-style values ("zh_CN.UTF-8") to BCP 47
// ("zh-CN") so language.Parse can handle them.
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
