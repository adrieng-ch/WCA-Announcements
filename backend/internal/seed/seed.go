// Package seed loads a WCIF (from bytes, a file, or the WCA public endpoint)
// into the store and caches the raw JSON on disk.
package seed

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"

	"wcaannounce/internal/engine"
	"wcaannounce/internal/store"
	"wcaannounce/internal/wcif"
)

var nonSlug = regexp.MustCompile(`[^A-Za-z0-9_-]`)

// Parse decodes WCIF bytes without touching the store (so callers can run
// authorization checks against Ingested.OperatorWCAUserIDs before seeding).
func Parse(data []byte) (*wcif.Ingested, error) {
	return wcif.Load(bytes.NewReader(data))
}

// ApplyIngested (re)seeds the store from an already-parsed WCIF.
func ApplyIngested(ctx context.Context, s store.Store, ing *wcif.Ingested, wcifPath string) error {
	return engine.Seed(ctx, s, ing, wcifPath)
}

// Apply parses WCIF bytes and (re)seeds the store from them. wcifPath, if set,
// is recorded in meta so a restart can re-seed from the same file.
func Apply(ctx context.Context, s store.Store, data []byte, wcifPath string) (*wcif.Ingested, error) {
	ing, err := Parse(data)
	if err != nil {
		return nil, err
	}
	if err := ApplyIngested(ctx, s, ing, wcifPath); err != nil {
		return nil, err
	}
	return ing, nil
}

// ApplyFile seeds from a WCIF file on disk.
func ApplyFile(ctx context.Context, s store.Store, path string) (*wcif.Ingested, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Apply(ctx, s, data, path)
}

// Cache writes raw WCIF JSON to <dir>/<competitionID>.json and returns the path.
func Cache(dir, competitionID string, data []byte) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, nonSlug.ReplaceAllString(competitionID, "_")+".json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", err
	}
	return path, nil
}
