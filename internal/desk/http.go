// Package desk serves QueueWeave's local browser console and comparison API.
package desk

import (
	"bytes"
	"embed"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"queueweave/internal/lab"
)

//go:embed static/*
var assets embed.FS

func failure(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func New(streams http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/v1/", streams)
	mux.HandleFunc("POST /api/replay", func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, lab.MaxBytes))
		if err != nil {
			failure(w, http.StatusRequestEntityTooLarge, "invalid body or more than 6 MiB")
			return
		}
		replay := lab.ReplayJSON
		if csvReplay(r) {
			replay = lab.ReplayCSV
		}
		output, err := replay(data)
		if err != nil {
			failure(w, 400, err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write(output)
	})
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"version": lab.Version, "ok": true})
	})
	for route, kind := range map[string]string{"index.html": "text/html", "app.js": "text/javascript", "app.css": "text/css"} {
		b := Asset(route)
		serve := func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", kind+"; charset=utf-8")
			_, _ = w.Write(b)
		}
		mux.HandleFunc("GET /"+route, serve)
		if route == "index.html" {
			mux.HandleFunc("GET /{$}", serve)
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'; object-src 'none'; base-uri 'none'")
		if r.Method == "POST" {
			if origin := r.Header.Get("Origin"); origin != "" && !strings.EqualFold(origin, "http://"+r.Host) {
				failure(w, 403, "use the local page or a local CLI")
				return
			}
			kind, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";")
			if !strings.EqualFold(strings.TrimSpace(kind), "application/json") && !csvReplay(r) {
				failure(w, 415, "expected application/json")
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

func csvReplay(r *http.Request) bool {
	kind, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";")
	return r.URL.Path == "/api/replay" && strings.EqualFold(strings.TrimSpace(kind), "text/csv")
}

// Asset exposes the same dependency-free bundle to the native server and
// the standalone HTML packer. All JS fragments share a private closure.
func Asset(name string) []byte {
	if name == "app.js" {
		var buf bytes.Buffer
		buf.WriteString("(()=>{\n'use strict';\n")
		files, err := assets.ReadDir("static")
		if err != nil {
			panic(err)
		}
		for _, f := range files {
			if strings.HasSuffix(f.Name(), ".js") {
				b, e := assets.ReadFile("static/" + f.Name())
				if e != nil {
					panic(e)
				}
				buf.Write(b)
				buf.WriteString("\n;\n")
			}
		}
		buf.WriteString("})();")
		return buf.Bytes()
	}
	b, err := assets.ReadFile("static/" + name)
	if err != nil {
		panic(err)
	}
	return b
}
