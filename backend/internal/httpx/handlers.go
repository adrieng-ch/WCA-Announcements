package httpx

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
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
	"wcaannounce/internal/store"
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

// handleSession reports only login identity -- there is no single "the"
// competition anymore, see GET /api/competitions/{compID}/session for the
// per-competition operator check.
func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	sess, logged := s.sess(r)
	out := map[string]any{
		"wca_configured": s.wca.Configured(),
		"wca_origin":     s.cfg.WCAOrigin,
		"logged_in":      logged,
		"user":           nil,
	}
	if logged {
		out["user"] = sess.User
	}
	writeJSON(w, 200, out)
}

// ---- GET /api/competitions/{compID}/session ----

// handleCompetitionSession merges login identity with whether the caller may
// run operator controls for THIS competition.
func (s *Server) handleCompetitionSession(w http.ResponseWriter, r *http.Request) {
	compID := chi.URLParam(r, "compID")
	sess, logged := s.sess(r)
	out := map[string]any{
		"wca_configured": s.wca.Configured(),
		"wca_origin":     s.cfg.WCAOrigin,
		"logged_in":      logged,
		"user":           nil,
		// true = may run operator controls. Always true in dev/LAN mode.
		"is_operator": !s.wca.Configured(),
	}
	if logged {
		out["user"] = sess.User
		if s.wca.Configured() {
			ok, _ := s.isOperator(r.Context(), sess, compID)
			out["is_operator"] = ok
		}
	}
	writeJSON(w, 200, out)
}

// ---- GET /api/competitions/{compID}/state ----

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	compID := chi.URLParam(r, "compID")
	st, err := engine.FullStateOf(r.Context(), s.store, compID, s.lookahead)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, st)
}

func (s *Server) handleRoomState(w http.ResponseWriter, r *http.Request) {
	compID := chi.URLParam(r, "compID")
	id, err := strconv.ParseInt(chi.URLParam(r, "roomID"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad room id")
		return
	}
	ctx := r.Context()
	view, err := engine.RoomViewOf(ctx, s.store, compID, id, s.lookahead)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if view == nil {
		writeErr(w, 404, "no such room")
		return
	}
	comp, _ := s.store.GetCompetition(ctx, compID)
	writeJSON(w, 200, map[string]any{
		"competition_id":  compID,
		"timezone":        compTimezone(comp),
		"schedule_errors": scheduleErrors(comp),
		"room":            view,
	})
}

func compTimezone(comp *store.Competition) string {
	if comp == nil {
		return ""
	}
	return comp.Timezone
}

// scheduleErrors decodes a competition's schedule_errors and always returns a
// non-nil slice, so the JSON field is [] rather than null when there are none.
func scheduleErrors(comp *store.Competition) []any {
	out := []any{}
	if comp != nil && comp.ScheduleErrorsRaw != "" && comp.ScheduleErrorsRaw != "null" {
		_ = json.Unmarshal([]byte(comp.ScheduleErrorsRaw), &out)
	}
	if out == nil {
		out = []any{}
	}
	return out
}

// ---- POST /api/competitions/{compID}/rooms/{id}/{advance|finish|revert|...} ----

func (s *Server) handleRoomAction(w http.ResponseWriter, r *http.Request) {
	compID := chi.URLParam(r, "compID")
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
		res, err = engine.Advance(ctx, s.store, compID, id, body.ExpectedCurrentID)
	case "finish":
		res, err = engine.Finish(ctx, s.store, compID, id, body.ExpectedCurrentID)
	case "revert":
		res, err = engine.Revert(ctx, s.store, compID, id, body.ExpectedCurrentID)
	case "timer_start":
		res, err = engine.StartTimer(ctx, s.store, compID, id, body.ExpectedCurrentID)
	case "timer_clear":
		res, err = engine.ClearTimer(ctx, s.store, compID, id, body.ExpectedCurrentID)
	case "timer_resume":
		res, err = engine.ResumeTimer(ctx, s.store, compID, id, body.ExpectedCurrentID)
	case "day_end":
		res, err = engine.MarkDayEnd(ctx, s.store, compID, id)
	case "day_start":
		res, err = engine.MarkDayStart(ctx, s.store, compID, id)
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
			errors.Is(err, engine.ErrNoTimerToResume) ||
			errors.Is(err, engine.ErrDayAlreadyEnded) ||
			errors.Is(err, engine.ErrDayNotEnded) {
			writeErr(w, 409, err.Error())
			return
		}
		writeErr(w, 500, err.Error())
		return
	}
	slog.InfoContext(ctx, "stage action", "action", action, "competition", compID, "room", id, s.actor(r))
	s.broadcastState(context.Background(), compID)
	writeOK(w, res)
}

// actor is an slog attr identifying the caller ("anon" in dev/LAN mode).
func (s *Server) actor(r *http.Request) slog.Attr {
	return slog.String("actor", s.actorID(r))
}

// actorID: the signed-in user's WCA id (or numeric user id), "anon" in
// dev/LAN mode.
func (s *Server) actorID(r *http.Request) string {
	if sess, ok := s.sess(r); ok && sess.User != nil {
		if sess.User.WCAID != "" {
			return sess.User.WCAID
		}
		return strconv.FormatInt(sess.User.ID, 10)
	}
	return "anon"
}

// ---- GET /api/competitions (remote WCA search) ----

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

// ---- GET /api/competitions/local ----

// handleLocalCompetitions lists every competition ever loaded into this
// instance -- history and currently-active alike. Public, like every other
// read.
func (s *Server) handleLocalCompetitions(w http.ResponseWriter, r *http.Request) {
	rows, err := s.store.ListCompetitions(r.Context())
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, c := range rows {
		out = append(out, map[string]any{
			"id": c.ID, "name": c.Name, "timezone": c.Timezone,
			"room_count": c.RoomCount, "active": c.Active(),
			"created_at": c.CreatedAt.UTC().Format(time.RFC3339),
			"updated_at": c.UpdatedAt.UTC().Format(time.RFC3339),
		})
	}
	writeJSON(w, 200, map[string]any{"competitions": out})
}

// ---- POST /api/competitions/{compID}/setup ----

var validCompID = regexp.MustCompile(`^[A-Za-z0-9]+$`)

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	// (auth is handled by requireSession middleware; the delegate check below
	// is against the competition being loaded)
	compID := chi.URLParam(r, "compID")
	if !validCompID.MatchString(compID) {
		writeErr(w, 400, "bad competition id")
		return
	}
	ctx := r.Context()

	// Live footgun guard: this REPLACES this one competition's data.
	// Refuse if it's already underway (any activity not 'pending') unless
	// ?force=true. Never touches any other competition.
	if r.URL.Query().Get("force") != "true" {
		if acts, err := s.store.AllActivities(ctx, compID); err == nil {
			for _, a := range acts {
				if a.Status != "pending" {
					writeErr(w, 409, "this competition is already in progress: retry with force to replace it")
					return
				}
			}
		}
	}

	data, err := s.wca.FetchPublicWCIF(ctx, compID)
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

	path, err := seed.Cache(s.cfg.CacheDir, compID, data)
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
	s.broadcastState(context.Background(), compID)

	comp, _ := s.store.GetCompetition(ctx, compID)
	rooms := make([]string, 0, len(ing.Rooms))
	for _, rm := range ing.Rooms {
		rooms = append(rooms, rm.RoomName)
	}
	writeJSON(w, 200, map[string]any{
		"ok":              true,
		"competition_id":  ing.CompetitionID,
		"timezone":        ing.Timezone,
		"rooms":           rooms,
		"schedule_errors": scheduleErrors(comp),
	})
}

// ---- PATCH /api/competitions/{compID}/activities/{id}/times ----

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
	compID := chi.URLParam(r, "compID")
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
	res, err := engine.AdjustTimes(r.Context(), s.store, compID, id, start, end)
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
	slog.InfoContext(r.Context(), "time adjusted", "competition", compID, "activity", id,
		"actual_start", body.ActualStart, "actual_end", body.ActualEnd, s.actor(r))
	s.broadcastState(context.Background(), compID)
	writeOK(w, res)
}

// ---- POST /api/competitions/{compID}/reconcile ----

func (s *Server) handleReconcile(w http.ResponseWriter, r *http.Request) {
	compID := chi.URLParam(r, "compID")
	ctx := r.Context()
	comp, _ := s.store.GetCompetition(ctx, compID)
	if comp == nil {
		writeErr(w, 409, "no competition is loaded with this id: use setup first")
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
	res, err := engine.Reconcile(ctx, s.store, compID, ing, path)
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
	s.broadcastState(context.Background(), compID)
	writeOK(w, res)
}

// ---- GET /api/competitions/{compID}/report[.csv] , /log.csv ----

func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	compID := chi.URLParam(r, "compID")
	rep, err := engine.ScheduleReport(r.Context(), s.store, compID, time.Time{})
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, rep)
}

// ---- GET /api/competitions/{compID}/cleanup ----

// handleCleanup lists post-competition time corrections (engine.CleanupSuggestions).
// Read-only like the report; applying one goes through PATCH .../times.
func (s *Server) handleCleanup(w http.ResponseWriter, r *http.Request) {
	compID := chi.URLParam(r, "compID")
	c, err := engine.CleanupSuggestions(r.Context(), s.store, compID)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, c)
}

// ---- PUT /api/competitions/{compID}/activities/{id}/note ----

// handleSetNote writes the free-text note on a schedule line ({note}; ""
// deletes it), e.g. why it ran late. Shown in the report and its CSV.
func (s *Server) handleSetNote(w http.ResponseWriter, r *http.Request) {
	compID := chi.URLParam(r, "compID")
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad activity id")
		return
	}
	var body struct {
		Note string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, 400, "bad body")
		return
	}
	if err := engine.SetNote(r.Context(), s.store, compID, id, body.Note, s.actorID(r)); err != nil {
		switch {
		case errors.Is(err, engine.ErrActivityNotFound):
			writeErr(w, 404, err.Error())
		case errors.Is(err, engine.ErrNoteTooLong):
			writeErr(w, 400, err.Error())
		default:
			writeErr(w, 500, err.Error())
		}
		return
	}
	slog.InfoContext(r.Context(), "note set", "competition", compID, "activity", id, s.actor(r))
	s.broadcastState(context.Background(), compID) // other consoles see it live
	writeOK(w, map[string]any{"activity_id": id})
}

// ---- POST /api/competitions/{compID}/activities/{id}/resolve ----

// handleResolveCleanup marks a flagged activity as checked: it keeps its
// recorded times and the cleanup stops listing it (engine.ResolveCleanup).
func (s *Server) handleResolveCleanup(w http.ResponseWriter, r *http.Request) {
	s.cleanupAction(w, r, "resolved", engine.ResolveCleanup)
}

// handleUnresolveCleanup reopens a resolved item (engine.UnresolveCleanup).
func (s *Server) handleUnresolveCleanup(w http.ResponseWriter, r *http.Request) {
	s.cleanupAction(w, r, "unresolved", engine.UnresolveCleanup)
}

func (s *Server) cleanupAction(w http.ResponseWriter, r *http.Request, what string,
	fn func(context.Context, store.Store, string, int64) error,
) {
	compID := chi.URLParam(r, "compID")
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad activity id")
		return
	}
	if err := fn(r.Context(), s.store, compID, id); err != nil {
		if errors.Is(err, engine.ErrActivityNotFound) {
			writeErr(w, 404, err.Error())
		} else {
			writeErr(w, 500, err.Error())
		}
		return
	}
	slog.InfoContext(r.Context(), "cleanup "+what, "competition", compID, "activity", id, s.actor(r))
	writeOK(w, map[string]int64{"activity_id": id})
}

// ---- PATCH /api/competitions/{compID}/rooms/{roomID}/day-mark ----

// handleAdjustDayMark corrects the timestamp of a room's most recent
// day_end/day_start mark (see engine.AdjustDayMark) -- e.g. Finish
// auto-marked the day ended a few minutes after it actually happened.
func (s *Server) handleAdjustDayMark(w http.ResponseWriter, r *http.Request) {
	compID := chi.URLParam(r, "compID")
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
	res, err := engine.AdjustDayMark(r.Context(), s.store, compID, id, *at)
	if err != nil {
		if errors.Is(err, engine.ErrNoDayMarks) {
			writeErr(w, 409, err.Error())
			return
		}
		writeErr(w, 500, err.Error())
		return
	}
	slog.InfoContext(r.Context(), "day mark adjusted", "competition", compID, "room", id, "occurred_at", body.OccurredAt, s.actor(r))
	s.broadcastState(context.Background(), compID)
	writeOK(w, res)
}

func (s *Server) fileName(compID, kind, ext string) string {
	comp := compID
	if comp == "" {
		comp = "competition"
	}
	return regexp.MustCompile(`[^A-Za-z0-9_-]`).ReplaceAllString(comp, "_") + "-" + kind + "." + ext
}

func (s *Server) csvName(compID, kind string) string {
	return s.fileName(compID, kind, "csv")
}

// ---- GET /api/competitions/{compID}/wcif.json ----

// handleWCIFDownload serves the exact raw WCIF this competition was last
// (re)seeded from -- the same bytes setup or reconcile fetched and cached to
// disk, for comparing what the app ingested against what WCA actually
// published.
func (s *Server) handleWCIFDownload(w http.ResponseWriter, r *http.Request) {
	compID := chi.URLParam(r, "compID")
	comp, err := s.store.GetCompetition(r.Context(), compID)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if comp == nil {
		writeErr(w, 404, "no competition loaded")
		return
	}
	data, err := os.ReadFile(comp.WCIFPath)
	if err != nil {
		// Cache file lost (e.g. the cache volume didn't survive a container
		// recreate while Postgres did): serve the live public WCIF instead and
		// re-cache it. It may differ from what was ingested if the schedule
		// was edited since.
		slog.WarnContext(r.Context(), "cached WCIF unavailable, re-fetching", "competition", compID, "err", err)
		data, err = s.wca.FetchPublicWCIF(r.Context(), compID)
		if err != nil {
			writeErr(w, 502, err.Error())
			return
		}
		if _, err := seed.Cache(s.cfg.CacheDir, compID, data); err != nil {
			slog.WarnContext(r.Context(), "could not re-cache WCIF", "competition", compID, "err", err)
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+s.fileName(compID, "wcif", "json")+`"`)
	_, _ = w.Write(data)
}

func (s *Server) handleReportCSV(w http.ResponseWriter, r *http.Request) {
	compID := chi.URLParam(r, "compID")
	body, err := engine.ReportCSV(r.Context(), s.store, compID, time.Time{})
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+s.csvName(compID, "schedule-actuals")+`"`)
	_, _ = w.Write([]byte(body))
}

func (s *Server) handleLogCSV(w http.ResponseWriter, r *http.Request) {
	compID := chi.URLParam(r, "compID")
	body, err := engine.LogCSV(r.Context(), s.store, compID)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+s.csvName(compID, "operator-log")+`"`)
	_, _ = w.Write([]byte(body))
}

// ---- POST /api/competitions/{compID}/wcif ----

// handlePushWCIF uploads the request body (a WCIF) to WCA as the signed-in
// user. WCA does the authorization; it does not touch our own DB, so a
// loaded competition picks the change up via "Sync schedule" (reconcile).
func (s *Server) handlePushWCIF(w http.ResponseWriter, r *http.Request) {
	compID := chi.URLParam(r, "compID")
	sess, ok := s.sess(r)
	if !ok {
		writeErr(w, 401, "log in with WCA to push a WCIF")
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	var head struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		writeErr(w, 422, "not valid JSON: "+err.Error())
		return
	}
	if head.ID != compID {
		writeErr(w, 409, "this WCIF is for "+head.ID+", not "+compID)
		return
	}
	if err := s.wca.PushWCIF(r.Context(), sess.Token, compID, data); err != nil {
		slog.WarnContext(r.Context(), "wcif push failed", "comp", compID, "err", err, s.actor(r))
		writeErr(w, 502, err.Error())
		return
	}
	slog.InfoContext(r.Context(), "wcif pushed to wca", "comp", compID, "bytes", len(data), s.actor(r))
	writeOK(w, map[string]any{})
}
