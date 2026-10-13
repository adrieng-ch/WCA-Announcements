// Package wca is a thin WCA (worldcubeassociation.org) client: OAuth 2.0
// "log in with WCA" plus the few API calls the setup flow needs. Port of the
// Python wca.py.
//
// The schedule is ALWAYS pulled from the unauthenticated /wcif/public
// endpoint. The token only identifies the organiser and lists the comps they
// manage.
package wca

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Client struct {
	Origin       string
	ClientID     string
	ClientSecret string
	Scope        string
	HTTP         *http.Client
}

func New(origin, clientID, clientSecret, scope string) *Client {
	return &Client{
		Origin: strings.TrimRight(origin, "/"), ClientID: clientID,
		ClientSecret: clientSecret, Scope: scope,
		HTTP: &http.Client{Timeout: 15 * time.Second},
	}
}

func (c *Client) Configured() bool { return c.ClientID != "" && c.ClientSecret != "" }

// AuthorizeURL is where the browser is sent to start the OAuth dance.
func (c *Client) AuthorizeURL(redirectURI, state string) string {
	q := url.Values{
		"client_id":     {c.ClientID},
		"redirect_uri":  {redirectURI},
		"response_type": {"code"},
		"scope":         {c.Scope},
		"state":         {state},
	}
	return c.Origin + "/oauth/authorize?" + q.Encode()
}

type Token struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int    `json:"expires_in"`
	Scope       string `json:"scope"`
}

// ExchangeCode trades an authorization code for an access token.
func (c *Client) ExchangeCode(ctx context.Context, code, redirectURI string) (*Token, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {c.ClientID},
		"client_secret": {c.ClientSecret},
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, c.Origin+"/oauth/token",
		strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", userAgent)

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("reach WCA: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("token exchange failed (%d): %s", resp.StatusCode, trim(body, 200))
	}
	var t Token
	if err := json.Unmarshal(body, &t); err != nil || t.AccessToken == "" {
		return nil, fmt.Errorf("token exchange: bad response")
	}
	return &t, nil
}

const userAgent = "wca-announce/1.0 (organiser tool)"

func trim(b []byte, n int) string {
	if len(b) > n {
		b = b[:n]
	}
	return string(b)
}

func (c *Client) apiGet(ctx context.Context, path string, params url.Values, token string, out any) error {
	u := c.Origin + "/api/v0" + path
	if len(params) > 0 {
		u += "?" + params.Encode()
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	req.Header.Set("User-Agent", userAgent)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	start := time.Now()
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("reach WCA: %w", err)
	}
	defer resp.Body.Close()
	slog.DebugContext(ctx, "wca api", "path", path, "status", resp.StatusCode,
		"dur", time.Since(start).Round(time.Millisecond), "auth", token != "")
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("WCA API %s -> HTTP %d", path, resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

type User struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	WCAID  string `json:"wca_id"`
	Avatar string `json:"avatar"`
}

func (c *Client) Me(ctx context.Context, token string) (*User, error) {
	var raw struct {
		Me struct {
			ID     int64  `json:"id"`
			Name   string `json:"name"`
			WCAID  string `json:"wca_id"`
			Avatar struct {
				URL      string `json:"url"`
				ThumbURL string `json:"thumb_url"`
			} `json:"avatar"`
		} `json:"me"`
	}
	if err := c.apiGet(ctx, "/me", nil, token, &raw); err != nil {
		return nil, err
	}
	av := raw.Me.Avatar.ThumbURL
	if av == "" {
		av = raw.Me.Avatar.URL
	}
	return &User{ID: raw.Me.ID, Name: raw.Me.Name, WCAID: raw.Me.WCAID, Avatar: av}, nil
}

type Competition struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	StartDate string `json:"start_date"`
	EndDate   string `json:"end_date"`
	City      string `json:"city"`
	Country   string `json:"country"`
}

func slim(raw []map[string]any) []Competition {
	out := make([]Competition, 0, len(raw))
	for _, c := range raw {
		s := func(k string) string { v, _ := c[k].(string); return v }
		name := s("name")
		if name == "" {
			name = s("id")
		}
		country := s("country_iso2")
		if country == "" {
			country = s("country")
		}
		out = append(out, Competition{
			ID: s("id"), Name: name, StartDate: s("start_date"),
			EndDate: s("end_date"), City: s("city"), Country: country,
		})
	}
	return out
}

func (c *Client) SearchCompetitions(ctx context.Context, query string) ([]Competition, error) {
	var raw []map[string]any
	err := c.apiGet(ctx, "/competitions", url.Values{
		"q": {query}, "sort": {"-start_date"}, "per_page": {"25"},
	}, "", &raw)
	if err != nil {
		return nil, err
	}
	return slim(raw), nil
}

func asInt64(v any) int64 {
	switch n := v.(type) {
	case float64:
		return int64(n)
	case int64:
		return n
	case int:
		return int64(n)
	}
	return 0
}

// userInLists reports whether meID appears in any of the given competition
// people arrays (each element a {"id": <number>, ...} object).
func userInLists(meID int64, lists ...any) bool {
	for _, l := range lists {
		arr, _ := l.([]any)
		for _, e := range arr {
			if m, ok := e.(map[string]any); ok && asInt64(m["id"]) == meID {
				return true
			}
		}
	}
	return false
}

// MyDelegatedCompetitions returns the competitions the signed-in user is a
// (trainee-)delegate of -- NOT ones they merely organise. Needs the
// manage_competitions scope.
func (c *Client) MyDelegatedCompetitions(ctx context.Context, token string, meID int64) ([]Competition, error) {
	var raw []map[string]any
	if err := c.apiGet(ctx, "/competitions", url.Values{
		"managed_by_me": {"true"}, "sort": {"-start_date"}, "per_page": {"100"},
	}, token, &raw); err != nil {
		return nil, err
	}
	out := make([]Competition, 0, len(raw))
	for _, cm := range raw {
		dels, hasDels := cm["delegates"]
		trainees := cm["trainee_delegates"]
		if !hasDels {
			// the list payload didn't inline the people -- fetch the comp
			id, _ := cm["id"].(string)
			var full map[string]any
			if err := c.apiGet(ctx, "/competitions/"+url.PathEscape(id), nil, token, &full); err == nil {
				dels, trainees = full["delegates"], full["trainee_delegates"]
			}
		}
		if userInLists(meID, dels, trainees) {
			out = append(out, slim([]map[string]any{cm})[0])
		}
	}
	return out, nil
}

// FetchPublicWCIF returns the raw WCIF JSON bytes (no auth).
func (c *Client) FetchPublicWCIF(ctx context.Context, competitionID string) ([]byte, error) {
	id := strings.TrimSpace(competitionID)
	if id == "" || strings.ContainsAny(id, "/ ") {
		return nil, fmt.Errorf("invalid competition id: %q", competitionID)
	}
	u := c.Origin + "/api/v0/competitions/" + url.PathEscape(id) + "/wcif/public"
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("reach WCA: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("WCIF fetch %s -> HTTP %d", id, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 32<<20))
}

// PushWCIF uploads a WCIF to WCA (PATCH .../wcif) as the signed-in user. WCA
// itself checks the user may manage the competition; needs the
// manage_competitions scope.
func (c *Client) PushWCIF(ctx context.Context, token, competitionID string, wcif []byte) error {
	u := c.Origin + "/api/v0/competitions/" + url.PathEscape(competitionID) + "/wcif"
	req, _ := http.NewRequestWithContext(ctx, http.MethodPatch, u, bytes.NewReader(wcif))
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("reach WCA: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		// our 24h session can outlive the WCA token, or predate a scope change
		return fmt.Errorf("WCA refused your login token (expired, or missing manage_competitions scope): log out and back in")
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(body, &e) == nil && e.Error != "" {
			return fmt.Errorf("WCA rejected the WCIF: %s", e.Error)
		}
		return fmt.Errorf("WCA rejected the WCIF (HTTP %d): %s", resp.StatusCode, trim(body, 500))
	}
	return nil
}
