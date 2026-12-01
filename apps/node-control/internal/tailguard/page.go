package tailguard

import (
	_ "embed"
	"net/http"

	"github.com/valentinalexeev/headlamp/apps/node-control/internal/ui"
)

//go:embed static/tailguard.html
var pageHTML []byte

//go:embed static/tailguard.js
var pageJS []byte

// asset serves an embedded file with headers that forbid framing, sniffing, caching and any script
// or style
// that is not from this origin.
func asset(contentType string, body []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		h := w.Header()
		h.Set("Content-Type", contentType)
		h.Set("Cache-Control", "no-store")
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", ui.PageCSP)
		_, _ = w.Write(body)
	}
}

func (m *Module) page(w http.ResponseWriter, r *http.Request) {
	asset("text/html; charset=utf-8", pageHTML)(w, r)
}

func (m *Module) script(w http.ResponseWriter, r *http.Request) {
	asset("text/javascript; charset=utf-8", pageJS)(w, r)
}
