package notifications

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

type teamsConfig struct {
	WebhookURL      string `json:"webhook_url"`
	MessageTemplate string `json:"message_template"`
}

// TeamsDispatcher sends alert notifications via Microsoft Teams webhook.
type TeamsDispatcher struct{}

func (d *TeamsDispatcher) Type() string { return "teams" }

func (d *TeamsDispatcher) Send(ctx context.Context, config json.RawMessage, payload AlertPayload) error {
	var cfg teamsConfig
	if err := json.Unmarshal(config, &cfg); err != nil {
		return fmt.Errorf("parse teams config: %w", err)
	}
	if cfg.WebhookURL == "" {
		return fmt.Errorf("teams config: webhook_url required")
	}

	return postJSON(ctx, cfg.WebhookURL, teamsBody(cfg, payload))
}

// teamsBody is the Teams webhook request.
func teamsBody(cfg teamsConfig, payload AlertPayload) map[string]interface{} {
	text := chatText(cfg.MessageTemplate, payload)

	color := fmt.Sprintf("%06x", severityColor(payload.Severity))

	summary := fmt.Sprintf("%s alert: %s", strings.ToUpper(payload.Severity), payload.RuleName)
	facts := []map[string]interface{}{
		{"name": "Resource", "value": payload.ResourceName},
		{"name": "Severity", "value": strings.ToUpper(payload.Severity)},
	}
	if payload.isNotice() {
		summary = payload.RuleName
	} else {
		facts = append(facts,
			map[string]interface{}{"name": "Metric", "value": payload.Metric},
			map[string]interface{}{"name": "Current Value", "value": fmt.Sprintf("%.2f", payload.CurrentValue)},
			map[string]interface{}{"name": "Threshold", "value": fmt.Sprintf("%s %.2f", payload.Operator, payload.Threshold)},
			map[string]interface{}{"name": "State", "value": payload.State},
		)
	}

	body := map[string]interface{}{
		"@type":      "MessageCard",
		"@context":   "http://schema.org/extensions",
		"themeColor": color,
		"summary":    summary,
		"sections": []map[string]interface{}{
			{
				"activityTitle": fmt.Sprintf("%s %s", severityEmoji(payload.Severity), payload.RuleName),
				"facts":         facts,
				"text":          text,
			},
		},
	}

	return body
}
