package shadow

import (
	"bytes"
	"embed"
	"html/template"
	"net/http"
)

//go:embed view/comparisons.html view/comparisons.js view/breakers.html view/breakers.js view/operator.css
var operatorAssets embed.FS

func newOperatorView(name string, data any) (http.Handler, error) {
	page, err := template.ParseFS(operatorAssets, "view/"+name+".html")
	if err != nil {
		return nil, err
	}
	var html bytes.Buffer
	if err := page.Execute(&html, data); err != nil {
		return nil, err
	}
	css, err := operatorAssets.ReadFile("view/operator.css")
	if err != nil {
		return nil, err
	}
	script, err := operatorAssets.ReadFile("view/" + name + ".js")
	if err != nil {
		return nil, err
	}
	path := "/" + name
	assets := map[string][]byte{path: html.Bytes(), path + ".css": css, path + ".js": script}
	contentTypes := map[string]string{
		path: "text/html; charset=utf-8", path + ".css": "text/css; charset=utf-8",
		path + ".js": "text/javascript; charset=utf-8",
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
