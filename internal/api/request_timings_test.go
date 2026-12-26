package api

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/timings"
)

// TestRequestsAreTimedByTheirRoute runs the whole middleware stack: an API request counts under
// its declared path, as failed only for a 5xx or a panic (a refusal is an answer), the database
// ping apart, and the SPA's own files and the paths nothing serves not at all.
func TestRequestsAreTimedByTheirRoute(t *testing.T) {
	var log bytes.Buffer
	s := newAssembledServer(t)
	s.timings = timings.New(slog.New(slog.NewJSONHandler(&log, nil)), nil)
	s.app.Get("/api/v1/probe/:id", func(fiber.Ctx) error { panic("boom") })
	logged := captureSlog(t)
	for path, want := range map[string]int{
		"/api/v1/probe/7": 500, "/api/v1/version": 200, "/api/v1/auth/me": 401, "/healthz": 503 /* no database here */, "/clusters": 200, "/api/v1/nothing/here": 404,
	} {
		resp, err := s.app.Test(httptest.NewRequest(http.MethodGet, path, nil))
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("GET %s = %d, want %d", path, resp.StatusCode, want)
		}
	}
	s.timings.Log()
	for _, want := range []string{
		`"name":"","skipped":0,"count":1,"failed":1`,
		`"count":3,"failed":1`,
		`"slow_or_failed":[{"route":"GET /api/v1/probe/:id","count":1,"failed":1`,
	} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("the timings have no %s:\n%s", want, log.String())
		}
	}
	if !strings.Contains(logged(), "a request panicked") {
		t.Error("the panic is not in the server log")
	}
}
