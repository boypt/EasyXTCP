//go:build !windows

package i18n

// systemLocale 非 Windows 下走环境变量，返回空。
func systemLocale() string { return "" }
