package executor

import (
	"strings"
	"testing"

	"github.com/elvinyao/go-service-platform/pkg/ruleengine"
)

func TestRenderTemplateCapture(t *testing.T) {
	msg := ruleengine.Message{
		Content: "!deploy billing-api --env=prod",
		Payload: map[string]interface{}{"number": 42, "nothing": nil},
	}
	cases := map[string]string{
		`{{capture "!deploy\\s+(\\S+)" .Content}}`:                   "billing-api",
		"{{capture `!deploy\\s+(\\S+)` .Content}}":                   "billing-api",
		`{{.Content | capture "--env=(\\S+)"}}`:                      "prod",
		`{{capture "--\\w+" .Content}}`:                              "--env",
		`{{capture "--region=(\\S+)" .Content | default "eu"}}`:      "eu",
		`{{capture "(x)?!deploy" .Content}}`:                         "",
		`{{capture "\\d" .Payload.number}}`:                          "4",
		`{{capture "." .Payload.nothing}}`:                           "",
		`{{json (capture "!deploy\\s+(\\S+)" .Content)}}`:            `"billing-api"`,
		`{{if capture "nope" .Content}}yes{{else}}no{{end}}`:         "no",
		`{{with capture "--env=(\\S+)" .Content}}env {{.}}{{end}}`:   "env prod",
		`{{capture (printf "--%s=(\\S+)" "env") .Content}} computed`: "prod computed",
	}
	for tmpl, want := range cases {
		if err := ParseTemplate(tmpl); err != nil {
			t.Errorf("parse %s: %v", tmpl, err)
		}
		if got, err := RenderTemplate(tmpl, msg); err != nil || got != want {
			t.Errorf("%s = %q, %v; want %q", tmpl, got, err, want)
		}
	}
	if _, err := RenderTemplate(`{{capture "(" .Content}}`, msg); err == nil {
		t.Errorf("an invalid pattern should fail rendering")
	}
}

func TestParseTemplateRejectsInvalidCapturePatterns(t *testing.T) {
	for _, tmpl := range []string{
		`{{capture "(" .Content}}`,
		`{{.Content | capture "("}}`,
		`{{json (capture "(" .Content)}}`,
		`{{if .Content}}a{{else}}{{capture "(" .Content}}{{end}}`,
		`{{range .Payload.x}}{{capture "(" .}}{{end}}`,
		`{{with capture "(" .Content}}x{{end}}`,
		`{{define "t"}}{{capture "(" .}}{{end}}{{template "t" .Content}}`,
		`{{define "t"}}x{{end}}{{template "t" (capture "(" .Content)}}`,
	} {
		if err := ParseTemplate(tmpl); err == nil || !strings.Contains(err.Error(), "capture pattern") {
			t.Errorf("%s: err = %v, want a capture pattern error", tmpl, err)
		}
	}
	if err := ParseTemplate(`{{define "t"}}x{{end}}{{template "t"}}{{json "("}}`); err != nil {
		t.Errorf("only capture patterns are checked: %v", err)
	}
}
