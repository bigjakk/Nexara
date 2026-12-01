package api

import (
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// The endpoint catalog of docs/api-reference.md is generated. Each route table sits between a
// "BEGIN GENERATED ROUTES: <group>" comment and its END, one block per docs group, and is
// rendered here from the GET /api/v1/api-docs payload: the declaration of a registry route, the
// endpointMeta overlay of a legacy one. So the reference lists what the in-app catalog lists,
// from the same text. Everything outside the blocks is hand-written and kept byte for byte.
// `make api-reference` rewrites the blocks; without its flag the test fails while one is stale.

var updateAPIReference = flag.Bool("update-api-reference", false,
	"rewrite the generated route tables of docs/api-reference.md (make api-reference)")

const (
	routeBlockBegin = "<!-- BEGIN GENERATED ROUTES: "
	routeBlockEnd   = "<!-- END GENERATED ROUTES: "
	routeBlockClose = " -->"
)

func TestAPIReference_RouteTablesAreGenerated(t *testing.T) {
	// Not parallel when it writes: the other tests of this binary read the file.
	if !*updateAPIReference {
		t.Parallel()
	}
	s := sharedRouteStub(t)
	raw, err := os.ReadFile(apiReferencePath())
	if err != nil {
		t.Fatalf("reading %s: %v", apiReferencePath(), err)
	}
	want, err := renderRouteBlocks(string(raw), liveDocsPayload(t, s), declaredDocKeys(s))
	if err != nil {
		t.Fatalf("%s: %v", apiReferencePath(), err)
	}
	if *updateAPIReference {
		if want != string(raw) {
			if err := os.WriteFile(apiReferencePath(), []byte(want), 0o600); err != nil {
				t.Fatalf("writing %s: %v", apiReferencePath(), err)
			}
		}
		return
	}
	if stale := staleRouteBlocks(string(raw), want); len(stale) > 0 {
		t.Errorf("%s: the route tables of %s do not match the declarations. Run `make api-reference` "+
			"and commit the result; a route's text is changed in its declaration, not in its row",
			apiReferencePath(), strings.Join(stale, ", "))
	}
}

// declaredDocKeys is the payload key ("METHOD path", spelled as the docs spell it) of every
// route the registry declares. A payload entry outside it is one of router.go's legacy routes.
func declaredDocKeys(s *Server) map[string]bool {
	out := make(map[string]bool, s.registry.Len())
	for _, e := range s.registry.Endpoints() {
		out[e.Method+" "+handlers.NormalizeDocPath(e.Path)] = true
	}
	return out
}

// renderRouteBlocks returns md with the body of every block replaced by its group's table.
// It fails on a marker it cannot pair, a block naming no group, a second block for a group,
// and a group with no block: a new group's table needs a place in the narrative, and only a
// person can choose it.
func renderRouteBlocks(md string, payload []handlers.APIEndpoint, declared map[string]bool) (string, error) {
	byGroup := map[string][]handlers.APIEndpoint{}
	for _, e := range payload {
		byGroup[e.Group] = append(byGroup[e.Group], e)
	}
	var out, errs []string
	placed := map[string]bool{}
	open := ""
	for i, line := range strings.Split(md, "\n") {
		if group, ok := routeMarker(line, routeBlockBegin); ok {
			switch {
			case open != "":
				errs = append(errs, fmt.Sprintf("line %d opens a block for %q inside the one for %q", i+1, group, open))
			case byGroup[group] == nil:
				errs = append(errs, fmt.Sprintf("line %d opens a block for %q, which is no docs group", i+1, group))
			case placed[group]:
				errs = append(errs, fmt.Sprintf("line %d opens a second block for %q", i+1, group))
			}
			open, placed[group] = group, true
			out = append(out, line, "")
			out = append(out, routeTable(byGroup[group], declared)...)
			out = append(out, "")
			continue
		}
		if group, ok := routeMarker(line, routeBlockEnd); ok {
			if group != open {
				errs = append(errs, fmt.Sprintf("line %d closes a block for %q, but the open one is %q", i+1, group, open))
			}
			open = ""
			out = append(out, line)
			continue
		}
		if open == "" {
			out = append(out, line)
		}
	}
	if open != "" {
		errs = append(errs, fmt.Sprintf("the block for %q is never closed", open))
	}
	for _, group := range slices.Sorted(maps.Keys(byGroup)) {
		if !placed[group] {
			errs = append(errs, fmt.Sprintf("the docs group %q has no block: put %s%s%s and %s%s%s where its section belongs",
				group, routeBlockBegin, group, routeBlockClose, routeBlockEnd, group, routeBlockClose))
		}
	}
	if len(errs) > 0 {
		return "", errors.New(strings.Join(errs, "; "))
	}
	return strings.Join(out, "\n"), nil
}

// routeMarker reports the group a marker line names.
func routeMarker(line, prefix string) (string, bool) {
	rest, ok := strings.CutPrefix(line, prefix)
	if !ok {
		return "", false
	}
	group, ok := strings.CutSuffix(rest, routeBlockClose)
	return group, ok && group != ""
}

// routeTable renders one group in the payload's order, which is the in-app catalog's.
func routeTable(eps []handlers.APIEndpoint, declared map[string]bool) []string {
	out := make([]string, 0, 2+len(eps))
	out = append(out,
		"| Method | Path | Permission | Parameters | Description |",
		"|--------|------|------------|------------|-------------|")
	for _, e := range eps {
		out = append(out, fmt.Sprintf("| %s | `%s` | %s | %s | %s |",
			e.Method, strings.TrimPrefix(e.Path, "/api/v1"), docPermissionCell(e),
			docParameterCell(e, !declared[e.Method+" "+e.Path]), markdownCell(e.Description)))
	}
	return out
}

var docPermissionCheckRe = regexp.MustCompile(`[a-z_]+:[a-z_*]+`)

// docPermissionCell spells the permission the catalog shows (Permissions.Describe), with
// "or" and "and" for its | and +.
func docPermissionCell(e handlers.APIEndpoint) string {
	p := e.Permission
	switch {
	case p == "":
		p = "—"
	case strings.Contains(p, ":"):
		p = docPermissionCheckRe.ReplaceAllString(p, "`$0`")
		p = strings.ReplaceAll(strings.ReplaceAll(p, " | ", " or "), " + ", " and ")
	}
	if e.InteractiveOnly != "" {
		p += ", interactive session only"
	}
	return strings.ReplaceAll(p, "|", `\|`)
}

// docParameterCell names what a caller sends outside the path, by where it goes, "?" marking
// the optional ones. A legacy route parses its own input, which the cell says: a blank one is
// a declared route that takes no parameters.
func docParameterCell(e handlers.APIEndpoint, legacy bool) string {
	if legacy {
		return "not declared"
	}
	var sources []string
	names := map[string][]string{}
	for _, p := range e.Parameters {
		if p.Source == string(apischema.SourcePath) {
			continue
		}
		name := p.Name
		if p.Optional {
			name += "?"
		}
		if names[p.Source] == nil {
			sources = append(sources, p.Source)
		}
		names[p.Source] = append(names[p.Source], "`"+strings.ReplaceAll(name, "|", `\|`)+"`")
	}
	if len(sources) == 0 {
		return "—"
	}
	parts := make([]string, 0, len(sources))
	for _, src := range sources {
		parts = append(parts, src+": "+strings.Join(names[src], " "))
	}
	return strings.Join(parts, "<br>")
}

// markdownCell renders a description, which is plain text in the catalog, as one table cell
// that reads the same: a pipe would end the cell, and *, _, <, [ and the like would become
// emphasis, a tag or a link. A backticked pair stays code, where only a pipe is escaped.
func markdownCell(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return "—"
	}
	parts := strings.Split(s, "`")
	if len(parts)%2 == 0 { // an unpaired backtick is text
		return escapeMarkdownText(s)
	}
	var b strings.Builder
	for i, part := range parts {
		if i%2 == 1 {
			b.WriteString("`" + strings.ReplaceAll(part, "|", `\|`) + "`")
			continue
		}
		b.WriteString(escapeMarkdownText(part))
	}
	return b.String()
}

// escapeMarkdownText backslash-escapes what markdown would read as syntax. An underscore
// between two letters or digits is left alone: GitHub never reads it as emphasis, and the
// descriptions name snake_case fields on every other line.
func escapeMarkdownText(s string) string {
	r := []rune(s)
	var b strings.Builder
	for i, c := range r {
		switch c {
		case '\\', '`', '*', '[', ']', '<', '>', '|', '~':
			b.WriteRune('\\')
		case '_':
			if i == 0 || i == len(r)-1 || !isWordRune(r[i-1]) || !isWordRune(r[i+1]) {
				b.WriteRune('\\')
			}
		}
		b.WriteRune(c)
	}
	return b.String()
}

func isWordRune(c rune) bool { return unicode.IsLetter(c) || unicode.IsDigit(c) }

// staleRouteBlocks names the groups whose block differs, so the failure says where to look.
func staleRouteBlocks(have, want string) []string {
	h, w := routeBlockBodies(have), routeBlockBodies(want)
	var out []string
	for _, group := range slices.Sorted(maps.Keys(w)) {
		if h[group] != w[group] {
			out = append(out, group)
		}
	}
	return out
}

func routeBlockBodies(md string) map[string]string {
	out := map[string]string{}
	open := ""
	var body []string
	for _, line := range strings.Split(md, "\n") {
		if group, ok := routeMarker(line, routeBlockBegin); ok {
			open, body = group, nil
			continue
		}
		if group, ok := routeMarker(line, routeBlockEnd); ok && group == open {
			out[open], open = strings.Join(body, "\n"), ""
			continue
		}
		if open != "" {
			body = append(body, line)
		}
	}
	return out
}

// TestRenderRouteBlocks holds the renderer's rules: a block's body is replaced and the text
// around it kept, a legacy route says its parameters are not declared, and every marker
// fault is refused rather than rendered around.
func TestRenderRouteBlocks(t *testing.T) {
	t.Parallel()
	payload := []handlers.APIEndpoint{
		{Method: "GET", Path: "/api/v1/things/:id", Group: "Things", Permission: "view:vm | view:container",
			Description: "Read a thing | all of it", Parameters: []handlers.APIParameter{
				{Name: "id", Source: "path"}, {Name: "limit", Source: "query", Optional: true},
			}},
		{Method: "POST", Path: "/api/v1/old", Group: "Old", Permission: "manage:settings", Description: "A legacy route",
			InteractiveOnly: "changes the caller's own credentials"},
	}
	declared := map[string]bool{"GET /api/v1/things/:id": true}
	block := func(group string) string {
		return routeBlockBegin + group + routeBlockClose + "\nstale\n" + routeBlockEnd + group + routeBlockClose
	}

	got, err := renderRouteBlocks("intro\n"+block("Things")+"\nmiddle\n"+block("Old")+"\nend", payload, declared)
	if err != nil {
		t.Fatal(err)
	}
	want := "intro\n" + routeBlockBegin + "Things" + routeBlockClose + "\n\n" +
		"| Method | Path | Permission | Parameters | Description |\n" +
		"|--------|------|------------|------------|-------------|\n" +
		"| GET | `/things/:id` | `view:vm` or `view:container` | query: `limit?` | Read a thing \\| all of it |\n\n" +
		routeBlockEnd + "Things" + routeBlockClose + "\nmiddle\n" + routeBlockBegin + "Old" + routeBlockClose + "\n\n" +
		"| Method | Path | Permission | Parameters | Description |\n" +
		"|--------|------|------------|------------|-------------|\n" +
		"| POST | `/old` | `manage:settings`, interactive session only | not declared | A legacy route |\n\n" +
		routeBlockEnd + "Old" + routeBlockClose + "\nend"
	if got != want {
		t.Errorf("rendered:\n%s\nwant:\n%s", got, want)
	}

	for _, tt := range []struct{ name, md, wantErr string }{
		{"a group with no block", block("Things"), `"Old" has no block`},
		{"a block naming no group", block("Things") + "\n" + block("Old") + "\n" + block("Gone"), `"Gone", which is no docs group`},
		{"a second block", block("Things") + "\n" + block("Old") + "\n" + block("Old"), `second block for "Old"`},
		{"a block never closed", block("Things") + "\n" + routeBlockBegin + "Old" + routeBlockClose, `"Old" is never closed`},
		{"a block closed by another group's end", block("Things") + "\n" + routeBlockBegin + "Old" + routeBlockClose + "\n" +
			routeBlockEnd + "Things" + routeBlockClose, `closes a block for "Things", but the open one is "Old"`},
	} {
		if _, err := renderRouteBlocks(tt.md, payload, declared); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
			t.Errorf("%s: error = %v, want one containing %q", tt.name, err, tt.wantErr)
		}
	}
}

func TestMarkdownCell(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ in, want string }{
		{"", "—"},
		{"answers {\"configured\": true|false}", `answers {"configured": true\|false}`},
		{"as mapping=<mapping_id>", `as mapping=\<mapping_id\>`},
		{"every keep-* count, and the ups_* metrics", `every keep-\* count, and the ups\_\* metrics`},
		{"reads as ********** here", `reads as \*\*\*\*\*\*\*\*\*\* here`},
		{"names cluster_id and _private_", `names cluster_id and \_private\_`},
		{"node=<node>[,path=<port>]", `node=\<node\>\[,path=\<port\>\]`},
		{"the `data|x` field, and a ~ tilde", "the `data\\|x` field, and a \\~ tilde"},
		{"an unpaired ` tick", "an unpaired \\` tick"},
		{"one\nline\t only", "one line only"},
	} {
		if got := markdownCell(tt.in); got != tt.want {
			t.Errorf("markdownCell(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
