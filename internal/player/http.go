package player

import (
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
)

//go:embed player.html
var page []byte

// Handler returns a per-process capability URL and handler for one recording.
// The CLI binds this handler to loopback. No recording path is accepted over HTTP.
func (p *Player) Handler() (http.Handler, string, error) {
	var random [24]byte
	if _, err := rand.Read(random[:]); err != nil {
		return nil, "", err
	}
	token := hex.EncodeToString(random[:])
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	})
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(p.State())
	})
	mux.HandleFunc("GET /api/frame", func(w http.ResponseWriter, r *http.Request) {
		data := p.Image()
		if data == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Write(data)
	})
	mux.HandleFunc("POST /api/control", func(w http.ResponseWriter, r *http.Request) {
		var command struct {
			Action string  `json:"action"`
			Value  float64 `json:"value"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&command); err != nil {
			http.Error(w, "invalid command", http.StatusBadRequest)
			return
		}
		var err error
		switch command.Action {
		case "pause":
			p.Pause()
		case "play":
			p.Resume()
		case "seek":
			err = p.Seek(command.Value)
		case "speed":
			err = p.SetSpeed(command.Value)
		default:
			err = fmt.Errorf("unknown action")
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src 'self' blob:; connect-src 'self'; frame-ancestors 'none'")
		supplied := r.URL.Query().Get("token")
		if subtle.ConstantTimeCompare([]byte(supplied), []byte(token)) != 1 {
			http.Error(w, "invalid playback token", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	}), token, nil
}
