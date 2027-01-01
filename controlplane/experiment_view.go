package controlplane

import (
	"embed"
	"html/template"
	"net/http"
)

//go:embed view/experiments.html view/experiments.css view/experiments.js
var experimentAssets embed.FS

var experimentPage = template.Must(template.ParseFS(experimentAssets, "view/experiments.html"))

func serveExperimentView(w http.ResponseWriter, r *http.Request, traceUIURL string) bool {
	var name, contentType string
	switch r.URL.Path {
	case "/experiments":
		name, contentType = "experiments.html", "text/html; charset=utf-8"
	case "/experiments.css":
		name, contentType = "experiments.css", "text/css; charset=utf-8"
	case "/experiments.js":
		name, contentType = "experiments.js", "text/javascript; charset=utf-8"
	default:
		return false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return true
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method == http.MethodGet {
		if name == "experiments.html" {
			_ = experimentPage.Execute(w, traceUIURL)
		} else {
			// Asset names above are fixed and included in experimentAssets.
			body, _ := experimentAssets.ReadFile("view/" + name)
			_, _ = w.Write(body)
		}
	}
	return true
}
