//go:build windows

package i18n

import "golang.org/x/sys/windows"

// systemLocale 取 Windows 用户界面语言（如 zh-CN），失败返回空。
func systemLocale() string {
	langs, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	if err != nil || len(langs) == 0 {
		return ""
	}
	return langs[0]
}
