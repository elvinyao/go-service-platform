package executor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"time"

	"github.com/elvinyao/go-service-platform/pkg/ruleengine"
)

type HTTPExecutor struct {
	client *http.Client
}

func NewHTTPExecutor() *HTTPExecutor {
	return &HTTPExecutor{}
}

// NewHTTPExecutorWithClient creates an executor with an application-owned HTTP client.
func NewHTTPExecutorWithClient(client *http.Client) *HTTPExecutor {
	return &HTTPExecutor{client: client}
}

func (e *HTTPExecutor) Type() string {
	return "http"
}

func (e *HTTPExecutor) Execute(ctx context.Context, msg ruleengine.Message, action ruleengine.Action) error {
	if ctx == nil {
		ctx = context.Background()
	}
	method, _ := action.Params["method"].(string)
	if method == "" {
		method = http.MethodPost
	}

	target, _ := action.Params["url"].(string)
	if target == "" {
		return Permanent(fmt.Errorf("http action requires params.url"))
	}

	body := ""
	if tmpl, _ := action.Params["body_template"].(string); tmpl != "" {
		rendered, err := RenderTemplate(tmpl, msg)
		if err != nil {
			return Permanent(fmt.Errorf("render http body template: %w", err))
		}
		body = rendered
	}

	timeout := 3 * time.Second
	if timeoutMS, ok := action.Params["timeout_ms"]; ok {
		switch v := timeoutMS.(type) {
		case int:
			if v > 0 {
				timeout = time.Duration(v) * time.Millisecond
			}
		case int64:
			if v > 0 {
				timeout = time.Duration(v) * time.Millisecond
			}
		case float64:
			if v > 0 {
				timeout = time.Duration(v) * time.Millisecond
			}
		}
	}

	requestCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(requestCtx, method, target, bytes.NewBufferString(body))
	if err != nil {
		return Permanent(fmt.Errorf("create request: %w", err))
	}

	headers, err := httpHeaders(action)
	if err != nil {
		return Permanent(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}

	client := e.client
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("execute request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}

	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	statusErr := fmt.Errorf("http executor non-2xx status=%d body=%s", resp.StatusCode, string(b))
	if isPermanentHTTPStatus(resp.StatusCode) {
		return Permanent(statusErr)
	}
	return statusErr
}

// isPermanentHTTPStatus reports client errors that a retry cannot fix. Request
// timeouts and rate limits stay retryable.
func isPermanentHTTPStatus(status int) bool {
	if status == http.StatusRequestTimeout || status == http.StatusTooManyRequests {
		return false
	}
	return status >= 400 && status < 500
}

// ValidateAction checks the action's parameters at startup: an absolute http
// or https url, a parsable body_template, a positive timeout_ms, and headers
// whose ${NAME} references name environment variables that are set.
func (e *HTTPExecutor) ValidateAction(action ruleengine.Action) error {
	target, _ := action.Params["url"].(string)
	if target == "" {
		return errors.New("http action requires params.url")
	}
	parsed, err := url.Parse(target)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("http action params.url must be an absolute http or https URL, got %q", target)
	}
	if method, ok := action.Params["method"]; ok {
		if text, _ := method.(string); text == "" {
			return errors.New("http action params.method must be a non-empty string")
		}
	}
	if timeoutMS, ok := action.Params["timeout_ms"]; ok {
		if number, ok := timeoutMS.(int); !ok || number <= 0 {
			if number, ok := timeoutMS.(float64); !ok || number <= 0 {
				return fmt.Errorf("http action params.timeout_ms must be a positive number, got %v", timeoutMS)
			}
		}
	}
	tmpl, _ := action.Params["body_template"].(string)
	if err := ParseTemplate(tmpl); err != nil {
		return fmt.Errorf("http action body_template: %w", err)
	}
	_, err = httpHeaders(action)
	return err
}

// envReference matches ${NAME}; a leading "$" ("$${NAME}") escapes it.
var envReference = regexp.MustCompile(`\$?\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// httpHeaders returns params.headers with ${NAME} references replaced by the
// value of environment variable NAME, so a rule can send a secret without
// writing it into YAML. Only header values are expanded: the URL is not,
// because request errors print it and would leak the secret into logs.
func httpHeaders(action ruleengine.Action) (map[string]string, error) {
	raw, ok := action.Params["headers"]
	if !ok || raw == nil {
		return nil, nil
	}
	headers, ok := raw.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("http action params.headers must be a map, got %T", raw)
	}

	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	sort.Strings(names)

	resolved := make(map[string]string, len(headers))
	for _, name := range names {
		value, err := expandEnvReferences(fmt.Sprintf("%v", headers[name]))
		if err != nil {
			return nil, fmt.Errorf("http action header %s: %w", name, err)
		}
		resolved[name] = value
	}
	return resolved, nil
}

func expandEnvReferences(value string) (string, error) {
	var missing error
	expanded := envReference.ReplaceAllStringFunc(value, func(reference string) string {
		if reference[1] == '$' {
			return reference[1:]
		}
		name := reference[2 : len(reference)-1]
		resolved, ok := os.LookupEnv(name)
		if (!ok || resolved == "") && missing == nil {
			missing = fmt.Errorf("environment variable %s is not set", name)
		}
		return resolved
	})
	if missing != nil {
		return "", missing
	}
	return expanded, nil
}
