package enroll

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// The public enrolment handler serves ONLY GET /e/{token} and GET /sub/{secret}. It is meant to run
// on a private address behind a reverse proxy, so it exposes nothing else: every other path or
// method answers an empty 404, byte-identical to an unknown or used token. It never logs request
// paths: they carry one-time tokens and subscription secrets.
//
// Clients whose app only opens from a tap (karing, clash) get a small HTML page with an "Open in ..."
// button instead of the 302; the others get the 302. Neither carries the device name or owner: the
// deep link label is the neutral profile_name.
//
// Link previews: messengers fetch a pasted URL to render a preview, which would consume a
// single-use /e/ link before the person taps it. Requests whose User-Agent contains (case-insensitive)
// one of PreviewUAMarkers get the same empty 404 and do NOT consume the token; /sub/ answers them
// the same way. An empty or missing User-Agent is a normal client.

// PreviewUAMarkers are case-insensitive substrings of link-preview and crawler User-Agents.
// iMessage's preview fetch identifies as facebookexternalhit/Twitterbot. "apple" is deliberately
// absent (real Safari).
var PreviewUAMarkers = []string{
	"facebookexternalhit", "twitterbot", "telegrambot", "whatsapp", "slackbot", "discordbot",
	"skypeuripreview", "linkedinbot", "embedly", "bot", "crawler", "spider", "preview",
	"linkexpanding", "google-", "vkshare", "viber",
}

func isPreview(userAgent string) bool {
	ua := strings.ToLower(userAgent)
	for _, m := range PreviewUAMarkers {
		if strings.Contains(ua, m) {
			return true
		}
	}
	return false
}

const landingTemplate = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="robots" content="noindex"><title>Open in {client}</title>
<link rel="stylesheet" href="/s/style.css">
</head><body><main class="center">` +
	`<div class="brand"><span class="lamp" aria-hidden="true"></span>headlamp</div>
<p>Tap the button to add the profile in {client}.</p>` +
	`<p><a class="btn" href="{href}">Open in {client}</a></p></main></body></html>
`

// pyEscape is Python's html.escape(s, quote=True).
var pyEscape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#x27;")

// publicStore is what the public handler needs from the Store.
type publicStore interface {
	ConsumeToken(token string) (*Device, error)
	VerifySecret(secret string) (*Device, error)
	SubscriptionSecret(deviceID int64) (string, error)
}

// profileToucher is the optional part of a store that records profile downloads (#436).
type profileToucher interface {
	TouchProfile(deviceID, at int64, format string) error
	Clock() func() time.Time
}

// Public is the public enrolment handler.
type Public struct {
	store publicStore
	cfg   IngressConfig
	// profileCfg, when set, gives the ingresses of the moment for a profile (the approved set can
	// change at run time); cfg then only supplies the link host.
	profileCfg func(ctx context.Context) IngressConfig
}

// NewPublic returns the public handler over store.
func NewPublic(store Backend, cfg IngressConfig) *Public { return newPublic(store, cfg) }

// NewPublicFor returns the public handler over store whose profiles list the ingresses the
// registry has approved at the time of the request.
func NewPublicFor(store Backend, reg *Registry) *Public { return newPublicFor(store, reg, nil) }

// newPublicFor is NewPublicFor with the bridge selection overrides of sel (#314); nil: none.
func newPublicFor(store Backend, reg *Registry, sel *Selector) *Public {
	p := newPublic(store, reg.LinkConfig())
	p.profileCfg = func(ctx context.Context) IngressConfig {
		// the readings the page and the reconcile loop keep fresh: a profile request never waits for
		// the network
		return sel.Apply(reg.Current(ctx, false).Cfg)
	}
	return p
}

func newPublic(store publicStore, cfg IngressConfig) *Public { return &Public{store: store, cfg: cfg} }

// Register routes everything on mux to the handler, which answers an empty 404 to all but the two
// routes, and adds the style of the public pages (/s/style.css, /s/fonts/<file>).
func (p *Public) Register(mux *http.ServeMux) {
	mux.HandleFunc("/", p.ServeHTTP)
	mux.HandleFunc("GET /s/style.css", serveStyle)
	mux.HandleFunc("GET /s/fonts/{file}", serveFont)
}

func notFound(w http.ResponseWriter) { w.WriteHeader(http.StatusNotFound) }

// serverError is an empty 500 and a log line carrying the error class only.
func serverError(w http.ResponseWriter, err error) {
	slog.Warn("enrolment public request failed", "error_type", errType(err))
	w.WriteHeader(http.StatusInternalServerError)
}

func (p *Public) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		notFound(w)
		return
	}
	path := r.URL.Path
	switch {
	case strings.HasPrefix(path, "/e/"):
		p.enrol(w, r, path[len("/e/"):])
	case strings.HasPrefix(path, "/sub/"):
		p.subscription(w, r, path[len("/sub/"):])
	default:
		notFound(w)
	}
}

func (p *Public) enrol(w http.ResponseWriter, r *http.Request, token string) {
	if token == "" || strings.Contains(token, "/") || isPreview(r.Header.Get("User-Agent")) {
		notFound(w) // a preview must be turned away before redeeming
		return
	}
	d, err := p.store.ConsumeToken(token)
	if err != nil {
		serverError(w, err)
		return
	}
	if d == nil {
		notFound(w)
		return
	}
	secret, err := p.store.SubscriptionSecret(d.ID)
	if err != nil {
		serverError(w, err)
		return
	}
	location, err := DeepLinkFor(d.Client, SubURL(p.cfg, secret), p.cfg.ProfileName)
	if err != nil {
		serverError(w, err)
		return
	}
	if c, _ := ClientByID(d.Client); c.Landing {
		body := strings.NewReplacer("{client}", pyEscape.Replace(c.Label),
			"{href}", pyEscape.Replace(location)).Replace(landingTemplate)
		h := w.Header()
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Cache-Control", "no-store")
		h.Set("Referrer-Policy", "no-referrer")
		w.Write([]byte(body))
		return
	}
	w.Header().Set("Location", location)
	w.WriteHeader(http.StatusFound)
}

// subscription serves /sub/<secret> (the format of the device's app) and /sub/<secret>/<format>
// (any format of the catalog, for the app the person picked on the self-service page).
func (p *Public) subscription(w http.ResponseWriter, r *http.Request, secret string) {
	format := ""
	if i := strings.IndexByte(secret, '/'); i >= 0 {
		secret, format = secret[:i], secret[i+1:]
		if !validFormat(format) {
			notFound(w)
			return
		}
	}
	if secret == "" || strings.Contains(secret, "/") || isPreview(r.Header.Get("User-Agent")) {
		notFound(w)
		return
	}
	d, err := p.store.VerifySecret(secret)
	if err != nil {
		serverError(w, err)
		return
	}
	if d == nil {
		notFound(w)
		return
	}
	cfg := p.cfg
	if p.profileCfg != nil {
		cfg = p.profileCfg(r.Context())
	}
	if format == "" {
		format = formatFor(d.Client, cfg.anyXHTTP())
	}
	body, ctype, err := RenderFormat(cfg, *d, format)
	if err != nil {
		serverError(w, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("Profile-Update-Interval", "12")
	w.Write(body)
	// #436: the download shows that an app is set up. A failed write only loses that note;
	// the profile is served anyway.
	if t, ok := p.store.(profileToucher); ok {
		if err := t.TouchProfile(d.ID, t.Clock()().Unix(), format); err != nil {
			slog.Warn("recording a profile download failed", "error_type", typeName(err))
		}
	}
}
