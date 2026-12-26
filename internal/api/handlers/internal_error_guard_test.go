package handlers

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/jackc/pgx/v5"
)

// causelessAnswers are the 500s that keep the error in hand out of the log, by function and
// message, each with why. An error that could hold a secret internal/redact does not mask, such
// as a webhook's address, belongs here.
var causelessAnswers = map[string]string{
	"InternalError": "makes the answer its cause goes with",
}

// TestGuard_InternalErrorsCarryTheirCause: a 500 made where an error is in hand hands it to
// InternalError, so that the server log says why the request failed, and logs it nowhere else,
// so that it says so once. The same goes for package api.
func TestGuard_InternalErrorsCarryTheirCause(t *testing.T) {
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
`, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range internalErrorsOf(fixture) {
		if bad := strings.HasPrefix(a.fn, "bad"); bad != (a.fault != "") {
			t.Errorf("the guard's own fixture: %s has fault %q", a.fn, a.fault)
		}
	}

	inHand, exempted := 0, map[string]bool{}
	for _, dir := range []string{".", ".."} {
		fset, files := parseGoFiles(t, dir)
		for _, file := range files {
			for _, a := range internalErrorsOf(file) {
				if a.inHand {
					inHand++
				}
				if key := strings.TrimSpace(a.fn + " " + a.message); a.fault != "" && causelessAnswers[key] != "" {
					exempted[key] = true
				} else if a.fault != "" {
					t.Errorf("%s: %s: %s", fset.Position(a.pos), a.fn, a.fault)
				}
			}
		}
	}
	if inHand < 500 {
		t.Errorf("only %d 500s with an error in hand were seen, of over 600: the guard no longer finds them", inHand)
	}
	for key := range causelessAnswers {
		if !exempted[key] {
			t.Errorf("%q no longer keeps its error out of the log; drop it from causelessAnswers", key)
		}
	}
}

// answer500 is one call that makes a 500, and what is wrong with it.
type answer500 struct {
	pos         token.Pos
	fn, message string
	inHand      bool
	fault       string
}

func internalErrorsOf(file *ast.File) []answer500 {
	var out []answer500
	var stack []ast.Node
	ast.Inspect(file, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		stack = append(stack, n)
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) < 2 {
			return true
		}
		named, handed := callName(call) == "InternalError", call.Args[:1]
		if !named {
			status, ok := call.Args[0].(*ast.SelectorExpr)
			if !ok || callName(call) != "NewError" || status.Sel.Name != "StatusInternalServerError" {
				return true
			}
			handed = call.Args[1:]
		}
		a := answer500{pos: call.Pos()}
		if fn, ok := stack[1].(*ast.FuncDecl); ok {
			a.fn = qualifiedFuncName(fn)
		}
		if text, ok := call.Args[1].(*ast.BasicLit); ok {
			a.message = text.Value
		}
		errs := errorsInHand(stack)
		a.inHand = len(errs) > 0
		switch {
		case a.inHand && !slices.ContainsFunc(handed, func(e ast.Expr) bool { return mentionsAny(e, errs) }):
			a.fault = "a 500 drops " + strings.Join(errs, " and ") + ": answer InternalError(" + errs[0] + ", …), " +
				"or say in causelessAnswers why the log must not have it"
		case named && loggedBefore(stack, errs):
			a.fault = "logs the error it hands to InternalError, which logs it too: drop the line, and pass what else it said as attrs"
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
						names = append(names, comparedToNil(before.Cond, token.EQL)...)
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

// loggedBefore reports whether a log line beside the statement that ends stack names one of errs.
func loggedBefore(stack []ast.Node, errs []string) bool {
	for i := len(stack) - 1; i > 0; i-- {
		var beside []ast.Stmt
		switch n := stack[i-1].(type) {
		case *ast.BlockStmt:
			beside = n.List
		case *ast.CaseClause:
			beside = n.Body
		default:
			continue
		}
		return slices.ContainsFunc(beside, func(st ast.Stmt) bool {
			es, ok := st.(*ast.ExprStmt)
			if !ok || st.Pos() > stack[i].Pos() {
				return false
			}
			call, ok := es.X.(*ast.CallExpr)
			return ok && slices.Contains([]string{"Error", "Warn", "Info", "Debug"}, callName(call)) && mentionsAny(call, errs)
		})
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
