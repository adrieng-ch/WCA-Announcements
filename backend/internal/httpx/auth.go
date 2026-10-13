package httpx

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"
)

// The OAuth flow lives entirely in the Go API; the Next proxy relays cookies
// and the redirect. The registered WCA redirect URI must point at the WEB
// app's /oauth/callback (WCA_REDIRECT_URI).

func (s *Server) setCookie(w http.ResponseWriter, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: value, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, MaxAge: maxAge,
	})
}

// setupURL is the web app's home page, where the browser lands after login
// to pick or load a competition.
func (s *Server) setupURL(query string) string {
	u := s.cfg.WebURL + "/"
	if query != "" {
		u += "?" + query
	}
	return u
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.wca.Configured() {
		http.Redirect(w, r, s.setupURL("err=not_configured"), http.StatusFound)
		return
	}
	state := s.issueState(w)
	http.Redirect(w, r, s.wca.AuthorizeURL(s.cfg.WCARedirectURI, state), http.StatusFound)
}

func (s *Server) handleOAuthCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		http.Redirect(w, r, s.setupURL("err="+url.QueryEscape(e)), http.StatusFound)
		return
	}
	code := q.Get("code")
	if code == "" || !s.checkState(r, q.Get("state")) {
		http.Redirect(w, r, s.setupURL("err=bad_state"), http.StatusFound)
		return
	}
	s.setCookie(w, stateCookie, "", -1)

	tok, err := s.wca.ExchangeCode(r.Context(), code, s.cfg.WCARedirectURI)
	if err != nil {
		slog.WarnContext(r.Context(), "oauth token exchange failed", "err", err)
		http.Redirect(w, r, s.setupURL("err="+url.QueryEscape(err.Error())), http.StatusFound)
		return
	}
	user, err := s.wca.Me(r.Context(), tok.AccessToken)
	if err != nil {
		slog.WarnContext(r.Context(), "oauth /me failed", "err", err)
		http.Redirect(w, r, s.setupURL("err="+url.QueryEscape(err.Error())), http.StatusFound)
		return
	}

	s.writeSession(w, tok.AccessToken, tok.ExpiresIn, user)
	slog.InfoContext(r.Context(), "wca login", "user", user.Name, "wca_id", user.WCAID, "scope", tok.Scope, "expires_in", tok.ExpiresIn)
	http.Redirect(w, r, s.setupURL(""), http.StatusFound)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.clearSession(w)
	http.Redirect(w, r, s.setupURL(""), http.StatusFound)
}

// requireOperator gates mutating endpoints. In dev/LAN mode (no OAuth app)
// it's a no-op. Otherwise the caller must have a session AND be a
// delegate/organizer of the competition named in the URL (or in
// ALLOWED_WCA_IDS).
func (s *Server) requireOperator(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.wca.Configured() {
			next(w, r)
			return
		}
		sess, ok := s.readSession(r)
		if !ok {
			writeErr(w, 401, "log in with WCA to make changes")
			return
		}
		compID := chi.URLParam(r, "compID")
		if allowed, why := s.isOperator(r.Context(), sess, compID); !allowed {
			writeErr(w, 403, why)
			return
		}
		next(w, r)
	}
}

// requireSession only checks that the caller is logged in (used where the
// per-competition delegate check happens inside the handler).
func (s *Server) requireSession(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.wca.Configured() {
			if _, ok := s.readSession(r); !ok {
				writeErr(w, 401, "log in with WCA to make changes")
				return
			}
		}
		next(w, r)
	}
}

func (s *Server) allowlisted(sess *sessionData) bool {
	if sess == nil || sess.User == nil {
		return false
	}
	return s.cfg.AllowedUserIDs[sess.User.ID] ||
		(sess.User.WCAID != "" && s.cfg.AllowedWCAIDs[strings.ToUpper(sess.User.WCAID)])
}

// isDelegate reports whether the session's user id is in delegateIDs. An
// empty list means "the WCIF carried no delegate roles" -- treated as
// permissive so a role-less export doesn't lock everyone out (use
// ALLOWED_WCA_IDS to restrict).
func (s *Server) isDelegate(sess *sessionData, delegateIDs []int64) bool {
	if s.allowlisted(sess) {
		return true
	}
	if sess == nil || sess.User == nil {
		return false
	}
	if len(delegateIDs) == 0 {
		return true
	}
	for _, id := range delegateIDs {
		if id == sess.User.ID {
			return true
		}
	}
	return false
}

// isOperator reports whether the session may run operator controls for the
// given competition.
func (s *Server) isOperator(ctx context.Context, sess *sessionData, compID string) (bool, string) {
	if sess == nil || sess.User == nil {
		return false, "not logged in"
	}
	if s.isDelegate(sess, s.authorizedIDs(ctx, compID)) {
		return true, ""
	}
	return false, "only this competition's delegates can do that"
}

func (s *Server) authorizedIDs(ctx context.Context, compID string) []int64 {
	comp, err := s.store.GetCompetition(ctx, compID)
	if err != nil || comp == nil || comp.AuthorizedIDsRaw == "" || comp.AuthorizedIDsRaw == "null" {
		return nil
	}
	var ids []int64
	_ = json.Unmarshal([]byte(comp.AuthorizedIDsRaw), &ids)
	return ids
}
