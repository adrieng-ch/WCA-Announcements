package httpx

import (
	"encoding/json"
	"net/http"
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
	hubs      *hubSet
	sign      *signer
	lookahead int
}

func NewServer(cfg config.Config, st store.Store, w *wca.Client) *Server {
	return &Server{
		cfg: cfg, store: st, wca: w, hubs: newHubSet(), lookahead: 3,
		sign: &signer{key: cfg.SessionSecret},
	}
}

// Shutdown closes every open SSE stream so http.Server.Shutdown doesn't wait
// on them.
func (s *Server) Shutdown() { s.hubs.closeAll() }

func (s *Server) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.ClientIPFromRemoteAddr) // the Go API is private behind the Next proxy, which forwards no XFF
	r.Use(middleware.Recoverer)
	r.Use(requestLog)
	if len(s.cfg.CORSOrigins) > 0 {
		r.Use(cors.Handler(cors.Options{
			AllowedOrigins:   s.cfg.CORSOrigins,
			AllowedMethods:   []string{"GET", "POST", "PATCH", "OPTIONS"},
			AllowedHeaders:   []string{"Content-Type", "Cookie"},
			AllowCredentials: true,
		}))
	}

	// SSE runs forever -- never put it under a request timeout, and it must
	// not inherit CORS/timeout groups below.
	r.Get("/api/competitions/{compID}/events", s.handleEvents)

	// OAuth redirects: no timeout needed, small handlers.
	r.Get("/login", s.handleLogin)
	r.Get("/oauth/callback", s.handleOAuthCallback)
	r.Get("/logout", s.handleLogout)

	// Everything else: a request deadline. setup/reconcile get longer because
	// they download a WCIF and re-seed a whole schedule in one transaction.
	r.Group(func(r chi.Router) {
		r.Use(middleware.Timeout(30 * time.Second))

		r.Get("/api/health", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, map[string]string{"status": "ok"}) })
		r.Get("/api/session", s.handleSession)
		r.Get("/api/competitions", s.handleCompetitions)            // remote WCA search
		r.Get("/api/competitions/local", s.handleLocalCompetitions) // history + active, from our own DB

		r.Route("/api/competitions/{compID}", func(r chi.Router) {
			r.Get("/session", s.handleCompetitionSession)
			r.Get("/state", s.handleState)
			r.Get("/state/{roomID}", s.handleRoomState)
			r.Get("/report", s.handleReport)
			r.Get("/cleanup", s.handleCleanup)
			r.Get("/report.csv", s.handleReportCSV)
			r.Get("/log.csv", s.handleLogCSV)
			r.Get("/wcif.json", s.handleWCIFDownload)
			r.Post("/rooms/{roomID}/{action}", s.requireOperator(s.handleRoomAction))
			r.Patch("/activities/{id}/times", s.requireOperator(s.handleAdjustTimes))
			r.Post("/activities/{id}/resolve", s.requireOperator(s.handleResolveCleanup))
			r.Post("/activities/{id}/unresolve", s.requireOperator(s.handleUnresolveCleanup))
			r.Put("/activities/{id}/note", s.requireOperator(s.handleSetNote))
			r.Patch("/rooms/{roomID}/day-mark", s.requireOperator(s.handleAdjustDayMark))
		})
	})
	r.Group(func(r chi.Router) {
		r.Use(middleware.Timeout(120 * time.Second))
		// setup + reconcile fetch a WCIF and do their own per-competition
		// delegate check (against the competition in the URL).
		r.Post("/api/competitions/{compID}/setup", s.requireSession(s.handleSetup))
		r.Post("/api/competitions/{compID}/reconcile", s.requireSession(s.handleReconcile))
		r.Post("/api/competitions/{compID}/wcif", s.requireSession(s.handlePushWCIF))
	})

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
