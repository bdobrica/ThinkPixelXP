package shadow

import (
	"bytes"
	"embed"
	"html/template"
	"net/http"
)

//go:embed view/comparisons.html view/comparisons.css view/comparisons.js
var comparisonAssets embed.FS

func newComparisonView(traceBase string) (http.Handler, error) {
	page, err := template.ParseFS(comparisonAssets, "view/comparisons.html")
	if err != nil {
		return nil, err
	}
	var html bytes.Buffer
	if err := page.Execute(&html, traceBase); err != nil {
		return nil, err
	}
	assets := map[string][]byte{"/comparisons": html.Bytes()}
	contentTypes := map[string]string{
		"/comparisons": "text/html; charset=utf-8", "/comparisons.css": "text/css; charset=utf-8",
		"/comparisons.js": "text/javascript; charset=utf-8",
	}
	for _, asset := range []string{"comparisons.css", "comparisons.js"} {
		assets["/"+asset], err = comparisonAssets.ReadFile("view/" + asset)
		if err != nil {
			return nil, err
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := assets[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", contentTypes[r.URL.Path])
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(body)
	}), nil
}
