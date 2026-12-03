package api

import (
	"net/http"
	"testing"
)

// These requests are rejected before the controller is used, so it can be nil.
func TestConnectionQualityRejectsInvalidQueries(t *testing.T) {
	const period = `"since":"2026-11-02T00:00:00Z","until":"2026-11-03T00:00:00Z"`
	cases := map[string]string{
		"invalid body":  `{"ids":`,
		"no ids":        `{` + period + `}`,
		"empty id":      `{"ids":[""],` + period + `}`,
		"gateway id":    `{"ids":["urn:infai:ses:hub:a"],` + period + `}`,
		"unknown id":    `{"ids":["foo"],` + period + `}`,
		"no period":     `{"ids":["` + deviceID + `"]}`,
		"until=since":   `{"ids":["` + deviceID + `"],"since":"2026-11-02T00:00:00Z","until":"2026-11-02T00:00:00Z"}`,
		"until<since":   `{"ids":["` + deviceID + `"],"since":"2026-11-03T00:00:00Z","until":"2026-11-02T00:00:00Z"}`,
		"invalid since": `{"ids":["` + deviceID + `"],"since":"yesterday","until":"2026-11-02T00:00:00Z"}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if rec := do(nil, PostQueryConnectionQuality, http.MethodPost, "/historical/query/connection-quality", body); rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400; body: %s", rec.Code, rec.Body)
			}
		})
	}
}
