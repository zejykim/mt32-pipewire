package midi

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

// DefaultFaviconBg is the fallback flat accent background color used for SVG favicons.
const DefaultFaviconBg = "#D92638"

var faviconHexColorRegex = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// NormalizeFaviconBg validates a #RRGGBB hex color and falls back to DefaultFaviconBg.
func NormalizeFaviconBg(bg string) string {
	clean := strings.TrimSpace(bg)
	if faviconHexColorRegex.MatchString(clean) {
		return clean
	}
	return DefaultFaviconBg
}

// RenderFaviconSVG renders a 64x64 flat SVG favicon using DefaultFaviconBg.
func RenderFaviconSVG() string {
	return RenderFaviconSVGWithColor(DefaultFaviconBg)
}

// RenderFaviconSVGWithColor renders a 64x64 flat SVG favicon with a validated #RRGGBB background color.
func RenderFaviconSVGWithColor(bgColor string) string {
	fill := NormalizeFaviconBg(bgColor)
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">
  <rect x="2" y="2" width="60" height="60" rx="16" fill="%s" />
  <g fill="none" stroke="#ffffff" stroke-width="3.5" stroke-linecap="round" stroke-linejoin="round">
    <rect x="14" y="18" width="36" height="28" rx="4" />
    <line x1="23" y1="18" x2="23" y2="33" />
    <line x1="32" y1="18" x2="32" y2="33" />
    <line x1="41" y1="18" x2="41" y2="33" />
    <line x1="26" y1="33" x2="26" y2="46" />
    <line x1="38" y1="33" x2="38" y2="46" />
  </g>
</svg>
`, fill)
}

func (m *Manager) handleFavicon(w http.ResponseWriter, r *http.Request) {
	svg := RenderFaviconSVGWithColor(r.URL.Query().Get("bg"))
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
	w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(svg))
}
