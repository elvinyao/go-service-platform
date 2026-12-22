package workflow

import (
	"context"
	stderrors "errors"
	"fmt"
	"io"

	runtimeconfig "github.com/elvinyao/go-service-platform/pkg/config"
	coreexecutor "github.com/elvinyao/go-service-platform/pkg/executor"
	mmbot "github.com/elvinyao/go-service-platform/pkg/mattermost"
	"github.com/elvinyao/go-service-platform/pkg/pipeline"
	"github.com/elvinyao/go-service-platform/pkg/ruleengine"
)

// Check validates the engine config and YAML rules exactly as startup does,
// without connecting to anything. With an event it also reports which rules
// match, why the others do not, and the actions that would run, rendering
// their templates but executing nothing. The report goes to out.
func Check(ctx context.Context, out io.Writer, configPath, rulesPath string, runtimeCfg runtimeconfig.RuntimeConfig, event *ruleengine.Message) error {
	if runtimeCfg.Adapters.Confluence.Enabled {
		fmt.Fprintln(out, "note: rules from Confluence are fetched at run time and are not checked here")
		runtimeCfg.Adapters.Confluence.Enabled = false
	}
	cfg, err := loadEngineConfig(configPath, runtimeCfg)
	if err != nil {
		return err
	}
	var bot *mmbot.Client
	if runtimeCfg.Inputs.Mattermost.Enabled {
		if bot, err = mmbot.NewClient(runtimeCfg.Inputs.Mattermost.ServerURL, runtimeCfg.Inputs.Mattermost.Token, nil); err != nil {
			return err
		}
	}
	engine, err := pipeline.New(
		cfg,
		[]ruleengine.RuleProvider{ruleengine.NewYAMLProvider("yaml", rulesPath, ruleengine.DefaultWorkflowName)},
		runtimeExecutors(runtimeCfg, nil, bot),
	)
	if err != nil {
		return err
	}
	if err := engine.Start(ctx); err != nil {
		return err
	}
	defer func() { _ = engine.Stop(context.WithoutCancel(ctx)) }()

	snapshot := engine.Snapshot(ctx).Composer
	rules := snapshot.Providers["yaml"].Rules
	enabled := 0
	for _, rule := range rules {
		if rule.Enabled {
			enabled++
		}
	}
	fmt.Fprintf(out, "configuration ok; YAML rules: %d, enabled: %d\n", len(rules), enabled)
	for _, conflict := range ruleengine.ActionIDConflicts(snapshot.Config, snapshot.Providers) {
		fmt.Fprintf(out, "warning: %s\n", conflict)
	}
	if event == nil {
		return nil
	}
	return previewEvent(ctx, out, engine, rules, *event)
}

func previewEvent(ctx context.Context, out io.Writer, engine *pipeline.Engine, rules []ruleengine.Rule, event ruleengine.Message) error {
	fmt.Fprintf(out, "\nevent type=%q id=%q\n", event.Type, event.ID)
	for _, rule := range rules {
		if rule.Workflow != "" && rule.Workflow != ruleengine.DefaultWorkflowName {
			fmt.Fprintf(out, "  - %s: belongs to workflow %s, which the runtime does not run\n", rule.ID, rule.Workflow)
		} else if reason := ruleengine.ExplainMismatch(rule, event); reason != "" {
			fmt.Fprintf(out, "  - %s: %s\n", rule.ID, reason)
		} else {
			fmt.Fprintf(out, "  + %s matches\n", rule.ID)
		}
	}

	plan, err := engine.Plan(ctx, ruleengine.DefaultWorkflowName, event)
	if err != nil {
		return err
	}
	if len(plan.Actions) == 0 {
		fmt.Fprintln(out, "\nno action would run")
		return nil
	}
	fmt.Fprintln(out, "\nactions, in order (not executed):")
	var renderErrors []error
	for i, action := range plan.Actions {
		name := action.ID
		if name == "" {
			name = "(no id)"
		}
		fmt.Fprintf(out, "  %d. %s [%s]\n", i+1, name, action.Executor)
		for _, param := range []string{"template", "body_template"} {
			tmpl, _ := action.Params[param].(string)
			if tmpl == "" {
				continue
			}
			text, err := coreexecutor.RenderTemplate(tmpl, event)
			if err != nil {
				fmt.Fprintf(out, "     %s fails: %v\n", param, err)
				renderErrors = append(renderErrors, fmt.Errorf("action %s: render %s: %w", name, param, err))
				continue
			}
			fmt.Fprintf(out, "     %s: %s\n", param, text)
		}
	}
	return stderrors.Join(renderErrors...)
}
