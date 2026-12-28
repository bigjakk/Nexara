package api

import (
	"bytes"
	"log/slog"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/loglevel"
)

// TestAccessLogNamesTheAccount: two accounts behind one address are told apart only by the
// account in the access log, and a refused one also leaves an audit row (the child has no
// database, so what shows is the row it could not write). Read from a child run, as
// TestContentCodingRefusalIsAccessLogged does and for its reasons.
func TestAccessLogNamesTheAccount(t *testing.T) {
	const anonymousID, refusedID = "account-log-anonymous-0001", "account-log-refused-0001"
	user := uuid.MustParse("00000000-0000-4000-8000-00000000ac01")
	if os.Getenv(accessLogChildEnv) == "1" {
		s := newAssembledServer(t)
		anonymous, _ := wireRequest{method: fiber.MethodGet, target: pathPrefix + "version",
			lines: []string{"X-Request-ID: " + anonymousID}}.build(t)
		serveThroughApp(s, anonymous)
		// An access token is refused on /ws before anything is read from the database.
		token, _, err := s.jwtService.GenerateAccessToken(user, "user@example.com", "user", uuid.New())
		if err != nil {
			t.Fatal(err)
		}
		refused, _ := wireRequest{method: fiber.MethodGet, target: "/ws", lines: []string{"X-Request-ID: " + refusedID,
			"Connection: Upgrade", "Upgrade: websocket", "Sec-WebSocket-Protocol: nexara.token, nexara.token." + token}}.build(t)
		serveThroughApp(s, refused)
		return
	}

	t.Parallel() // the parent only waits for the child process
	child := exec.Command(os.Args[0], "-test.run=^TestAccessLogNamesTheAccount$", "-test.count=1")
	child.Env = append(os.Environ(), accessLogChildEnv+"=1")
	var stdout, stderr bytes.Buffer
	child.Stdout, child.Stderr = &stdout, &stderr
	if err := child.Run(); err != nil {
		t.Fatalf("the child run failed: %v\nstdout:\n%s\nstderr:\n%s", err, stdout.Bytes(), stderr.Bytes())
	}
	for _, want := range []string{
		"| " + anonymousID + " | - | GET /api/v1/version",
		"| " + refusedID + " | " + user.String() + " | GET /ws",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("no access-log line with %q in\n%s", want, stdout.Bytes())
		}
	}
	if !strings.Contains(stderr.String(), "action=request_refused") {
		t.Errorf("the refused request asked for no audit row:\n%s", stderr.Bytes())
	}
}

// TestAccessLogLinesAreWholeAndDated: requests answered at once leave one line each, with
// the date. Fiber writes a line in pieces when it strips its colours, and the pieces of two
// requests mixed; under this burst some always did.
func TestAccessLogLinesAreWholeAndDated(t *testing.T) {
	const clients, each = 16, 100
	if os.Getenv(accessLogChildEnv) == "1" {
		s := newAssembledServer(t)
		var wg sync.WaitGroup
		for range clients {
			wg.Go(func() {
				for range each {
					req, _ := wireRequest{method: fiber.MethodGet, target: "/burst"}.build(t)
					serveThroughApp(s, req)
				}
			})
		}
		wg.Wait()
		return
	}

	t.Parallel() // the parent only waits for the child process
	child := exec.Command(os.Args[0], "-test.run=^TestAccessLogLinesAreWholeAndDated$", "-test.count=1")
	child.Env = append(os.Environ(), accessLogChildEnv+"=1")
	out, err := child.Output()
	if err != nil {
		t.Fatalf("the child run failed: %v\n%s", err, out)
	}
	line := regexp.MustCompile(`(?m)^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:Z|[+-]\d\d:\d\d) \| 200 \| +\S+ \| \S+ \| \S+ \| - \| GET /burst$`)
	if n := len(line.FindAll(out, -1)); n != clients*each {
		t.Errorf("%d whole, dated lines for %d requests; output starts:\n%.2000s", n, clients*each, out)
	}
}

// TestAccessLogLeavesOutPassingHealthChecks: the container asks every 10 seconds, so only a
// failing check is logged, unless debug is.
func TestAccessLogLeavesOutPassingHealthChecks(t *testing.T) {
	if os.Getenv(accessLogChildEnv) == "1" {
		s := newAssembledServer(t)
		get := func(target, id string) {
			req, _ := wireRequest{method: fiber.MethodGet, target: target, lines: []string{"X-Request-ID: " + id}}.build(t)
			serveThroughApp(s, req)
		}
		get("/healthz", "health-check-failing-0001") // no database answers here
		s.db = nil                                   // so the check passes
		get("/healthz", "health-check-passing-0001")
		get(pathPrefix+"version", "health-check-another-0001")
		s.logLevel = loglevel.New(slog.LevelDebug)
		get("/healthz", "health-check-verbose-0001")
		return
	}

	t.Parallel() // the parent only waits for the child process
	child := exec.Command(os.Args[0], "-test.run=^TestAccessLogLeavesOutPassingHealthChecks$", "-test.count=1")
	child.Env = append(os.Environ(), accessLogChildEnv+"=1")
	out, err := child.Output()
	if err != nil {
		t.Fatalf("the child run failed: %v\n%s", err, out)
	}
	for id, want := range map[string]bool{"failing": true, "passing": false, "another": true, "verbose": true} {
		if got := bytes.Contains(out, []byte("| health-check-"+id+"-0001 |")); got != want {
			t.Errorf("the %s request logged = %v, want %v:\n%s", id, got, want, out)
		}
	}
}
