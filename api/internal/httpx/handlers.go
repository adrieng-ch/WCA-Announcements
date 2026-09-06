package httpx

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"wcaannounce/internal/engine"
	"wcaannounce/internal/seed"
)

func token(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (s *Server) sess(r *http.Request) (session, bool) {
	c, err := r.Cookie("sid")
	if err != nil {
		return session{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.sessions[c.Value]
	return v, ok
}

// ---- GET /api/session ----

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	meta, _ := s.store.Meta(ctx)
	rooms, _ := s.store.ListRooms(ctx)

	var comp any
	if len(rooms) > 0 {
		comp = map[string]any{
			"id":       meta["competition_id"],
			"timezone": meta["timezone"],
			"rooms":    len(rooms),
		}
	}
	sess, logged := s.sess(r)
	out := map[string]any{
		"wca_configured": s.wca.Configured(),
		"wca_origin":     s.cfg.WCAOrigin,
		"logged_in":      logged,
		"user":           nil,
		"competition":    comp,
	}
	if logged {
		out["user"] = sess.User
	}
	writeJSON(w, 200, out)
}

// ---- GET /api/state ----

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	st, err := engine.FullStateOf(r.Context(), s.store, s.lookahead)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, st)
}

func (s *Server) handleRoomState(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "roomID"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad room id")
		return
	}
	ctx := r.Context()
	view, err := engine.RoomViewOf(ctx, s.store, id, s.lookahead)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if view == nil {
		writeErr(w, 404, "no such room")
		return
	}
	meta, _ := s.store.Meta(ctx)
	writeJSON(w, 200, map[string]any{
		"competition_id":  meta["competition_id"],
		"timezone":        meta["timezone"],
		"schedule_errors": scheduleErrors(meta),
		"room":            view,
	})
}

// scheduleErrors decodes meta["schedule_errors"] and always returns a non-nil
// slice, so the JSON field is [] rather than null when there are none.
func scheduleErrors(meta map[string]string) []any {
	out := []any{}
	if raw := meta["schedule_errors"]; raw != "" && raw != "null" {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	if out == nil {
		out = []any{}
	}
	return out
}

// ---- POST /api/rooms/{id}/{advance|finish|revert} ----

func (s *Server) handleRoomAction(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "roomID"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad room id")
		return
	}
	action := chi.URLParam(r, "action")
	ctx := r.Context()

	var res any
	switch action {
	case "advance":
		res, err = engine.Advance(ctx, s.store, id)
	case "finish":
		res, err = engine.Finish(ctx, s.store, id)
	case "revert":
		res, err = engine.Revert(ctx, s.store, id)
	default:
		writeErr(w, 404, "unknown action")
		return
	}
	if err != nil {
		if errors.Is(err, engine.ErrNoNextActivity) ||
			errors.Is(err, engine.ErrNoCurrentActivity) ||
			errors.Is(err, engine.ErrNothingToRevert) {
			writeErr(w, 409, err.Error())
			return
		}
		writeErr(w, 500, err.Error())
		return
	}
	s.broadcastState(context.Background())
	writeOK(w, res)
}

// ---- GET /api/competitions ----

func (s *Server) handleCompetitions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if q := r.URL.Query().Get("q"); q != "" {
		comps, err := s.wca.SearchCompetitions(ctx, q)
		if err != nil {
			writeJSON(w, 502, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"competitions": comps})
		return
	}
	sess, ok := s.sess(r)
	if !ok {
		writeErr(w, 401, "not logged in")
		return
	}
	comps, err := s.wca.ManagedCompetitions(ctx, sess.Token)
	if err != nil {
		writeJSON(w, 502, map[string]any{"error": err.Error(), "fallback": "search"})
		return
	}
	writeJSON(w, 200, map[string]any{"competitions": comps})
}

// ---- POST /api/setup ----

var validCompID = regexp.MustCompile(`^[A-Za-z0-9]+$`)

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	if s.wca.Configured() {
		if _, ok := s.sess(r); !ok {
			writeErr(w, 401, "log in with WCA first")
			return
		}
	}
	var body struct {
		CompetitionID string `json:"competition_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if !validCompID.MatchString(body.CompetitionID) {
		writeErr(w, 400, "competition_id required")
		return
	}
	ctx := r.Context()
	data, err := s.wca.FetchPublicWCIF(ctx, body.CompetitionID)
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	path, err := seed.Cache(s.cfg.CacheDir, body.CompetitionID, data)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	ing, err := seed.Apply(ctx, s.store, data, path)
	if err != nil {
		writeErr(w, 422, "could not ingest schedule: "+err.Error())
		return
	}
	s.broadcastState(context.Background())

	meta, _ := s.store.Meta(ctx)
	rooms := make([]string, 0, len(ing.Rooms))
	for _, rm := range ing.Rooms {
		rooms = append(rooms, rm.RoomName)
	}
	writeJSON(w, 200, map[string]any{
		"ok":              true,
		"competition_id":  ing.CompetitionID,
		"timezone":        ing.Timezone,
		"rooms":           rooms,
		"schedule_errors": scheduleErrors(meta),
	})
}

// ---- GET /api/report[.csv] , /api/log.csv ----

func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	rep, err := engine.ScheduleReport(r.Context(), s.store, time.Time{})
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, rep)
}

func (s *Server) csvName(ctx context.Context, kind string) string {
	meta, _ := s.store.Meta(ctx)
	comp := meta["competition_id"]
	if comp == "" {
		comp = "competition"
	}
	return regexp.MustCompile(`[^A-Za-z0-9_-]`).ReplaceAllString(comp, "_") + "-" + kind + ".csv"
}

func (s *Server) handleReportCSV(w http.ResponseWriter, r *http.Request) {
	body, err := engine.ReportCSV(r.Context(), s.store, time.Time{})
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+s.csvName(r.Context(), "schedule-actuals")+`"`)
	_, _ = w.Write([]byte(body))
}

func (s *Server) handleLogCSV(w http.ResponseWriter, r *http.Request) {
	body, err := engine.LogCSV(r.Context(), s.store)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+s.csvName(r.Context(), "operator-log")+`"`)
	_, _ = w.Write([]byte(body))
}
