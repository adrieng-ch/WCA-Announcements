package httpx

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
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

func (s *Server) sess(r *http.Request) (*sessionData, bool) {
	return s.readSession(r)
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
		// true = may run operator controls. Always true in dev/LAN mode.
		"is_operator": !s.wca.Configured(),
	}
	if logged {
		out["user"] = sess.User
		if s.wca.Configured() {
			ok, _ := s.isOperator(ctx, sess)
			out["is_operator"] = ok
		}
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

	// Optimistic-concurrency guard: the client sends the activity id it
	// currently sees as "current" for this stage (0 for none). If it no
	// longer matches, another device already changed the stage.
	var body struct {
		ExpectedCurrentID *int64 `json:"expected_current_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)

	var res any
	switch action {
	case "advance":
		res, err = engine.Advance(ctx, s.store, id, body.ExpectedCurrentID)
	case "finish":
		res, err = engine.Finish(ctx, s.store, id, body.ExpectedCurrentID)
	case "revert":
		res, err = engine.Revert(ctx, s.store, id, body.ExpectedCurrentID)
	case "timer_start":
		res, err = engine.StartTimer(ctx, s.store, id, body.ExpectedCurrentID)
	case "timer_clear":
		res, err = engine.ClearTimer(ctx, s.store, id, body.ExpectedCurrentID)
	case "day_end":
		res, err = engine.MarkDayEnd(ctx, s.store, id)
	case "day_start":
		res, err = engine.MarkDayStart(ctx, s.store, id)
	default:
		writeErr(w, 404, "unknown action")
		return
	}
	if err != nil {
		if errors.Is(err, engine.ErrStaleView) {
			writeErr(w, 409, err.Error())
			return
		}
		if errors.Is(err, engine.ErrNoNextActivity) ||
			errors.Is(err, engine.ErrNoCurrentActivity) ||
			errors.Is(err, engine.ErrNothingToRevert) ||
			errors.Is(err, engine.ErrDayAlreadyEnded) ||
			errors.Is(err, engine.ErrDayNotEnded) {
			writeErr(w, 409, err.Error())
			return
		}
		writeErr(w, 500, err.Error())
		return
	}
	slog.InfoContext(ctx, "stage action", "action", action, "room", id, s.actor(r))
	s.broadcastState(context.Background())
	writeOK(w, res)
}

// actor is an slog attr identifying the caller ("anon" in dev/LAN mode).
func (s *Server) actor(r *http.Request) slog.Attr {
	if sess, ok := s.sess(r); ok && sess.User != nil {
		id := sess.User.WCAID
		if id == "" {
			id = strconv.FormatInt(sess.User.ID, 10)
		}
		return slog.String("actor", id)
	}
	return slog.String("actor", "anon")
}

// ---- GET /api/competitions ----

func (s *Server) handleCompetitions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := strings.TrimSpace(r.URL.Query().Get("q"))

	// Dev/LAN mode (no WCA identity): fall back to the public search.
	if !s.wca.Configured() {
		if q == "" {
			writeJSON(w, 200, map[string]any{"competitions": []any{}})
			return
		}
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
		writeErr(w, 401, "log in with WCA")
		return
	}
	comps, err := s.wca.MyDelegatedCompetitions(ctx, sess.Token, sess.User.ID)
	if err != nil {
		writeJSON(w, 502, map[string]any{"error": err.Error()})
		return
	}
	if q != "" {
		ql := strings.ToLower(q)
		kept := comps[:0]
		for _, c := range comps {
			if strings.Contains(strings.ToLower(c.Name), ql) || strings.Contains(strings.ToLower(c.ID), ql) {
				kept = append(kept, c)
			}
		}
		comps = kept
	}
	writeJSON(w, 200, map[string]any{"competitions": comps})
}

// ---- POST /api/setup ----

var validCompID = regexp.MustCompile(`^[A-Za-z0-9]+$`)

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	// (auth is handled by requireAuth middleware)
	var body struct {
		CompetitionID string `json:"competition_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if !validCompID.MatchString(body.CompetitionID) {
		writeErr(w, 400, "competition_id required")
		return
	}
	ctx := r.Context()

	// Live footgun guard: /api/setup TRUNCATEs everything. Refuse if the
	// current competition is underway (any activity not 'pending') unless
	// ?force=true.
	if r.URL.Query().Get("force") != "true" {
		if acts, err := s.store.AllActivities(ctx); err == nil {
			for _, a := range acts {
				if a.Status != "pending" {
					writeErr(w, 409, "a competition is already in progress — retry with force to replace it")
					return
				}
			}
		}
	}

	data, err := s.wca.FetchPublicWCIF(ctx, body.CompetitionID)
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	ing, err := seed.Parse(data)
	if err != nil {
		writeErr(w, 422, "could not ingest schedule: "+err.Error())
		return
	}

	// Only a (trainee-)delegate of the competition being loaded may load it.
	if s.wca.Configured() {
		sess, _ := s.sess(r)
		if !s.isDelegate(sess, ing.OperatorWCAUserIDs) {
			writeErr(w, 403, "you are not listed as a delegate of "+ing.CompetitionID)
			return
		}
	}

	path, err := seed.Cache(s.cfg.CacheDir, body.CompetitionID, data)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if err := seed.ApplyIngested(ctx, s.store, ing, path); err != nil {
		writeErr(w, 422, "could not ingest schedule: "+err.Error())
		return
	}
	slog.InfoContext(ctx, "competition loaded", "comp", ing.CompetitionID,
		"rooms", len(ing.Rooms), s.actor(r))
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

// ---- PATCH /api/activities/{id}/times ----

func parseOptTime(s *string) (*time.Time, error) {
	if s == nil || *s == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, *s)
	if err != nil {
		return nil, err
	}
	u := t.UTC()
	return &u, nil
}

func (s *Server) handleAdjustTimes(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad activity id")
		return
	}
	var body struct {
		ActualStart *string `json:"actual_start"`
		ActualEnd   *string `json:"actual_end"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, 400, "bad body")
		return
	}
	start, err := parseOptTime(body.ActualStart)
	if err != nil {
		writeErr(w, 400, "actual_start: "+err.Error())
		return
	}
	end, err := parseOptTime(body.ActualEnd)
	if err != nil {
		writeErr(w, 400, "actual_end: "+err.Error())
		return
	}
	res, err := engine.AdjustTimes(r.Context(), s.store, id, start, end)
	if err != nil {
		switch {
		case errors.Is(err, engine.ErrActivityNotFound):
			writeErr(w, 404, err.Error())
		case errors.Is(err, engine.ErrCannotAdjust):
			writeErr(w, 409, err.Error())
		default:
			writeErr(w, 500, err.Error())
		}
		return
	}
	slog.InfoContext(r.Context(), "time adjusted", "activity", id,
		"actual_start", body.ActualStart, "actual_end", body.ActualEnd, s.actor(r))
	s.broadcastState(context.Background())
	writeOK(w, res)
}

// ---- POST /api/reconcile ----

func (s *Server) handleReconcile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	meta, _ := s.store.Meta(ctx)
	compID := meta["competition_id"]
	if compID == "" {
		writeErr(w, 409, "no competition is loaded")
		return
	}
	data, err := s.wca.FetchPublicWCIF(ctx, compID)
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	ing, err := seed.Parse(data)
	if err != nil {
		writeErr(w, 422, "could not parse the updated WCIF: "+err.Error())
		return
	}
	if s.wca.Configured() {
		sess, _ := s.sess(r)
		if !s.isDelegate(sess, ing.OperatorWCAUserIDs) {
			writeErr(w, 403, "you are not listed as a delegate of "+ing.CompetitionID)
			return
		}
	}
	path, err := seed.Cache(s.cfg.CacheDir, compID, data)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	res, err := engine.Reconcile(ctx, s.store, ing, path)
	if err != nil {
		if errors.Is(err, engine.ErrDifferentCompetition) {
			writeErr(w, 409, err.Error())
			return
		}
		writeErr(w, 500, err.Error())
		return
	}
	slog.InfoContext(ctx, "schedule reconciled", "comp", compID,
		"added", res.Added, "updated", res.Updated, "removed", res.Removed,
		"orphaned", res.Orphaned, "new_rooms", res.NewRooms, s.actor(r))
	s.broadcastState(context.Background())
	writeOK(w, res)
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

// ---- PATCH /api/rooms/{roomID}/day-mark ----

// handleAdjustDayMark corrects the timestamp of a room's most recent
// day_end/day_start mark (see engine.AdjustDayMark) -- e.g. Finish
// auto-marked the day ended a few minutes after it actually happened.
func (s *Server) handleAdjustDayMark(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "roomID"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad room id")
		return
	}
	var body struct {
		OccurredAt *string `json:"occurred_at"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, 400, "bad body")
		return
	}
	at, err := parseOptTime(body.OccurredAt)
	if err != nil {
		writeErr(w, 400, "occurred_at: "+err.Error())
		return
	}
	if at == nil {
		writeErr(w, 400, "occurred_at is required")
		return
	}
	res, err := engine.AdjustDayMark(r.Context(), s.store, id, *at)
	if err != nil {
		if errors.Is(err, engine.ErrNoDayMarks) {
			writeErr(w, 409, err.Error())
			return
		}
		writeErr(w, 500, err.Error())
		return
	}
	slog.InfoContext(r.Context(), "day mark adjusted", "room", id, "occurred_at", body.OccurredAt, s.actor(r))
	s.broadcastState(context.Background())
	writeOK(w, res)
}

func (s *Server) fileName(ctx context.Context, kind, ext string) string {
	meta, _ := s.store.Meta(ctx)
	comp := meta["competition_id"]
	if comp == "" {
		comp = "competition"
	}
	return regexp.MustCompile(`[^A-Za-z0-9_-]`).ReplaceAllString(comp, "_") + "-" + kind + "." + ext
}

func (s *Server) csvName(ctx context.Context, kind string) string {
	return s.fileName(ctx, kind, "csv")
}

// ---- GET /api/wcif.json ----

// handleWCIFDownload serves the exact raw WCIF this competition was last
// (re)seeded from -- the same bytes /api/setup or /api/reconcile fetched and
// cached to disk, for comparing what the app ingested against what WCA
// actually published.
func (s *Server) handleWCIFDownload(w http.ResponseWriter, r *http.Request) {
	meta, err := s.store.Meta(r.Context())
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	path := meta["wcif_path"]
	if path == "" {
		writeErr(w, 404, "no competition loaded (or no cached WCIF for it)")
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		writeErr(w, 500, "could not read cached WCIF: "+err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+s.fileName(r.Context(), "wcif", "json")+`"`)
	_, _ = w.Write(data)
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
