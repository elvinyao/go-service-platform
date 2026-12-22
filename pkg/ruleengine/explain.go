package ruleengine

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// maxExplainedText bounds how much of a message value an explanation quotes.
const maxExplainedText = 80

// ExplainMismatch says why rule does not match msg, naming the first condition
// that fails and the value it saw. It returns "" when the rule matches, and is
// meant for tests and diagnostics rather than the matching path.
func ExplainMismatch(rule Rule, msg Message) string {
	if !rule.Enabled {
		return "the rule is disabled"
	}
	return explainAll("conditions", rule.Conditions, msg)
}

func explainAll(prefix string, conditions []Condition, msg Message) string {
	for i, condition := range conditions {
		if reason := explainCondition(fmt.Sprintf("%s[%d]", prefix, i), condition, msg); reason != "" {
			return reason
		}
	}
	return ""
}

func explainCondition(prefix string, condition Condition, msg Message) string {
	if MatchCondition(condition, msg) {
		return ""
	}
	switch {
	case condition.Not != nil:
		return prefix + ": the condition inside not matched"
	case len(condition.All) > 0:
		return explainAll(prefix+".all", condition.All, msg)
	case len(condition.Any) > 0:
		reasons := make([]string, 0, len(condition.Any))
		for i, nested := range condition.Any {
			reasons = append(reasons, explainCondition(fmt.Sprintf("any[%d]", i), nested, msg))
		}
		return fmt.Sprintf("%s: no alternative matched (%s)", prefix, strings.Join(reasons, "; "))
	}

	wanted := condition.Field + " " + condition.Op
	if condition.Op != OpExists && condition.Op != OpNotExists {
		wanted += " " + explainValue(condition.Value)
	}
	actual, ok := msg.Field(condition.Field)
	if !ok {
		return fmt.Sprintf("%s: want %s, but the event has no %s", prefix, wanted, condition.Field)
	}
	return fmt.Sprintf("%s: want %s, got %s", prefix, wanted, explainValue(actual))
}

func explainValue(value interface{}) string {
	text, isText := value.(string)
	if !isText {
		text = fmt.Sprintf("%v", value)
	}
	if runes := []rune(text); len(runes) > maxExplainedText {
		text = string(runes[:maxExplainedText]) + "..."
	}
	if isText {
		return fmt.Sprintf("%q", text)
	}
	return text
}

// ActionIDConflicts describes actions that deduplication would drop by
// mistake: different actions that share an ID in one workflow with
// action_merge.dedup enabled. When rules holding them match the same event,
// only the first action runs. Rules that cannot match the same event, because
// both require one field to equal different values, are not reported. ruleSets
// maps provider names to their rules.
func ActionIDConflicts(config EngineConfig, ruleSets map[string]RuleSet) []string {
	type use struct {
		rule    Rule
		content string
	}
	var conflicts []string
	for _, policy := range config.Workflows {
		if !effectiveActionMerge(config, policy).Dedup {
			continue
		}
		uses := make(map[string][]use)
		for _, providerName := range providerOrder(policy) {
			for _, rule := range filterRulesByWorkflow(ruleSets[providerName].Rules, policy.Name) {
				if !rule.Enabled {
					continue
				}
				for _, action := range rule.Actions {
					if action.ID != "" {
						uses[action.ID] = append(uses[action.ID], use{rule: rule, content: actionContentKey(action)})
					}
				}
			}
		}
		// One pair is enough to report an ID.
		report := func(id string) {
			for i, second := range uses[id] {
				for _, first := range uses[id][:i] {
					if first.content == second.content || neverMatchTogether(first.rule, second.rule) {
						continue
					}
					where := fmt.Sprintf("rules %q and %q use", first.rule.ID, second.rule.ID)
					if first.rule.ID == second.rule.ID {
						where = fmt.Sprintf("rule %q uses", first.rule.ID)
					}
					conflicts = append(conflicts, fmt.Sprintf(
						"workflow %s: %s action id %q for different actions; when both apply to an event, only the first one runs",
						policy.Name, where, id,
					))
					return
				}
			}
		}
		for id := range uses {
			report(id)
		}
	}
	sort.Strings(conflicts)
	return conflicts
}

// neverMatchTogether reports whether two rules obviously exclude each other:
// both require one field to equal different values.
func neverMatchTogether(a, b Rule) bool {
	for _, left := range a.Conditions {
		for _, right := range b.Conditions {
			if left.Op == OpEq && right.Op == OpEq && left.Field == right.Field &&
				!valuesEqual(left.Value, right.Value, left.IgnoreCase || right.IgnoreCase) {
				return true
			}
		}
	}
	return false
}

// effectiveActionMerge returns the merge policy a workflow runs under.
func effectiveActionMerge(config EngineConfig, policy WorkflowPolicy) ActionMergeConfig {
	if policy.ActionMerge.Order == "" {
		return config.ActionMerge
	}
	return policy.ActionMerge
}

// actionContentKey identifies what an action does, ignoring its ID.
func actionContentKey(action Action) string {
	params := "{}"
	if len(action.Params) > 0 {
		if encoded, err := json.Marshal(action.Params); err == nil {
			params = string(encoded)
		} else {
			// YAML allows map keys that JSON does not, such as numbers.
			params = fmt.Sprint(action.Params)
		}
	}
	return action.Executor + "|" + params
}
