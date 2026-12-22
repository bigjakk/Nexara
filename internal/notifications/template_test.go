package notifications

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// TestRuleMessage: a rule's template is the message every channel type
// carries, and {{.Message}} in it is the alert's own message, not "".
func TestRuleMessage(t *testing.T) {
	t.Parallel()
	e := &Engine{logger: slog.New(slog.DiscardHandler)}
	p := AlertPayload{ResourceName: "pve-01", Severity: "warning"}
	const builtIn = "cpu_usage > 90 on pve-01 (current: 95.00)"
	for _, tt := range []struct{ tmpl, want string }{
		{"", ""},
		{"{{.Severity}}: {{.Message}}", "warning: " + builtIn},
		{"{{.NoSuchField}}", builtIn},
		// A stored template past a limit: the alert still goes, with its own message.
		{`{{block "b" .}}x{{end}}`, builtIn},
	} {
		if got := e.ruleMessage(db.AlertRule{MessageTemplate: tt.tmpl}, p, builtIn); got != tt.want {
			t.Errorf("template %q = %q, want %q", tt.tmpl, got, tt.want)
		}
	}
}

// TestWithMessage: the chat channels' text carries the message, bounded and,
// for Telegram's HTML mode, escaped.
func TestWithMessage(t *testing.T) {
	t.Parallel()
	esc := strings.NewReplacer("<", "&lt;").Replace
	for _, tt := range []struct {
		msg  string
		esc  func(string) string
		want string
	}{
		{"", nil, "base\n"},
		{"a <b>", esc, "base\n\na &lt;b>"},
		{strings.Repeat("x", maxChatMessage+5), nil, "base\n\n" + strings.Repeat("x", maxChatMessage) + "…"},
	} {
		if got := withMessage("base\n", AlertPayload{Message: tt.msg}, tt.esc); got != tt.want {
			t.Errorf("withMessage(%.20q) = %.40q, want %.40q", tt.msg, got, tt.want)
		}
	}
}

// Each chat channel's request carries the notification's message, escaped in
// Telegram's HTML mode.
func TestChatBodiesCarryTheMessage(t *testing.T) {
	t.Parallel()
	p := AlertPayload{RuleName: "rule<b>01", Severity: "warning", Message: "disk <full> on linux01"}
	for _, tt := range []struct {
		name string
		body map[string]interface{}
		want string
	}{
		{"slack", slackBody(slackConfig{}, p), "disk <full> on linux01"},
		{"teams", teamsBody(teamsConfig{}, p), "disk <full> on linux01"},
		{"discord", discordBody(discordConfig{}, p), "disk <full> on linux01"},
		{"telegram", telegramBody(telegramConfig{ParseMode: "HTML"}, p), "disk &lt;full&gt; on linux01"},
		{"telegram's rule name", telegramBody(telegramConfig{ParseMode: "HTML"}, p), "rule&lt;b&gt;01"},
	} {
		raw, err := json.Marshal(tt.body)
		if err != nil {
			t.Fatal(err)
		}
		var decoded any
		_ = json.Unmarshal(raw, &decoded)
		if !strings.Contains(fmt.Sprint(decoded), tt.want) {
			t.Errorf("%s body %s does not carry %q", tt.name, raw, tt.want)
		}
	}
}

// A rule's rendered template is the message the engine hands each channel.
func TestDispatchCarriesTheRuleMessage(t *testing.T) {
	t.Parallel()
	sent := make(chan AlertPayload, 1)
	e, _, ch := newDispatchEngine(t, recordingDispatcher{sent: sent})
	rule := db.AlertRule{ID: uuid.New(), Metric: "cpu_usage", Operator: ">", Threshold: 90, MessageTemplate: "{{.Message}}!"}
	e.dispatchToChannel(context.Background(), rule, uuid.New(), ch.ID, 95, "pve-01", "firing", 0)
	select {
	case got := <-sent:
		if want := "cpu_usage > 90 on pve-01 (current: 95.00)!"; got.Message != want {
			t.Errorf("message %q, want %q", got.Message, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("nothing was sent")
	}
}

// Each limit a notification template is held to refuses at save
// (CheckTemplate, where it is a shape) and at render, nested in an if or a
// define too; a plain template passes. The print cases are bounded stand-ins
// for a printf that would build gigabytes.
func TestTemplateLimits(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		tmpl   string
		want   error
		atSave bool
	}{
		{"{{range 3}}{{end}}", errTemplateRange, true},
		{"{{if .Severity}}{{range $i := 5}}x{{end}}{{end}}", errTemplateRange, true},
		{`{{define "a"}}x{{end}}{{template "a"}}`, errTemplateCall, true},
		{`{{block "b" .}}x{{end}}`, errTemplateCall, true},
		{strings.Repeat("x", MaxTemplateLen+1), errTemplateLength, true},
		{`{{printf "%70000d" 1}}`, errTemplateFuncInput, false},
		// Refused before formatting: with its argument missing fmt would not pad.
		{`{{printf "%70000d"}}`, errTemplateFuncInput, false},
		{`{{printf "%*d" 70000 1}}`, errTemplateFuncInput, false},
		{`{{print (printf "%60000d%60000d" 1 2)}}`, errTemplateFuncInput, false},
	} {
		if err := CheckTemplate(tt.tmpl); errors.Is(err, tt.want) != tt.atSave {
			t.Errorf("CheckTemplate(%.40q) = %v, want refused %v", tt.tmpl, err, tt.atSave)
		}
		if _, err := renderTemplate(tt.tmpl, AlertPayload{Severity: "warning"}); !errors.Is(err, tt.want) {
			t.Errorf("renderTemplate(%.40q) = %v, want %v", tt.tmpl, err, tt.want)
		}
	}
	if got, err := renderTemplate(`{{printf "%s on %5s" .Severity "x"}}`, AlertPayload{Severity: "warning"}); err != nil || got != "warning on     x" {
		t.Errorf("a plain printf = %q, %v", got, err)
	}
}

// The builtins that can grow a string are refused before they build anything
// from too much input (errTemplateFuncInput), and a growth that only shows in
// the result is refused there: no string a template holds passes the cap, and
// no call builds more than a small multiple of it. Sizes sit just past the
// cap, so a mutant without the checks allocates kilobytes, not gigabytes.
// Ordinary use still renders as before.
func TestTemplateFuncsBoundWhatTheyBuild(t *testing.T) {
	t.Parallel()
	const x = `{{$x := printf "%30000s" "a"}}`
	p := AlertPayload{RuleName: "rule01", Message: "a <b> & c", CurrentValue: 95.25}
	for _, tt := range []struct {
		name, tmpl, want string
		err              error
	}{
		{"js chain", `{{"\\"` + strings.Repeat(" | js", 17) + `}}`, "", errTemplateFuncOutput},
		{"print with many copies", x + `{{print $x $x $x}}`, "", errTemplateFuncInput},
		{"println with many copies", x + `{{println $x $x $x}}`, "", errTemplateFuncInput},
		{"printf repeating one argument", x + `{{printf "%[1]s%[1]s%[1]s" $x}}`, "", errTemplateFuncInput},
		{"printf with extra arguments", x + `{{printf "" $x $x $x}}`, "", errTemplateFuncInput},
		{"html with many arguments", x + `{{html $x $x $x}}`, "", errTemplateFuncInput},
		{"urlquery with many arguments", x + `{{urlquery $x $x $x}}`, "", errTemplateFuncInput},
		{"html", `{{.Message | html}}`, "a &lt;b&gt; &amp; c", nil},
		{"js and urlquery", `{{js "it's"}} {{urlquery "a b&c"}}`, `it\'s a+b%26c`, nil},
		{"printf", `{{printf "%.1f" .CurrentValue}}`, "95.2", nil},
		{"print", `{{print .RuleName ": " .Message}}`, "rule01: a <b> & c", nil},
	} {
		got, err := renderTemplate(tt.tmpl, p)
		if !errors.Is(err, tt.err) || (tt.err == nil && got != tt.want) {
			t.Errorf("%s: %.40q, %v; want %q, %v", tt.name, got, err, tt.want, tt.err)
		}
	}
}

// A notice, which no rule raised, has no condition: every built-in text shows its name, resource and
// message, and only an alert's shows a threshold. An email keeps the message's lines.
func TestBuiltInTextsShowAConditionOnlyForAnAlert(t *testing.T) {
	t.Parallel()
	alert := AlertPayload{RuleID: "1", RuleName: "rule01", Severity: "warning", State: "fired", Metric: "cpu_usage", Operator: ">", Threshold: 87.25,
		CurrentValue: 91.5, ResourceName: "linux01", Message: "first <b>line\nsecond line"}
	notice := alert
	notice.RuleID = ""
	texts := func(p AlertPayload) map[string]string {
		out := map[string]string{"email": buildEmailBody(p)}
		for name, body := range map[string]any{"slack": slackBody(slackConfig{}, p), "teams": teamsBody(teamsConfig{}, p),
			"discord": discordBody(discordConfig{}, p), "telegram": telegramBody(telegramConfig{}, p)} {
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			out[name] = string(raw)
		}
		return out
	}
	for name, text := range texts(alert) {
		if !strings.Contains(text, "87.25") || !strings.Contains(text, "91.50") {
			t.Errorf("%s: an alert without its condition: %s", name, text)
		}
	}
	for name, text := range texts(notice) {
		for _, want := range []string{"rule01", "linux01", "first ", "second line"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s: a notice without %q: %s", name, want, text)
			}
		}
		for _, not := range []string{"87.25", "91.50", "cpu_usage", "fired", "Alert", " alert"} {
			if strings.Contains(text, not) {
				t.Errorf("%s: a notice with %q: %s", name, not, text)
			}
		}
	}
	if !strings.Contains(buildEmailBody(notice), "first &lt;b&gt;line<br>\nsecond line") {
		t.Error("the email runs the message's lines together, or does not escape it")
	}
}
