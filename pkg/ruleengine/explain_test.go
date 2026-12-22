package ruleengine

import (
	"strings"
	"testing"
)

func TestExplainMismatch(t *testing.T) {
	msg := Message{Type: "message", Content: "hello", Payload: map[string]interface{}{"count": 3}}
	typeIs := func(value string) Condition { return Condition{Field: "type", Op: OpEq, Value: value} }
	cases := map[string]struct {
		rule Rule
		want string
	}{
		"match":    {Rule{Enabled: true, Conditions: []Condition{typeIs("message")}}, ""},
		"disabled": {Rule{Conditions: []Condition{typeIs("message")}}, "the rule is disabled"},
		"second condition": {
			Rule{Enabled: true, Conditions: []Condition{typeIs("message"), {Field: "payload.count", Op: OpGt, Value: 5}}},
			"conditions[1]: want payload.count gt 5, got 3",
		},
		"absent field": {
			Rule{Enabled: true, Conditions: []Condition{{Field: "payload.thread.id", Op: OpExists}}},
			"conditions[0]: want payload.thread.id exists, but the event has no payload.thread.id",
		},
		"unexpected field": {
			Rule{Enabled: true, Conditions: []Condition{{Field: "content", Op: OpNotExists}}},
			`conditions[0]: want content not_exists, got "hello"`,
		},
		"all": {
			Rule{Enabled: true, Conditions: []Condition{{All: []Condition{typeIs("message"), typeIs("x")}}}},
			`conditions[0].all[1]: want type eq "x", got "message"`,
		},
		"any": {
			Rule{Enabled: true, Conditions: []Condition{{Any: []Condition{typeIs("x"), typeIs("y")}}}},
			`conditions[0]: no alternative matched (any[0]: want type eq "x", got "message"; any[1]: want type eq "y", got "message")`,
		},
		"not": {
			Rule{Enabled: true, Conditions: []Condition{{Not: &Condition{Field: "type", Op: OpEq, Value: "message"}}}},
			"conditions[0]: the condition inside not matched",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := ExplainMismatch(tc.rule, msg); got != tc.want {
				t.Fatalf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestExplainMismatchTruncatesLongText(t *testing.T) {
	rule := Rule{Enabled: true, Conditions: []Condition{{Field: "content", Op: OpEq, Value: "x"}}}
	got := ExplainMismatch(rule, Message{Content: strings.Repeat("世", 500)})
	if !strings.HasSuffix(got, strings.Repeat("世", maxExplainedText)+`..."`) {
		t.Fatalf("got %s", got)
	}
}

func TestActionIDConflicts(t *testing.T) {
	action := func(id, text string) Action {
		return Action{ID: id, Executor: "log", Params: map[string]interface{}{"template": text}}
	}
	rule := func(id string, actions ...Action) Rule { return Rule{ID: id, Enabled: true, Actions: actions} }
	typed := func(id, eventType string, actions ...Action) Rule {
		out := rule(id, actions...)
		out.Conditions = []Condition{{Field: "type", Op: OpEq, Value: eventType}}
		return out
	}
	disabled := rule("off", action("reply", "z"))
	disabled.Enabled = false
	otherWorkflow := rule("elsewhere", action("reply", "z"))
	otherWorkflow.Workflow = "Other"

	cases := map[string]struct {
		rules []Rule
		want  string
	}{
		"different actions": {[]Rule{rule("a", action("reply", "x")), rule("b", action("reply", "y"))}, `rules "a" and "b" use action id "reply"`},
		"reported once":     {[]Rule{rule("a", action("reply", "x")), rule("b", action("reply", "y")), rule("c", action("reply", "z"))}, `rules "a" and "b"`},
		"within one rule":   {[]Rule{rule("a", action("reply", "x"), action("reply", "y"))}, `rule "a" uses action id "reply"`},
		"shared action":     {[]Rule{rule("a", action("reply", "x")), rule("b", action("reply", "x"))}, ""},
		"no id":             {[]Rule{rule("a", action("", "x")), rule("b", action("", "y"))}, ""},
		"exclusive types":   {[]Rule{typed("a", "message", action("reply", "x")), typed("b", "reaction", action("reply", "y"))}, ""},
		"same type":         {[]Rule{typed("a", "message", action("reply", "x")), typed("b", "message", action("reply", "y"))}, `rules "a" and "b"`},
		"exclusive with the first only": {
			[]Rule{typed("a", "message", action("reply", "x")), typed("b", "reaction", action("reply", "y")), typed("c", "reaction", action("reply", "z"))},
			`rules "b" and "c"`,
		},
		"disabled or elsewhere": {[]Rule{rule("a", action("reply", "x")), disabled, otherWorkflow}, ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := ActionIDConflicts(DefaultEngineConfig(), map[string]RuleSet{"yaml": {Rules: tc.rules}})
			if tc.want == "" {
				if len(got) != 0 {
					t.Fatalf("unexpected conflicts: %v", got)
				}
				return
			}
			if len(got) != 1 || !strings.Contains(got[0], tc.want) {
				t.Fatalf("conflicts = %v, want one containing %s", got, tc.want)
			}
		})
	}

	config := DefaultEngineConfig()
	config.ActionMerge.Dedup = false
	config.Workflows[0].ActionMerge.Dedup = false
	if got := ActionIDConflicts(config, map[string]RuleSet{"yaml": {Rules: cases["different actions"].rules}}); len(got) != 0 {
		t.Fatalf("without dedup every action runs, got %v", got)
	}
}

func TestValidateConditionRequiresValueForTextOperators(t *testing.T) {
	for _, op := range []string{OpContains, OpNotContains, OpPrefix, OpSuffix, OpRegex} {
		if err := validateCondition("c", Condition{Field: "content", Op: op}); err == nil || !strings.Contains(err.Error(), "value is required") {
			t.Errorf("%s without a value: %v", op, err)
		}
	}
	if err := validateCondition("c", Condition{Field: "payload.x", Op: OpEq}); err != nil {
		t.Errorf("eq null: %v", err)
	}
}

func TestDedupKeepsDifferentActionsWhoseParamsAreNotJSON(t *testing.T) {
	action := func(text string) Action {
		return Action{Executor: "x", Params: map[string]interface{}{"codes": map[interface{}]interface{}{1: text}}}
	}
	got := mergeActions([]Action{action("a"), action("b"), action("a")}, ActionMergeConfig{Dedup: true, Order: ActionOrderPriority})
	if len(got) != 2 {
		t.Fatalf("got %d actions, want the two different ones", len(got))
	}
}
