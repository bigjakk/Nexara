package api

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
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
