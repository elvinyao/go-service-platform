package config_test

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/elvinyao/go-service-platform/pkg/config"
	"github.com/elvinyao/go-service-platform/pkg/executor"
	"github.com/elvinyao/go-service-platform/pkg/mattermost"
	"github.com/elvinyao/go-service-platform/pkg/ruleengine"
)

func TestRepositoryProfilesLoadWithExpectedCapabilities(t *testing.T) {
	repositoryRoot := filepath.Join("..", "..")
	tests := []struct {
		name              string
		runtimePath       string
		enginePath        string
		providers         []string
		confluenceEnabled bool
		mattermostEnabled bool
		badgeDBEnabled    bool
		websocketInput    bool
		mattermostInput   bool
	}{
		{
			name:           "base",
			runtimePath:    "config/runtime.yaml",
			enginePath:     "config/rule-engine.yaml",
			providers:      []string{"yaml"},
			websocketInput: true,
		},
		{
			name:              "demo",
			runtimePath:       "config/profiles/demo/runtime.yaml",
			enginePath:        "config/profiles/demo/rule-engine.yaml",
			providers:         []string{"yaml", "confluence"},
			confluenceEnabled: true,
			mattermostEnabled: true,
			badgeDBEnabled:    true,
			websocketInput:    true,
		},
		{
			name:            "mattermost",
			runtimePath:     "config/profiles/mattermost/runtime.yaml",
			enginePath:      "config/profiles/mattermost/rule-engine.yaml",
			providers:       []string{"yaml"},
			mattermostInput: true,
		},
	}

	// The Mattermost profile needs a token, which only ever comes from the environment.
	t.Setenv("MATTERMOST_BOT_TOKEN", "test-token")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runtimeCfg, err := config.LoadRuntimeConfig(filepath.Join(repositoryRoot, tt.runtimePath))
			if err != nil {
				t.Fatalf("load runtime config: %v", err)
			}
			if runtimeCfg.Admin.Address != "127.0.0.1:18080" {
				t.Fatalf("admin address = %q, want 127.0.0.1:18080", runtimeCfg.Admin.Address)
			}
			if runtimeCfg.Adapters.Confluence.Enabled != tt.confluenceEnabled ||
				runtimeCfg.Adapters.Mattermost.Enabled != tt.mattermostEnabled ||
				runtimeCfg.Adapters.BadgeDB.Enabled != tt.badgeDBEnabled {
				t.Fatalf("adapter flags = %+v", runtimeCfg.Adapters)
			}
			if runtimeCfg.Inputs.WebSocket.Enabled != tt.websocketInput || runtimeCfg.Inputs.Mattermost.Enabled != tt.mattermostInput {
				t.Fatalf("input flags: websocket=%v mattermost=%v", runtimeCfg.Inputs.WebSocket.Enabled, runtimeCfg.Inputs.Mattermost.Enabled)
			}

			engineCfg, err := ruleengine.LoadEngineConfig(filepath.Join(repositoryRoot, tt.enginePath))
			if err != nil {
				t.Fatalf("load engine config: %v", err)
			}
			if got := engineCfg.Workflows[0].Providers; !slices.Equal(got, tt.providers) {
				t.Fatalf("providers = %+v, want %+v", got, tt.providers)
			}
		})
	}
}

func TestRepositoryWorkflowRulesLoad(t *testing.T) {
	tests := []struct {
		name      string
		path      string
		executors []string
	}{
		{name: "base", path: "config/workflow-rules.yaml", executors: []string{"log"}},
		{name: "demo", path: "config/profiles/demo/workflow-rules.yaml", executors: []string{"db", "log"}},
		{name: "im-bot example", path: "examples/rules/im-bot.yaml", executors: []string{"log", "reply"}},
		{name: "mattermost", path: "config/profiles/mattermost/workflow-rules.yaml", executors: []string{"log", "mattermost_post", "mattermost_reaction"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			provider := ruleengine.NewYAMLProvider(
				"yaml",
				filepath.Join("..", "..", tt.path),
				ruleengine.DefaultWorkflowName,
			)
			if err := provider.Start(context.Background()); err != nil {
				t.Fatalf("load repository workflow rules: %v", err)
			}

			var executors []string
			for _, rule := range provider.Snapshot(context.Background()).Rules {
				for _, action := range rule.Actions {
					if !slices.Contains(executors, action.Executor) {
						executors = append(executors, action.Executor)
					}
				}
			}
			slices.Sort(executors)
			if !slices.Equal(executors, tt.executors) {
				t.Fatalf("executors = %+v, want %+v", executors, tt.executors)
			}
		})
	}
}

// TestRepositoryRulesPassActionValidation runs the startup parameter checks of
// the built-in executors over every rule file shipped in the repository.
func TestRepositoryRulesPassActionValidation(t *testing.T) {
	validators := map[string]executor.ActionValidator{
		"log":                           executor.NewLogExecutor(),
		"http":                          executor.NewHTTPExecutor(),
		mattermost.PostExecutorType:     mattermost.NewPostExecutor(nil),
		mattermost.ReactionExecutorType: mattermost.NewReactionExecutor(nil),
	}
	paths, err := filepath.Glob(filepath.Join("..", "..", "examples", "rules", "*.yaml"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("find example rules: %v (%d files)", err, len(paths))
	}
	paths = append(paths,
		filepath.Join("..", "..", "config", "workflow-rules.yaml"),
		filepath.Join("..", "..", "config", "profiles", "demo", "workflow-rules.yaml"),
		filepath.Join("..", "..", "config", "profiles", "mattermost", "workflow-rules.yaml"),
	)

	validated := 0
	for _, path := range paths {
		provider := ruleengine.NewYAMLProvider("yaml", path, ruleengine.DefaultWorkflowName)
		if err := provider.Start(context.Background()); err != nil {
			t.Fatalf("load %s: %v", path, err)
		}
		for _, rule := range provider.Snapshot(context.Background()).Rules {
			for _, action := range rule.Actions {
				validator, ok := validators[action.Executor]
				if !ok {
					continue
				}
				if err := validator.ValidateAction(action); err != nil {
					t.Errorf("%s rule %s action %s: %v", path, rule.ID, action.ID, err)
				}
				validated++
			}
		}
	}
	if validated == 0 {
		t.Fatalf("no actions were validated")
	}
}
