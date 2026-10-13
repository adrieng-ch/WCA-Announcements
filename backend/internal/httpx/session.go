package httpx

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"wcaannounce/internal/wca"
)

// Stateless signed cookies -- no server-side session table, so a restart
// doesn't log anyone out (given a stable SESSION_SECRET). The cookie carries
// the WCA access token; it is HttpOnly and only ever on the web origin.

const (
	sessionCookie = "sid"
	stateCookie   = "oauth_state"
	sessionTTL    = 24 * time.Hour
	stateTTL      = 10 * time.Minute
)

var b64 = base64.RawURLEncoding

type signer struct{ key []byte }

func (s *signer) seal(payload []byte) string {
	mac := hmac.New(sha256.New, s.key)
	mac.Write(payload)
	return b64.EncodeToString(payload) + "." + b64.EncodeToString(mac.Sum(nil))
}

func (s *signer) open(tok string) ([]byte, bool) {
	dot := strings.IndexByte(tok, '.')
	if dot < 0 {
		return nil, false
	}
	payload, err1 := b64.DecodeString(tok[:dot])
	sig, err2 := b64.DecodeString(tok[dot+1:])
	if err1 != nil || err2 != nil {
		return nil, false
	}
	mac := hmac.New(sha256.New, s.key)
	mac.Write(payload)
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return nil, false
	}
	return payload, true
}

type sessionData struct {
	Token string    `json:"t"`
	User  *wca.User `json:"u"`
	Exp   int64     `json:"e"`
}

// writeSession lasts as long as the WCA token (capped at sessionTTL): a session
// that outlives its token looks logged in but WCA calls 401.
// ponytail: no refresh_token, so the operator re-logs in when the token
// expires; store + use the refresh token if that's too frequent mid-comp.
func (s *Server) writeSession(w http.ResponseWriter, token string, expiresIn int, user *wca.User) {
	ttl := sessionTTL
	if d := time.Duration(expiresIn) * time.Second; d > 0 && d < ttl {
		ttl = d
	}
	b, _ := json.Marshal(sessionData{Token: token, User: user, Exp: time.Now().Add(ttl).Unix()})
	s.setCookie(w, sessionCookie, s.sign.seal(b), int(ttl.Seconds()))
}

func (s *Server) readSession(r *http.Request) (*sessionData, bool) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil, false
	}
	payload, ok := s.sign.open(c.Value)
	if !ok {
		return nil, false
	}
	var d sessionData
	if json.Unmarshal(payload, &d) != nil || time.Now().Unix() > d.Exp {
		return nil, false
	}
	return &d, true
}

func (s *Server) clearSession(w http.ResponseWriter) { s.setCookie(w, sessionCookie, "", -1) }

// ---- OAuth state (short-lived signed cookie, CSRF) ----

type stateData struct {
	Nonce string `json:"n"`
	Exp   int64  `json:"e"`
}

func (s *Server) issueState(w http.ResponseWriter) string {
	nonce := token(16)
	b, _ := json.Marshal(stateData{Nonce: nonce, Exp: time.Now().Add(stateTTL).Unix()})
	s.setCookie(w, stateCookie, s.sign.seal(b), int(stateTTL.Seconds()))
	return nonce
}

func (s *Server) checkState(r *http.Request, queryState string) bool {
	c, err := r.Cookie(stateCookie)
	if err != nil {
		return false
	}
	payload, ok := s.sign.open(c.Value)
	if !ok {
		return false
	}
	var d stateData
	if json.Unmarshal(payload, &d) != nil || time.Now().Unix() > d.Exp {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(d.Nonce), []byte(queryState)) == 1
}
