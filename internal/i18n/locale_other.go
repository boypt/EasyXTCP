//go:build !windows

package i18n

// systemLocale uses environment variables on non-Windows, returns empty.
func systemLocale() string { return "" }
