package crashlog

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
)

func raise(m map[string]int) { m["x"] = 1 } // nil, so it panics here

func TestWithStacks(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, key string
		want      bool
	}{
		{"a panic", "panic", true},
		{"a panic whose value stays out", "panic_type", true},
		{"any other line", "error", false},
	} {
		var out bytes.Buffer
		logger := slog.New(WithStacks(slog.NewJSONHandler(&out, nil))).With("component", "x")
		func() {
			defer func() { logger.Error("caught", tt.key, recover()) }()
			raise(nil)
		}()
		var line struct{ Component, Stack string }
		if err := json.Unmarshal(out.Bytes(), &line); err != nil || line.Component != "x" {
			t.Fatalf("%s: %q, %v", tt.name, out.String(), err)
		}
		if tt.want && (!strings.HasPrefix(line.Stack, "panic(") || !strings.Contains(line.Stack, "crashlog.raise(")) {
			t.Errorf("%s: stack = %q, want it from the panic down, naming what raised it", tt.name, line.Stack)
		}
		if !tt.want && line.Stack != "" {
			t.Errorf("%s: it has a stack: %q", tt.name, line.Stack)
		}
	}
}

// recoverExempt are the functions whose recover() logs nothing, each with why.
var recoverExempt = map[string]string{
	"internal/api/cors.go":              "a panic is how Fiber's cors says an origin is malformed; the entry is logged as refused",
	"internal/ws/console_credential.go": "the second recover of watchCredential: the panic that led to it is logged, and this one only keeps its clean-up from raising another",
}

// TestGuard_EveryRecoverLogsItsPanic fails on a recover() that logs no "panic" beside it: its
// crash would leave no stack, or no trace at all, and a crash report nothing to go on.
func TestGuard_EveryRecoverLogsItsPanic(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	silent, logged := map[string]int{}, 0
	for _, dir := range []string{"cmd", "internal", "pkg"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, _ fs.DirEntry, err error) error {
			if err != nil || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			ast.Inspect(file, func(n ast.Node) bool {
				var body *ast.BlockStmt
				switch fn := n.(type) {
				case *ast.FuncLit:
					body = fn.Body
				case *ast.FuncDecl:
					body = fn.Body // nil for one written in assembly
				}
				if body == nil {
					return true
				}
				recovers, logs := false, false
				ast.Inspect(body, func(n ast.Node) bool {
					switch n := n.(type) {
					case *ast.FuncLit:
						return false // has its own recover, or none
					case *ast.CallExpr:
						if id, ok := n.Fun.(*ast.Ident); ok && id.Name == "recover" {
							recovers = true
						}
					case *ast.BasicLit:
						logs = logs || n.Value == `"panic"` || n.Value == `"panic_type"`
					}
					return true
				})
				switch rel := filepath.ToSlash(rel); {
				case !recovers:
				case logs:
					logged++
				case recoverExempt[rel] != "":
					silent[rel]++
				default:
					t.Errorf("%s: a recover() that logs no \"panic\": the crash it catches leaves no stack", fset.Position(n.Pos()))
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
	if logged < 50 {
		t.Errorf("found %d recovers that log their panic, want the 70 and more there are: the guard no longer sees them", logged)
	}
	for rel := range recoverExempt {
		if silent[rel] != 1 {
			t.Errorf("%s has %d recovers that log nothing, want the one that is exempt", rel, silent[rel])
		}
	}
}
