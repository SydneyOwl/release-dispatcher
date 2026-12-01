package httpapi

import (
	"net/http"
	"strconv"
	"strings"
)

type shareMessage string

const (
	shareCodeRequired   shareMessage = "code-required"
	shareRateLimited    shareMessage = "rate-limited"
	shareCodeUnreadable shareMessage = "code-unreadable"
	shareCodeInvalid    shareMessage = "code-invalid"
	shareUnavailable    shareMessage = "unavailable"
)

type shareText struct {
	Title, Language, Build, Size, Expiry, Code, Download, Unavailable string
	Messages                                                          map[shareMessage]string
}

var shareTextByLocale = map[string]shareText{
	"zh-CN": {
		Title:       "下载发布产物",
		Language:    "语言",
		Build:       "构建号",
		Size:        "文件大小",
		Expiry:      "到期时间",
		Code:        "提取码",
		Download:    "下载产物",
		Unavailable: "链接不可用",
		Messages: map[shareMessage]string{
			shareCodeRequired:   "请输入提取码下载。",
			shareRateLimited:    "尝试次数过多，请三分钟后重试。",
			shareCodeUnreadable: "无法读取提取码，请重试。",
			shareCodeInvalid:    "提取码不正确。",
			shareUnavailable:    "分享链接已失效或不存在。",
		},
	},
	"en": {
		Title:       "Download release artifact",
		Language:    "Language",
		Build:       "Build number",
		Size:        "File size",
		Expiry:      "Expires",
		Code:        "Access code",
		Download:    "Download artifact",
		Unavailable: "Link unavailable",
		Messages: map[shareMessage]string{
			shareCodeRequired:   "Enter the access code to download the artifact.",
			shareRateLimited:    "Too many attempts. Try again in three minutes.",
			shareCodeUnreadable: "Could not read the access code. Try again.",
			shareCodeInvalid:    "The access code is incorrect.",
			shareUnavailable:    "This share link has expired or does not exist.",
		},
	},
}

func shareLocale(r *http.Request) string {
	if locale := r.URL.Query().Get("lang"); locale == "zh-CN" || locale == "en" {
		return locale
	}
	if cookie, err := r.Cookie("rd_locale"); err == nil && (cookie.Value == "zh-CN" || cookie.Value == "en") {
		return cookie.Value
	}

	bestLocale, bestQuality := "zh-CN", 0.0
	for _, preference := range strings.Split(strings.Join(r.Header.Values("Accept-Language"), ","), ",") {
		tag, weight, weighted := strings.Cut(preference, ";")
		base, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(tag)), "-")
		var locale string
		switch base {
		case "zh":
			locale = "zh-CN"
		case "en":
			locale = "en"
		default:
			continue
		}
		quality := 1.0
		if weighted {
			name, value, ok := strings.Cut(weight, "=")
			if !ok || !strings.EqualFold(strings.TrimSpace(name), "q") {
				continue
			}
			parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
			if err != nil {
				continue
			}
			quality = parsed
		}
		if quality > bestQuality && quality <= 1 {
			bestLocale, bestQuality = locale, quality
		}
	}
	return bestLocale
}
