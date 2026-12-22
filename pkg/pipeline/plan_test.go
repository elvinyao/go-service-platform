package pipeline

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/elvinyao/go-service-platform/pkg/executor"
	"github.com/elvinyao/go-service-platform/pkg/logger"
	"github.com/elvinyao/go-service-platform/pkg/ruleengine"
)

type countingExecutor struct{ calls int }

func (e *countingExecutor) Type() string { return "count" }
func (e *countingExecutor) Execute(context.Context, ruleengine.Message, ruleengine.Action) error {
	e.calls++
	return nil
}

func TestEnginePlanDoesNotExecute(t *testing.T) {
	counter := &countingExecutor{}
	rule := func(id, text string) ruleengine.Rule {
		return ruleengine.Rule{ID: id, Enabled: true, Actions: []ruleengine.Action{{
			ID: "reply", Executor: "count", Params: map[string]interface{}{"template": text},
		}}}
	}
	engine, err := New(ruleengine.DefaultEngineConfig(),
		[]ruleengine.RuleProvider{ruleengine.NewStaticProvider("yaml", ruleengine.RuleSet{Rules: []ruleengine.Rule{rule("a", "x"), rule("b", "y")}})},
		[]executor.Executor{counter})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := engine.Plan(ctx, ruleengine.DefaultWorkflowName, ruleengine.Message{}); err == nil {
		t.Fatal("Plan before Start should fail")
	}

	var logs bytes.Buffer
	logger.SetOutput(&logs)
	t.Cleanup(func() { logger.SetOutput(os.Stdout) })
	if err := engine.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = engine.Stop(ctx) }()
	if !strings.Contains(logs.String(), `action id \"reply\" for different actions`) {
		t.Fatalf("Start should warn about the shared action ID, logged: %s", logs.String())
	}

	plan, err := engine.Plan(ctx, ruleengine.DefaultWorkflowName, ruleengine.Message{ID: "m"})
	if err != nil || len(plan.Rules) != 2 || len(plan.Actions) != 1 || counter.calls != 0 {
		t.Fatalf("plan = %+v, %v; calls = %d", plan, err, counter.calls)
	}
}
