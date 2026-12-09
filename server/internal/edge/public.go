package edge

import (
	"context"
	_ "embed"
	"html/template"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"
)

const (
	// continuePath sets the notice cookie and returns the visitor to the page.
	continuePath = "/_coyote/continue"
	noticeCookie = "coyote_notice"
	// SkipNoticeHeader lets a developer's own tools skip the notice.
	SkipNoticeHeader = "Coyote-Skip-Notice"
)

var (
	//go:embed pages/notice.html
	noticeHTML string
	noticeTmpl = template.Must(template.New("notice").Parse(noticeHTML))

	//go:embed pages/notfound.html
	notFoundHTML string
	notFoundTmpl = template.Must(template.New("notfound").Parse(notFoundHTML))
)

// PublicHandler serves visitors: <name>.<BaseDomain> is proxied through
// that tunnel's yamux session to the app, which forwards it to the local port.
func (e *Edge) PublicHandler() http.Handler {
	return http.HandlerFunc(e.servePublic)
}

func (e *Edge) servePublic(w http.ResponseWriter, r *http.Request) {
	name := e.subdomainFor(r.Host)
	if name == "" {
		http.Error(w, "coyote: unknown host", http.StatusNotFound)
		return
	}
	tun := e.reg.Get(name)
	switch {
	case tun == nil:
		e.serveNotFound(w, r, name)
	case r.URL.Path == continuePath:
		e.serveContinue(w, r)
	case wantsNotice(r):
		e.serveNotice(w, r)
	default:
		e.proxy(tun).ServeHTTP(w, r)
	}
}

// proxy forwards to the app: every request gets its own yamux stream.
func (e *Edge) proxy(tun *Tunnel) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetXForwarded()
			pr.Out.Header.Set("X-Forwarded-Proto", e.cfg.PublicScheme)
			// The scheme and host only satisfy the transport, which dials a
			// yamux stream instead. The app sees the public Host, as before.
			pr.Out.URL.Scheme = "http"
			pr.Out.URL.Host = "coyote-tunnel"
			pr.Out.Host = pr.In.Host
		},
		Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(context.Context, string, string) (net.Conn, error) {
				return tun.Session.Open()
			},
			ResponseHeaderTimeout: 2 * time.Minute,
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			e.log.Info("proxy", "subdomain", tun.Subdomain, "err", err)
			http.Error(w, "coyote: the tunnel didn't answer", http.StatusBadGateway)
		},
	}
}

// subdomainFor returns the tunnel name in host, or "" if host isn't one of ours.
func (e *Edge) subdomainFor(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	name, ok := strings.CutSuffix(host, "."+strings.ToLower(e.cfg.BaseDomain))
	if !ok || name == "" || strings.Contains(name, ".") {
		return ""
	}
	return name
}

// wantsNotice reports whether a visitor should see the notice first: a
// browser opening a page who hasn't continued past it yet. API calls and
// webhooks never see it.
func wantsNotice(r *http.Request) bool {
	if r.Method != http.MethodGet || r.Header.Get(SkipNoticeHeader) != "" {
		return false
	}
	if _, err := r.Cookie(noticeCookie); err == nil {
		return false
	}
	if dest := r.Header.Get("Sec-Fetch-Dest"); dest != "" {
		return dest == "document"
	}
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

func (e *Edge) serveNotice(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	err := noticeTmpl.Execute(w, struct{ Host, ContinueURL string }{
		Host:        r.Host,
		ContinueURL: continuePath + "?next=" + url.QueryEscape(r.URL.RequestURI()),
	})
	if err != nil {
		e.log.Warn("render notice", "err", err)
	}
}

func (e *Edge) serveContinue(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     noticeCookie,
		Value:    "1",
		Path:     "/",
		MaxAge:   int((7 * 24 * time.Hour).Seconds()),
		HttpOnly: true,
		Secure:   e.cfg.PublicScheme == "https",
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, safeNext(r.URL.Query().Get("next")), http.StatusSeeOther)
}

// safeNext keeps the redirect on the same site: a path, never a URL that
// could send the visitor elsewhere.
func safeNext(next string) string {
	if strings.ContainsRune(next, '\\') ||
		strings.ContainsFunc(next, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "/"
	}
	u, err := url.Parse(next)
	if err != nil || u.Scheme != "" || u.Host != "" || u.Opaque != "" ||
		!strings.HasPrefix(u.Path, "/") || strings.HasPrefix(next, "//") {
		return "/"
	}
	return u.RequestURI()
}

// serveNotFound answers for a name with no live tunnel: a page for
// browsers, plain text for everything else.
func (e *Edge) serveNotFound(w http.ResponseWriter, r *http.Request, name string) {
	w.Header().Set("Cache-Control", "no-store") // the tunnel may come back any moment
	if !strings.Contains(r.Header.Get("Accept"), "text/html") {
		http.Error(w, "coyote: no tunnel at "+name, http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	err := notFoundTmpl.Execute(w, struct{ Host, Subdomain string }{Host: r.Host, Subdomain: name})
	if err != nil {
		e.log.Warn("render not found", "err", err)
	}
}
