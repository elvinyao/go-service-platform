package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elvinyao/go-service-platform/pkg/logger"
)

func useRepositoryConfig(t *testing.T, profile string) {
	t.Helper()
	root := filepath.Join("..", "..", "config", profile)
	t.Setenv("RUNTIME_CONFIG", filepath.Join(root, "runtime.yaml"))
	t.Setenv("RULE_ENGINE_CONFIG", filepath.Join(root, "rule-engine.yaml"))
	t.Setenv("WORKFLOW_RULES", filepath.Join(root, "workflow-rules.yaml"))
	t.Cleanup(logger.Init) // check reconfigures the global logger
}

func TestCheckRepositoryProfilesWithSampleEvents(t *testing.T) {
	t.Setenv("MATTERMOST_BOT_TOKEN", "unused")
	for profile, tc := range map[string]struct{ event, want string }{
		"":                    {"aaa.json", "template: YAML matched event type=AAA id=sample-1"},
		"profiles/demo":       {"aaa.json", "rules from Confluence"},
		"profiles/mattermost": {"mattermost-deploy.json", "template: Deploy of `billing-api` requested by @alice"},
	} {
		t.Run(profile, func(t *testing.T) {
			useRepositoryConfig(t, profile)
			var out bytes.Buffer
			event := filepath.Join("..", "..", "examples", "events", tc.event)
			if err := execute(context.Background(), []string{"check", "-event", event}, nil, &out); err != nil {
				t.Fatalf("check: %v\n%s", err, out.String())
			}
			if !strings.Contains(out.String(), tc.want) || strings.Contains(out.String(), "warning") {
				t.Fatalf("output:\n%s\nwant %q and no warning", out.String(), tc.want)
			}
		})
	}
}

func TestCheckReadsEventFromStdinAndFlagsIgnoredFields(t *testing.T) {
	useRepositoryConfig(t, "")
	var out bytes.Buffer
	stdin := strings.NewReader(`{"type":"AAA","channel":"x"}`)
	if err := execute(context.Background(), []string{"check", "-event", "-"}, stdin, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `unknown field "channel"`) || !strings.Contains(out.String(), "+ yaml_log_aaa matches") {
		t.Fatalf("output:\n%s", out.String())
	}
}

func TestExecuteHelp(t *testing.T) {
	for _, args := range [][]string{{"help"}, {"-h"}, {"--help"}, {"check", "-h"}} {
		var out bytes.Buffer
		if err := execute(context.Background(), args, nil, &out); err != nil || !strings.HasPrefix(out.String(), "Usage:") {
			t.Errorf("%v: %v, %q", args, err, out.String())
		}
	}
}

func TestExecuteErrorsArePlainUsageErrors(t *testing.T) {
	useRepositoryConfig(t, "")
	badRules := filepath.Join(t.TempDir(), "rules.yaml")
	if err := os.WriteFile(badRules, []byte("rules: [{id: r, actions: [{executor: nope}]}]"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		args  []string
		env   string
		value string
		stdin string
	}{
		"unknown command": {args: []string{"serve"}},
		"unknown flag":    {args: []string{"check", "-x"}},
		"extra argument":  {args: []string{"check", "extra"}},
		"missing event":   {args: []string{"check", "-event", "missing.json"}},
		"invalid event":   {args: []string{"check", "-event", "-"}, stdin: "{"},
		"missing config":  {args: []string{"check"}, env: "RUNTIME_CONFIG", value: "missing.yaml"},
		"invalid rules":   {args: []string{"check"}, env: "WORKFLOW_RULES", value: badRules},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.env != "" {
				t.Setenv(tc.env, tc.value)
			}
			err := execute(context.Background(), tc.args, strings.NewReader(tc.stdin), &bytes.Buffer{})
			var problem *usageError
			if !errors.As(err, &problem) || errors.Unwrap(problem) == nil {
				t.Fatalf("err = %v, want a usageError", err)
			}
		})
	}
}
