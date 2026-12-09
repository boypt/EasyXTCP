package i18n

import (
	"fmt"
	"testing"
)

func TestIsChinese(t *testing.T) {
	for tag, want := range map[string]bool{
		"zh_CN.UTF-8": true, "zh_TW.UTF-8": true, "zh-Hans-CN": true,
		"zh": true, "ZH_cn": true, "en_US.UTF-8": false, "en": false,
		"C": false, "POSIX": false, "ja_JP.UTF-8": false, "": false,
	} {
		if got := isChinese(tag); got != want {
			t.Fatalf("isChinese(%q) = %v, want %v", tag, got, want)
		}
	}
}

func TestDetectFromEnv(t *testing.T) {
	t.Setenv("LC_ALL", "zh_CN.UTF-8")
	t.Setenv("LC_MESSAGES", "")
	if detect() {
		t.Fatal("zh locale should not be English")
	}
	t.Setenv("LC_ALL", "en_US.UTF-8")
	if !detect() {
		t.Fatal("en locale should be English")
	}
}

func TestT(t *testing.T) {
	SetEnglish(false)
	defer SetEnglish(false)
	if T("中", "en") != "中" {
		t.Fatal("should return zh")
	}
	SetEnglish(true)
	if T("中", "en") != "en" {
		t.Fatal("should return en")
	}
	if got := fmt.Sprintf(T("共 %d 个", "%d total"), 3); got != "3 total" {
		t.Fatalf("T should pick en template: %s", got)
	}
}
