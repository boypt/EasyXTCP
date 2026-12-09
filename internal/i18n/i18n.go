package i18n

import (
	"os"
	"strings"
)

// En 为 true 时界面显示英文，否则中文。进程启动时按系统语言自动判定一次，
// 测试可用 SetEnglish 覆盖。
var En bool

func init() { En = detect() }

// SetEnglish 测试/特殊场景下手动覆盖语言。
func SetEnglish(en bool) { En = en }

// T 取文案：中文系统返回 zh，其他语言返回 en。
func T(zh, en string) string {
	if En {
		return en
	}
	return zh
}

// detect 中文返回 false（用中文），其他返回 true（用英文）。
func detect() bool {
	if tag := systemLocale(); tag != "" {
		return !isChinese(tag)
	}
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return !isChinese(v)
		}
	}
	return true
}

func isChinese(tag string) bool {
	tag = strings.ToLower(tag)
	return tag == "zh" || strings.HasPrefix(tag, "zh-") || strings.HasPrefix(tag, "zh_")
}
