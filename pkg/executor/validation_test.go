package executor

import (
	"net/http"
	"strings"
	"testing"

	"github.com/elvinyao/go-service-platform/pkg/ruleengine"
)

func TestHTTPExecutorValidateAction(t *testing.T) {
	t.Setenv("GSP_TEST_TOKEN", "s3cret")
	valid := func() map[string]interface{} {
		return map[string]interface{}{
			"url":           "https://hooks.example/events",
			"method":        "PUT",
			"timeout_ms":    1500,
			"headers":       map[string]interface{}{"Authorization": "Bearer ${GSP_TEST_TOKEN}"},
			"body_template": `{"id":{{json .ID}}}`,
		}
	}
	if err := NewHTTPExecutor().ValidateAction(ruleengine.Action{Params: valid()}); err != nil {
		t.Fatalf("valid action: %v", err)
	}
	floatTimeout := valid()
	floatTimeout["timeout_ms"] = 2500.0
	if err := NewHTTPExecutor().ValidateAction(ruleengine.Action{Params: floatTimeout}); err != nil {
		t.Fatalf("float timeout: %v", err)
	}

	tests := []struct {
		name   string
		change func(map[string]interface{})
		want   string
	}{
		{"missing url", func(p map[string]interface{}) { delete(p, "url") }, "requires params.url"},
		{"relative url", func(p map[string]interface{}) { p["url"] = "/events" }, "absolute http or https URL"},
		{"other scheme", func(p map[string]interface{}) { p["url"] = "ftp://host/x" }, "absolute http or https URL"},
		{"unparsable url", func(p map[string]interface{}) { p["url"] = "http://[::1" }, "absolute http or https URL"},
		{"empty method", func(p map[string]interface{}) { p["method"] = "" }, "params.method"},
		{"zero timeout", func(p map[string]interface{}) { p["timeout_ms"] = 0 }, "timeout_ms must be a positive number"},
		{"text timeout", func(p map[string]interface{}) { p["timeout_ms"] = "3s" }, "timeout_ms must be a positive number"},
		{"bad body template", func(p map[string]interface{}) { p["body_template"] = "{{json" }, "body_template"},
		{"headers not a map", func(p map[string]interface{}) { p["headers"] = []interface{}{"X-A: b"} }, "params.headers must be a map"},
		{"unset env", func(p map[string]interface{}) {
			p["headers"] = map[string]interface{}{"X-Key": "${GSP_TEST_UNSET_VARIABLE}"}
		}, "header X-Key: environment variable GSP_TEST_UNSET_VARIABLE is not set"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := valid()
			tt.change(params)
			err := NewHTTPExecutor().ValidateAction(ruleengine.Action{Params: params})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestHTTPExecutorExpandsEnvironmentInHeaders(t *testing.T) {
	t.Setenv("GSP_TEST_TOKEN", "s3cret")
	t.Setenv("GSP_TEST_EMPTY", "")

	var got http.Header
	client := &http.Client{Transport: executorRoundTripFunc(func(request *http.Request) (*http.Response, error) {
		got = request.Header.Clone()
		return executorHTTPResponse(request, http.StatusOK, ""), nil
	})}
	executor := NewHTTPExecutorWithClient(client)

	err := executor.Execute(nil, ruleengine.Message{}, ruleengine.Action{Params: map[string]interface{}{
		"url": "https://hooks.example/events",
		"headers": map[string]interface{}{
			"Authorization": "Bearer ${GSP_TEST_TOKEN}",
			"X-Literal":     "literal $${GSP_TEST_TOKEN} and $HOME",
			"X-Number":      7,
		},
	}})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if value := got.Get("Authorization"); value != "Bearer s3cret" {
		t.Fatalf("Authorization = %q", value)
	}
	if value := got.Get("X-Literal"); value != "literal ${GSP_TEST_TOKEN} and $HOME" {
		t.Fatalf("X-Literal = %q", value)
	}
	if value := got.Get("X-Number"); value != "7" {
		t.Fatalf("X-Number = %q", value)
	}

	got = nil
	for _, reference := range []string{"${GSP_TEST_EMPTY}", "${GSP_TEST_UNSET_VARIABLE}"} {
		err = executor.Execute(nil, ruleengine.Message{}, ruleengine.Action{Params: map[string]interface{}{
			"url":     "https://hooks.example/events",
			"headers": map[string]interface{}{"Authorization": "Bearer " + reference},
		}})
		if err == nil || !IsPermanent(err) || !strings.Contains(err.Error(), "is not set") {
			t.Fatalf("%s: error = %v, want permanent unset-variable error", reference, err)
		}
		if strings.Contains(err.Error(), "s3cret") {
			t.Fatalf("error leaks another secret: %v", err)
		}
	}
	if got != nil {
		t.Fatalf("request was sent despite an unset variable")
	}

	err = executor.Execute(nil, ruleengine.Message{}, ruleengine.Action{Params: map[string]interface{}{
		"url":     "https://hooks.example/events",
		"headers": "Authorization: x",
	}})
	if err == nil || !IsPermanent(err) {
		t.Fatalf("non-map headers: error = %v, want permanent", err)
	}
}

func TestLogExecutorValidateAction(t *testing.T) {
	if err := NewLogExecutor().ValidateAction(ruleengine.Action{}); err != nil {
		t.Fatalf("empty template: %v", err)
	}
	if err := NewLogExecutor().ValidateAction(ruleengine.Action{Params: map[string]interface{}{
		"template": `{{field "payload.channel.name" | default "dm"}} {{json .Content}}`,
	}}); err != nil {
		t.Fatalf("valid template: %v", err)
	}
	err := NewLogExecutor().ValidateAction(ruleengine.Action{Params: map[string]interface{}{"template": "{{nope .ID}}"}})
	if err == nil || !strings.Contains(err.Error(), "log action template") {
		t.Fatalf("error = %v, want template error", err)
	}
}
