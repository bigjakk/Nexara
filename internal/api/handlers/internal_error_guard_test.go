package handlers

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigjakk/nexara/internal/proxmox"
)

// causelessAnswers are the failures that keep the error in hand out of the log, by function and
// message, each with why. An error that could hold a secret internal/redact does not mask, such
// as a webhook's address, belongs here.
var causelessAnswers = map[string]string{
	`cephConfigReadError "Proxmox could not read the Ceph configuration"`:                                               "Proxmox's text can quote a value of the configuration",
	`refreshLookupFailed "Could not verify the refresh token right now; please retry shortly"`:                          "logs it above, with the session when that is known",
	`portalSnapshotFailure "The request could not be sent: try again in a minute"`:                                      "every caller logs it, with the machine",
	`staffError "The container's configuration could not be read, so it cannot be checked for host access. Try again."`: "risksOf logs it",
}

// TestGuard_FailuresCarryTheirCause: the server log says why every request failed. A 500 made
// where an error is in hand hands it to InternalError and logs it nowhere else, so that it is
// said once; a 502, 503 or 504 hands it to withCause or logs it. An answer that skips the error
// handler logs it itself. The same goes for package api.
func TestGuard_FailuresCarryTheirCause(t *testing.T) {
	fixture, err := parser.ParseFile(token.NewFileSet(), "fixture.go", `package p
func badBranch() { if err != nil { return fiber.NewError(fiber.StatusInternalServerError, "m") } }
func badElse() { if err == nil { } else { return fiber.NewError(fiber.StatusInternalServerError, "m") } }
func badCase() { switch { case err == nil: case a: return fiber.NewError(fiber.StatusInternalServerError, "m") } }
func badRest() { if err == nil { return x }; return fiber.NewError(fiber.StatusInternalServerError, "m") }
func badParam(cause error) { return fiber.NewError(fiber.StatusInternalServerError, "m") }
func badOther() { if pinErr != nil { return InternalError(err, "m") } }
func badTwice() { if err != nil { slog.Error("m", "error", err); return InternalError(err, "m") } }
func badTwiceInCase() { switch { case err != nil: slog.Error("m", "error", err); return InternalError(err, "m") } }
func okCause() { if err != nil { return InternalError(fmt.Errorf("w: %w", err), "m") } }
func okMessage() { if err != nil { return fiber.NewError(fiber.StatusInternalServerError, "m: "+err.Error()) } }
func okNone() { if err == nil { if pool == nil { return fiber.NewError(fiber.StatusInternalServerError, "m") } } }
func badElsewhere() { if err != nil { return fiber.NewError(fiber.StatusBadGateway, "m") } }
func badNilCause() { if err != nil { return withCause(nil, fiber.NewError(fiber.StatusServiceUnavailable, "m")) } }
func badDirect() { if err != nil { return c.Status(fiber.StatusBadGateway).JSON(x) } }
func okElsewhere() { if err != nil { return withCause(err, slugError{err: fiber.NewError(fiber.StatusGatewayTimeout, "m")}) } }
func okLogged(err error) { slog.Warn("m", "error", err); switch { case a: return fiber.NewError(fiber.StatusBadGateway, "m") } }
func okDirect() { if err != nil { slog.Warn("m", "error", err); return c.Status(fiber.StatusBadGateway).JSON(x) } }
`, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range failuresOf(fixture) {
		if bad := strings.HasPrefix(a.fn, "bad"); bad != (a.fault != "") {
			t.Errorf("the guard's own fixture: %s has fault %q", a.fn, a.fault)
		}
	}

	inHand, elsewhere, exempted := 0, 0, map[string]bool{}
	for _, dir := range []string{".", ".."} {
		fset, files := parseGoFiles(t, dir)
		for _, file := range files {
			for _, a := range failuresOf(file) {
				if a.inHand && a.status == "StatusInternalServerError" {
					inHand++
				} else if a.inHand {
					elsewhere++
				}
				if key := strings.TrimSpace(a.fn + " " + a.message); a.fault != "" && causelessAnswers[key] != "" {
					exempted[key] = true
				} else if a.fault != "" {
					t.Errorf("%s: %s: %s", fset.Position(a.pos), a.fn, a.fault)
				}
			}
		}
	}
	if inHand < 500 || elsewhere < 80 {
		t.Errorf("only %d 500s of over 600, and %d other failures of over 90, were seen with an error in hand: the guard no longer finds them", inHand, elsewhere)
	}
	for key := range causelessAnswers {
		if !exempted[key] {
			t.Errorf("%q no longer keeps its error out of the log; drop it from causelessAnswers", key)
		}
	}
}

// failure is one call that makes the answer of a request that failed, and what is wrong with it.
type failure struct {
	pos                 token.Pos
	fn, status, message string
	inHand              bool
	fault               string
}

var failureStatuses = []string{"StatusInternalServerError", "StatusBadGateway", "StatusServiceUnavailable", "StatusGatewayTimeout"}

func failuresOf(file *ast.File) []failure {
	var out []failure
	var stack []ast.Node
	ast.Inspect(file, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		stack = append(stack, n)
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		a := failure{pos: call.Pos(), status: "StatusInternalServerError"}
		name, handed := callName(call), call.Args[:1]
		if name != "InternalError" {
			status, ok := call.Args[0].(*ast.SelectorExpr)
			if !ok || !slices.Contains([]string{"NewError", "Status", "SendStatus"}, name) || !slices.Contains(failureStatuses, status.Sel.Name) {
				return true
			}
			a.status, handed = status.Sel.Name, call.Args[1:]
		}
		if fn, ok := stack[1].(*ast.FuncDecl); ok {
			a.fn = qualifiedFuncName(fn)
		}
		if len(call.Args) > 1 {
			if text, ok := call.Args[1].(*ast.BasicLit); ok {
				a.message = text.Value
			}
		}
		for _, around := range stack {
			if c, ok := around.(*ast.CallExpr); ok && callName(c) == "withCause" {
				handed = append(slices.Clone(handed), c.Args[0])
			}
		}
		errs := errorsInHand(stack)
		a.inHand = len(errs) > 0
		says := slices.ContainsFunc(handed, func(e ast.Expr) bool { return mentionsAny(e, errs) })
		switch {
		case !a.inHand:
		case name == "InternalError" && says:
			if loggedBefore(stack, errs, false) {
				a.fault = "logs the error it hands to InternalError, which logs it too: drop the line, and pass what else it said as attrs"
			}
		case says:
		case name == "NewError" && a.status == "StatusInternalServerError" || name == "InternalError":
			a.fault = "a 500 drops " + strings.Join(errs, " and ") + ": answer InternalError(" + errs[0] + ", …), " +
				"or say in causelessAnswers why the log must not have it"
		case !loggedBefore(stack, errs, true):
			a.fault = "a failure drops " + strings.Join(errs, " and ") + ": answer withCause(" + errs[0] + ", …), log it, " +
				"or say in causelessAnswers why the log must not have it"
		}
		out = append(out, a)
		return true
	})
	return out
}

// errorsInHand names the errors the innermost branch, or else the function's parameters, say the
// last node of stack has: in "if err != nil", the else of "err == nil", what follows one that
// returns, and a case after one.
func errorsInHand(stack []ast.Node) []string {
	for i := len(stack) - 2; i >= 0; i-- {
		var names []string
		child := stack[i+1]
		switch n := stack[i].(type) {
		case *ast.IfStmt:
			if child == ast.Node(n.Body) {
				names = comparedToNil(n.Cond, token.NEQ)
			} else if child == n.Else {
				names = comparedToNil(n.Cond, token.EQL)
			}
		case *ast.CaseClause:
			for _, e := range n.List {
				names = append(names, comparedToNil(e, token.NEQ)...)
			}
			for _, st := range stack[i-1].(*ast.BlockStmt).List {
				other := st.(*ast.CaseClause)
				if other == n && n.List != nil {
					break
				}
				for _, e := range other.List {
					names = append(names, comparedToNil(e, token.EQL)...)
				}
			}
		case *ast.BlockStmt:
			for _, st := range n.List {
				if ast.Node(st) == child {
					break
				}
				if before, ok := st.(*ast.IfStmt); ok && before.Else == nil && len(before.Body.List) > 0 {
					if _, returns := before.Body.List[len(before.Body.List)-1].(*ast.ReturnStmt); returns {
						for _, name := range comparedToNil(before.Cond, token.EQL) {
							if before.Init == nil || !mentionsAny(before.Init, []string{name}) { // else out of scope by now
								names = append(names, name)
							}
						}
					}
				}
			}
		case *ast.FuncLit:
			return errorParams(n.Type)
		case *ast.FuncDecl:
			return errorParams(n.Type)
		}
		if len(names) > 0 {
			return names
		}
	}
	return nil
}

// comparedToNil names the errors cond compares to nil with op. An error is told by its name,
// as every one in these packages has "err" in it.
func comparedToNil(cond ast.Expr, op token.Token) []string {
	var names []string
	ast.Inspect(cond, func(n ast.Node) bool {
		if b, ok := n.(*ast.BinaryExpr); ok && b.Op == op {
			id, isID := b.X.(*ast.Ident)
			null, isNil := b.Y.(*ast.Ident)
			if isID && isNil && null.Name == "nil" && strings.Contains(strings.ToLower(id.Name), "err") {
				names = append(names, id.Name)
			}
		}
		return true
	})
	return names
}

func errorParams(fn *ast.FuncType) []string {
	var names []string
	for _, p := range fn.Params.List {
		if id, ok := p.Type.(*ast.Ident); ok && id.Name == "error" {
			for _, name := range p.Names {
				names = append(names, name.Name)
			}
		}
	}
	return names
}

func mentionsAny(n ast.Node, names []string) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		found = found || ok && slices.Contains(names, id.Name)
		return !found
	})
	return found
}

// loggedBefore reports whether a log line beside the statement that ends stack names one of errs,
// or, with above, one beside any statement around it in the function.
func loggedBefore(stack []ast.Node, errs []string, above bool) bool {
	for i := len(stack) - 1; i > 0; i-- {
		var beside []ast.Stmt
		switch n := stack[i-1].(type) {
		case *ast.FuncLit:
			return false
		case *ast.BlockStmt:
			beside = n.List
		case *ast.CaseClause:
			beside = n.Body
		default:
			continue
		}
		if slices.ContainsFunc(beside, func(st ast.Stmt) bool {
			es, ok := st.(*ast.ExprStmt)
			if !ok || st.Pos() > stack[i].Pos() {
				return false
			}
			call, ok := es.X.(*ast.CallExpr)
			return ok && slices.Contains([]string{"Error", "Warn", "Info", "Debug"}, callName(call)) && mentionsAny(call, errs)
		}) {
			return true
		}
		if !above {
			return false
		}
	}
	return false
}

// TestInternalError_CauseIsNoPartOfTheAnswer: what a cause is or says must not reach whoever asks
// the error what to answer, or what it is.
func TestInternalError_CauseIsNoPartOfTheAnswer(t *testing.T) {
	t.Parallel()
	err := InternalError(errors.Join(pgx.ErrNoRows, slugError{err: fiber.NewError(fiber.StatusConflict, "theirs"), slug: "theirs"}), "ours")
	var answer *fiber.Error
	var named interface{ ErrorSlug() string }
	if !errors.As(err, &answer) || answer.Code != fiber.StatusInternalServerError || answer.Message != "ours" || err.Error() != "ours" ||
		errors.As(err, &named) || errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("InternalError answers %v, slug %v, is its cause %v; want a plain 500 saying ours", answer, named, errors.Is(err, pgx.ErrNoRows))
	}
}

// TestLogFailedRequest_Elsewhere: a request that failed on Proxmox's side leaves a warning that
// says why, which the caller may not be told. A read that keeps failing leaves another only for
// another cause; a write, which somebody made, each time.
func TestLogFailedRequest_Elsewhere(t *testing.T) {
	unreachable := func(port int) error {
		return fmt.Errorf("get node: %w: Get https://192.0.2.6:8006/api2/json/x?url=hunter2: dial from port %d: refused", proxmox.ErrConnectionFailed, port)
	}
	noCeph := func(text string) error {
		return mapProxmoxError(&proxmox.APIError{StatusCode: 500, Message: `{"message":"` + text + `"}`})
	}
	path := "/" + uuid.NewString()
	for _, step := range []struct {
		name, method, path string
		err                error
		want               string
	}{
		{"a read", http.MethodGet, path, mapProxmoxError(unreachable(5001)),
			`status=502 request_id="" error="Failed to connect to Proxmox" cause="get node: connection failed: Get https://192.0.2.6:8006/api2/json/x?(set) dial from port 5001: refused"`},
		{"the read again", http.MethodGet, path, mapProxmoxError(unreachable(5002)), ""},
		{"the read, for another cause", http.MethodGet, path, mapProxmoxError(fmt.Errorf("%w: the certificate changed", proxmox.ErrConnectionFailed)), "the certificate changed"},
		{"a write", http.MethodPost, path, mapNamedOpError("shut down node", unreachable(5003)), `error="shut down node: Failed to connect to Proxmox" cause=`},
		{"the write again", http.MethodPost, path, mapNamedOpError("shut down node", unreachable(5003)), "port 5003"},
		{"Proxmox refusing the token", http.MethodGet, path + "/acl", mapProxmoxError(fmt.Errorf("%w: needs Sys.Audit", proxmox.ErrForbidden)), `status=403 request_id="" error="Proxmox API: forbidden: needs Sys.Audit" cause=`},
		{"no error in hand", http.MethodGet, path + "/none", fiber.NewError(fiber.StatusServiceUnavailable, "Not running"), `status=503 request_id="" error="Not running"`},
		{"an answer", http.MethodGet, path + "/missing", mapProxmoxError(proxmox.ErrNotFound), ""},
		{"a cluster without Ceph", http.MethodGet, path + "/ceph", noCeph("binary not installed: /usr/bin/ceph-mon"), ""},
		{"a cluster whose Ceph was never set up", http.MethodGet, path + "/ceph", noCeph("pveceph configuration not initialized - missing '/etc/pve/ceph.conf'"), ""},
		{"a write to a cluster without Ceph", http.MethodPost, path + "/ceph", noCeph("binary not installed: /usr/bin/ceph-mon"), "binary not installed"},
	} {
		logged := captureSlog(t)
		app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler})
		app.All("/*", func(fiber.Ctx) error { return step.err })
		if _, err := app.Test(httptest.NewRequest(step.method, step.path, nil)); err != nil {
			t.Fatal(err)
		}
		out := logged()
		if step.want == "" && out != "" || step.want != "" && (strings.Count(out, "\n") != 1 || !strings.Contains(out, "level=WARN") || !strings.Contains(out, step.want)) {
			t.Errorf("%s: the log has %q, want one warning with %q (none for \"\")", step.name, out, step.want)
		}
	}
}
