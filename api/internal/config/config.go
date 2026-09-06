// Package config reads process configuration from the environment.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Addr        string // listen address, e.g. ":8080"
	DatabaseURL string // Postgres DSN
	CORSOrigins []string

	// WCA OAuth. Login is disabled unless ClientID+ClientSecret are set.
	WCAOrigin       string // https://www.worldcubeassociation.org
	WCAClientID     string
	WCAClientSecret string
	WCAScope        string
	WCARedirectURI  string // must match the registered app; defaults to <PublicURL>/oauth/callback

	PublicURL string // externally reachable base URL of THIS api, for the OAuth redirect
	WebURL    string // base URL of the Next app, for post-login redirects
	CacheDir  string // where downloaded WCIF JSON is cached
	Bootstrap string // optional WCIF file to seed a fresh DB from
	LogLevel  string // debug | info | warn | error
	LogFormat string // text | json

	// HMAC key for the signed session + OAuth-state cookies. From
	// SESSION_SECRET (hex or raw); a random one is generated if unset, in
	// which case sessions don't survive a restart.
	SessionSecret          []byte
	SessionSecretEphemeral bool

	// Always-authorized operators regardless of the loaded competition's
	// delegate/organizer list. From ALLOWED_WCA_IDS (comma-separated): a
	// numeric entry matches the WCA user id, an alphanumeric one the WCA id
	// (e.g. "2017GUNT01").
	AllowedUserIDs map[int64]bool
	AllowedWCAIDs  map[string]bool
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func Load() (Config, error) {
	c := Config{
		Addr:            env("ADDR", ":8080"),
		DatabaseURL:     os.Getenv("DATABASE_URL"),
		WCAOrigin:       strings.TrimRight(env("WCA_ORIGIN", "https://www.worldcubeassociation.org"), "/"),
		WCAClientID:     os.Getenv("WCA_CLIENT_ID"),
		WCAClientSecret: os.Getenv("WCA_CLIENT_SECRET"),
		WCAScope:        env("WCA_SCOPE", "public"),
		WCARedirectURI:  os.Getenv("WCA_REDIRECT_URI"),
		PublicURL:       strings.TrimRight(env("PUBLIC_URL", "http://localhost:8080"), "/"),
		WebURL:          strings.TrimRight(env("WEB_URL", "http://localhost:3000"), "/"),
		CacheDir:        env("WCIF_CACHE_DIR", "wcif_cache"),
		Bootstrap:       os.Getenv("BOOTSTRAP_WCIF"),
		LogLevel:        env("LOG_LEVEL", "info"),
		LogFormat:       env("LOG_FORMAT", "text"),
	}
	if o := os.Getenv("CORS_ORIGINS"); o != "" {
		c.CORSOrigins = strings.Split(o, ",")
	}
	if c.DatabaseURL == "" {
		return c, fmt.Errorf("DATABASE_URL is required")
	}
	if c.WCARedirectURI == "" {
		c.WCARedirectURI = c.PublicURL + "/oauth/callback"
	}

	c.AllowedUserIDs = map[int64]bool{}
	c.AllowedWCAIDs = map[string]bool{}
	for _, tok := range strings.Split(os.Getenv("ALLOWED_WCA_IDS"), ",") {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		if id, err := strconv.ParseInt(tok, 10, 64); err == nil {
			c.AllowedUserIDs[id] = true
		} else {
			c.AllowedWCAIDs[strings.ToUpper(tok)] = true
		}
	}

	if raw := os.Getenv("SESSION_SECRET"); raw != "" {
		if b, err := hex.DecodeString(raw); err == nil && len(b) >= 16 {
			c.SessionSecret = b
		} else {
			c.SessionSecret = []byte(raw)
		}
	} else {
		c.SessionSecret = make([]byte, 32)
		_, _ = rand.Read(c.SessionSecret)
		c.SessionSecretEphemeral = true
	}
	return c, nil
}

func (c Config) WCAConfigured() bool {
	return c.WCAClientID != "" && c.WCAClientSecret != ""
}
