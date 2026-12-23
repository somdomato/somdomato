package access

import (
	"regexp"
	"strings"
)

type uaRule struct {
	token string // trecho procurado no User-Agent (minúsculo)
	name  string
}

// A ordem importa: quase todo navegador se declara "Chrome" e "Safari", então
// os específicos vêm antes. Players e robôs vêm antes de todos.
var browserRules = []uaRule{
	{"googlebot", "Googlebot"}, {"bingbot", "Bingbot"}, {"facebookexternalhit", "Facebook (robô)"},
	{"whatsapp/", "WhatsApp"}, {"telegrambot", "Telegram (robô)"},
	{"vlc/", "VLC"}, {"winamp", "Winamp"}, {"foobar2000", "foobar2000"}, {"itunes/", "iTunes"},
	{"applecoremedia", "Player da Apple"}, {"exoplayer", "ExoPlayer"}, {"stagefright", "Player do Android"},
	{"lavf/", "FFmpeg"}, {"mpv", "mpv"}, {"mplayer", "MPlayer"}, {"tunein", "TuneIn"},
	{"curl/", "curl"}, {"wget/", "Wget"}, {"python", "Python (robô)"}, {"go-http-client", "Go (robô)"},
	{"instagram", "Instagram"}, {"fban/", "Facebook"}, {"fbav/", "Facebook"}, {"fb_iab", "Facebook"},
	{"tiktok", "TikTok"}, {"musical_ly", "TikTok"},
	{"edg/", "Edge"}, {"edga/", "Edge"}, {"edgios/", "Edge"}, {"edge/", "Edge"},
	{"opr/", "Opera"}, {"opera", "Opera"}, {"samsungbrowser/", "Samsung Internet"},
	{"vivaldi/", "Vivaldi"}, {"yabrowser/", "Yandex"}, {"ucbrowser/", "UC Browser"}, {"miuibrowser/", "Mi Browser"},
	{"duckduckgo/", "DuckDuckGo"},
	{"fxios/", "Firefox"}, {"firefox/", "Firefox"}, {"crios/", "Chrome"},
	{"; wv)", "Android WebView"}, {"okhttp", "App Android"},
	{"chrome/", "Chrome"},
	{"msie ", "Internet Explorer"}, {"trident/", "Internet Explorer"},
	{"safari/", "Safari"},
}

var (
	botRe       = regexp.MustCompile(`bot\b|crawl|spider|slurp|preview|monitor|scan`)
	safariVerRe = regexp.MustCompile(`version/(\d+)`)
	leadVerRe   = regexp.MustCompile(`^/?(\d+)`)
	androidRe   = regexp.MustCompile(`android (\d+)`)
	iosRe       = regexp.MustCompile(`os (\d+)[_.](\d+)`)
	windowsRe   = regexp.MustCompile(`windows nt (\d+\.\d+)`)
)

var windowsNames = map[string]string{
	"10.0": "Windows 10/11", "6.3": "Windows 8.1", "6.2": "Windows 8", "6.1": "Windows 7",
	"6.0": "Windows Vista", "5.1": "Windows XP",
}

// ParseUserAgent extrai navegador (ou player) e sistema operacional. É uma
// heurística: o cliente declara o que quiser. Vazio = não identificado.
func ParseUserAgent(raw string) (browser, os string) {
	ua := strings.ToLower(raw)
	return parseBrowser(ua), parseOS(ua)
}

func parseBrowser(ua string) string {
	for _, r := range browserRules {
		i := strings.Index(ua, r.token)
		if i < 0 {
			continue
		}
		if r.name == "Safari" {
			if m := safariVerRe.FindStringSubmatch(ua); m != nil {
				return "Safari " + m[1]
			}
			return r.name
		}
		// Só há versão confiável logo após "nome/".
		if strings.HasSuffix(r.token, "/") {
			if m := leadVerRe.FindStringSubmatch(ua[i+len(r.token):]); m != nil && !botRe.MatchString(ua) {
				return r.name + " " + m[1]
			}
		}
		// "Chrome" com assinatura de robô é robô.
		if r.name == "Chrome" && botRe.MatchString(ua) {
			return "Robô"
		}
		return r.name
	}
	if botRe.MatchString(ua) {
		return "Robô"
	}
	return ""
}

func parseOS(ua string) string {
	if m := windowsRe.FindStringSubmatch(ua); m != nil {
		if n, ok := windowsNames[m[1]]; ok {
			return n
		}
		return "Windows"
	}
	switch {
	case strings.Contains(ua, "windows"):
		return "Windows"
	case strings.Contains(ua, "iphone"), strings.Contains(ua, "ipad"), strings.Contains(ua, "ipod"):
		name := "iOS"
		if strings.Contains(ua, "ipad") {
			name = "iPadOS"
		}
		if m := iosRe.FindStringSubmatch(ua); m != nil {
			return name + " " + m[1] + "." + m[2]
		}
		return name
	case strings.Contains(ua, "tizen"):
		return "Tizen (TV)"
	case strings.Contains(ua, "web0s"), strings.Contains(ua, "webos"):
		return "webOS (TV)"
	case strings.Contains(ua, "android"):
		if m := androidRe.FindStringSubmatch(ua); m != nil {
			return "Android " + m[1]
		}
		return "Android"
	case strings.Contains(ua, "cros "):
		return "ChromeOS"
	case strings.Contains(ua, "mac os x"), strings.Contains(ua, "macintosh"), strings.Contains(ua, "darwin"):
		return "macOS"
	case strings.Contains(ua, "linux"), strings.Contains(ua, "ubuntu"):
		return "Linux"
	}
	return ""
}
