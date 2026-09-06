package httpx

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"

	"wcaannounce/internal/config"
	"wcaannounce/internal/store"
	"wcaannounce/internal/wca"
)

type Server struct {
	cfg       config.Config
	store     store.Store
	wca       *wca.Client
	hub       *hub
	lookahead int

	mu       sync.Mutex
	sessions map[string]session   // sid -> session
	states   map[string]time.Time // oauth state -> created
}

type session struct {
	Token   string
	User    *wca.User
	Created time.Time
}

func NewServer(cfg config.Config, st store.Store, w *wca.Client) *Server {
	return &Server{
		cfg: cfg, store: st, wca: w, hub: newHub(), lookahead: 3,
		sessions: map[string]session{}, states: map[string]time.Time{},
	}
}

func (s *Server) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)
	r.Use(middleware.Timeout(30 * time.Second))
	if len(s.cfg.CORSOrigins) > 0 {
		r.Use(cors.Handler(cors.Options{
			AllowedOrigins:   s.cfg.CORSOrigins,
			AllowedMethods:   []string{"GET", "POST", "OPTIONS"},
			AllowedHeaders:   []string{"Content-Type", "Cookie"},
			AllowCredentials: true,
		}))
	}

	r.Get("/api/health", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, map[string]string{"status": "ok"}) })

	r.Get("/api/session", s.handleSession)
	r.Get("/api/state", s.handleState)
	r.Get("/api/state/{roomID}", s.handleRoomState)
	r.Get("/api/events", s.handleEvents)
	r.Get("/api/competitions", s.handleCompetitions)
	r.Post("/api/setup", s.handleSetup)
	r.Get("/api/report", s.handleReport)
	r.Get("/api/report.csv", s.handleReportCSV)
	r.Get("/api/log.csv", s.handleLogCSV)
	r.Post("/api/rooms/{roomID}/{action}", s.handleRoomAction)

	r.Get("/login", s.handleLogin)
	r.Get("/oauth/callback", s.handleOAuthCallback)
	r.Get("/logout", s.handleLogout)

	return r
}

// ---- helpers ----

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"ok": false, "error": msg})
}

func writeOK(w http.ResponseWriter, v any) {
	// wrap result objects with ok:true, matching the old API
	b, _ := json.Marshal(v)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	if m == nil {
		m = map[string]any{}
	}
	m["ok"] = true
	writeJSON(w, 200, m)
}
