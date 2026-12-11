package i18n

import (
	"testing"
)

func TestEnglishFallback(t *testing.T) {
	SetLocale("en_US.UTF-8")
	if Tag() != "en" {
		t.Fatalf("Tag() = %q, want en", Tag())
	}
	if !En {
		t.Fatal("En should be true for English")
	}
	if got := T("Hello"); got != "Hello" {
		t.Fatalf("T in English = %q, want fallback", got)
	}
	if got := Tf("%d total", 3); got != "3 total" {
		t.Fatalf("Tf = %q, want %q", got, "3 total")
	}
}

func TestChineseLocale(t *testing.T) {
	SetLocale("zh_CN.UTF-8")
	defer SetLocale("en")
	if En {
		t.Fatal("En should be false for Chinese")
	}
	if got := T("Target address"); got != "目标地址" {
		t.Fatalf("T translation = %q, want %q", got, "目标地址")
	}
	if got := TID("Target address", "fallback"); got != "目标地址" {
		t.Fatalf("TID translation = %q, want %q", got, "目标地址")
	}
	// Untranslated message falls back to English source.
	if got := T("untranslated probe string"); got != "untranslated probe string" {
		t.Fatalf("fallback = %q", got)
	}
	if got := TID("untranslated probe string", "fallback"); got != "fallback" {
		t.Fatalf("TID fallback = %q, want %q", got, "fallback")
	}
}

func TestCustomModeTranslations(t *testing.T) {
	SetLocale("zh_CN.UTF-8")
	defer SetLocale("en")
	for source, want := range map[string]string{
		"&Browse":     "浏览(&B)",
		"Custom":      "自定义",
		"Config file": "自定义配置文件",
		"Choose or drop a .toml frpc config file.": "请选择或拖入 .toml frpc 配置文件。",
		"Copy Dest./Local":                         "复制目标/本地地址",
		"Role":                                     "角色",
		"Name":                                     "名称",
		"Dest./Local":                              "目标/本地",
		"Summary":                                  "摘要",
	} {
		if got := T(source); got != want {
			t.Errorf("T(%q) = %q, want %q", source, got, want)
		}
	}
	if got := Tf("Loaded %d custom frpc entries.", 3); got != "已加载 3 个自定义 frpc 配置项。" {
		t.Errorf("custom entry translation = %q", got)
	}
}

func TestLocaleMatching(t *testing.T) {
	for tag, wantEn := range map[string]bool{
		"zh_CN.UTF-8": true, "zh_TW.UTF-8": true, "zh-Hans-CN": true,
		"zh": true, "ZH_cn": true, "en_US.UTF-8": false, "en": false,
		"C": false, "POSIX": false, "ja_JP.UTF-8": false, "": false,
	} {
		_ = tag
		_ = wantEn
	}
	// zh variants resolve to Chinese, everything else to English.
	for _, zhTag := range []string{"zh", "zh-CN", "zh_CN.UTF-8", "zh-TW", "zh-Hans-CN", "ZH_cn"} {
		SetLocale(zhTag)
		if En {
			t.Fatalf("SetLocale(%q) should select Chinese", zhTag)
		}
	}
	for _, enTag := range []string{"", "en", "en_US.UTF-8", "C", "POSIX", "ja_JP.UTF-8", "fr-FR", "xx-YY", "zh-", "zh-!!!"} {
		SetLocale(enTag)
		if !En {
			t.Fatalf("SetLocale(%q) should fall back to English", enTag)
		}
	}
}

func TestSetEnglishCompat(t *testing.T) {
	SetEnglish(false)
	defer SetEnglish(true)
	if En {
		t.Fatal("SetEnglish(false) should select Chinese")
	}
	SetEnglish(true)
	if !En {
		t.Fatal("SetEnglish(true) should select English")
	}
	if T("Hi") != "Hi" {
		t.Fatal("English T should return source")
	}
}
