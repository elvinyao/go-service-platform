package workflow

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	runtimeconfig "github.com/elvinyao/go-service-platform/pkg/config"
	"github.com/elvinyao/go-service-platform/pkg/ruleengine"
)

func runCheck(t *testing.T, rules string, cfg runtimeconfig.RuntimeConfig, event *ruleengine.Message) (string, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rules.yaml")
	if err := os.WriteFile(path, []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := Check(context.Background(), &out, "", path, cfg, event)
	return out.String(), err
}

const checkRules = `
rules:
  - id: greet
    conditions: [{field: type, op: eq, value: message}]
    actions:
      - {id: reply, executor: log, params: {template: "hi {{.UserID}}"}}
      - {executor: http, params: {url: "http://localhost:1", body_template: '{"who":{{json .Payload.name}}}'}}
  - id: other
    conditions: [{field: content, op: contains, value: bye}]
    actions:
      - {id: reply, executor: log, params: {template: "different"}}
  - id: off
    enabled: false
    actions: [{id: x, executor: log}]
`

func TestCheckReportsRulesAndPreview(t *testing.T) {
	cfg := runtimeconfig.DefaultRuntimeConfig()
	cfg.Adapters.Confluence.Enabled = true
	cfg.Adapters.BadgeDB.Enabled = true
	event := &ruleengine.Message{ID: "1", Type: "message", Content: "hello", UserID: "u1", Payload: map[string]interface{}{"name": "Ann"}}
	out, err := runCheck(t, checkRules, cfg, event)
	if err != nil {
		t.Fatalf("check: %v\n%s", err, out)
	}
	for _, want := range []string{
		"rules from Confluence",
		"YAML rules: 3, enabled: 2",
		`warning: workflow WorkflowEngine: rules "greet" and "other" use action id "reply"`,
		"+ greet matches",
		`- other: conditions[0]: want content contains "bye", got "hello"`,
		"- off: the rule is disabled",
		"1. reply [log]\n     template: hi u1",
		"2. (no id) [http]\n     body_template: {\"who\":\"Ann\"}",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestCheckOutcomes(t *testing.T) {
	cfg := runtimeconfig.DefaultRuntimeConfig()

	out, err := runCheck(t, checkRules, cfg, &ruleengine.Message{Type: "message"})
	if err == nil || !strings.Contains(out, "body_template fails") {
		t.Errorf("a template that cannot render should fail the check: %v\n%s", err, out)
	}
	out, err = runCheck(t, checkRules, cfg, &ruleengine.Message{Type: "unknown"})
	if err != nil || !strings.Contains(out, "no action would run") {
		t.Errorf("no match: %v\n%s", err, out)
	}
	if out, err = runCheck(t, checkRules, cfg, nil); err != nil || strings.Contains(out, "event type=") {
		t.Errorf("without an event: %v\n%s", err, out)
	}

	mattermostRule := "rules: [{id: r, actions: [{executor: mattermost_post, params: {template: hi}}]}]"
	if _, err := runCheck(t, mattermostRule, cfg, nil); err == nil || !strings.Contains(err.Error(), "unregistered executor") {
		t.Errorf("mattermost_post without the input: %v", err)
	}
	cfg.Inputs.Mattermost.Enabled = true
	if _, err := runCheck(t, mattermostRule, cfg, nil); err == nil || !strings.Contains(err.Error(), "MATTERMOST_BOT_TOKEN") {
		t.Errorf("missing token: %v", err)
	}
	cfg.Inputs.Mattermost.Token = "any"
	if _, err := runCheck(t, mattermostRule, cfg, nil); err != nil {
		t.Errorf("mattermost_post with the input: %v", err)
	}
	if err := Check(context.Background(), &bytes.Buffer{}, "missing.yaml", "", cfg, nil); err == nil {
		t.Errorf("a missing engine config should fail")
	}
}
