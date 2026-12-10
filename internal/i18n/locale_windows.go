//go:build windows

package i18n

import "golang.org/x/sys/windows"

// systemLocale gets the Windows user interface language (e.g. zh-CN), returns empty on failure.
func systemLocale() string {
	langs, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	if err != nil || len(langs) == 0 {
		return ""
	}
	return langs[0]
}
