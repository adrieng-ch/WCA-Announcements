// Package config reads process configuration from the environment.
package config

import (
	"fmt"
	"os"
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
	return c, nil
}

func (c Config) WCAConfigured() bool {
	return c.WCAClientID != "" && c.WCAClientSecret != ""
}
