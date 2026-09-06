package httpx

import (
	"net/http"
	"net/url"
	"time"
)

// The OAuth flow lives entirely in the Go API; the Next proxy just relays
// cookies and the redirect. The registered WCA redirect URI must point at
// this service's PUBLIC_URL/oauth/callback (or WCA_REDIRECT_URI).

func (s *Server) setCookie(w http.ResponseWriter, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: value, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, MaxAge: maxAge,
	})
}

// setupURL is the web app's /setup, where the browser lands after login.
func (s *Server) setupURL(query string) string {
	u := s.cfg.WebURL + "/setup"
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
	state := token(16)
	s.mu.Lock()
	s.states[state] = time.Now()
	for st, t := range s.states {
		if time.Since(t) > 10*time.Minute {
			delete(s.states, st)
		}
	}
	s.mu.Unlock()
	http.Redirect(w, r, s.wca.AuthorizeURL(s.cfg.WCARedirectURI, state), http.StatusFound)
}

func (s *Server) handleOAuthCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		http.Redirect(w, r, s.setupURL("err="+url.QueryEscape(e)), http.StatusFound)
		return
	}
	code, state := q.Get("code"), q.Get("state")

	s.mu.Lock()
	_, stateOK := s.states[state]
	delete(s.states, state)
	s.mu.Unlock()
	if code == "" || !stateOK {
		http.Redirect(w, r, s.setupURL("err=bad_state"), http.StatusFound)
		return
	}

	tok, err := s.wca.ExchangeCode(r.Context(), code, s.cfg.WCARedirectURI)
	if err != nil {
		http.Redirect(w, r, s.setupURL("err="+url.QueryEscape(err.Error())), http.StatusFound)
		return
	}
	user, err := s.wca.Me(r.Context(), tok.AccessToken)
	if err != nil {
		http.Redirect(w, r, s.setupURL("err="+url.QueryEscape(err.Error())), http.StatusFound)
		return
	}

	sid := token(24)
	s.mu.Lock()
	s.sessions[sid] = session{Token: tok.AccessToken, User: user, Created: time.Now()}
	s.mu.Unlock()
	s.setCookie(w, "sid", sid, 86400)
	http.Redirect(w, r, s.setupURL(""), http.StatusFound)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie("sid"); err == nil {
		s.mu.Lock()
		delete(s.sessions, c.Value)
		s.mu.Unlock()
	}
	s.setCookie(w, "sid", "", -1)
	http.Redirect(w, r, s.setupURL(""), http.StatusFound)
}
