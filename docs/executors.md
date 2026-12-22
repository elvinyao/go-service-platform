# Executors

Executors perform actions selected by an execution plan. They are small, application-owned capabilities registered with `pkg/pipeline`.

## Interface

```go
type Executor interface {
    Type() string
    Execute(context.Context, ruleengine.Message, ruleengine.Action) error
}
```

Executor types must be non-empty and unique. Both `executor.Registry.Register` and `pipeline.New` reject nil, typed-nil, empty, and duplicate registrations without replacing an existing executor. `pipeline.Engine.Start` rejects enabled provider rules that reference an unregistered type, so wiring mistakes fail before messages are accepted.

An executor that owns a client, connection, or worker can additionally implement:

```go
type Starter interface {
    Start(context.Context) error
}

type Stopper interface {
    Stop(context.Context) error
}
```

These lifecycle interfaces are optional and live in `pkg/pipeline`. Lifecycle-aware executors start after provider preflight. On failure, the engine stops started executors and providers in reverse order. Normal `Engine.Stop` uses the same reverse order and waits for in-flight processing first.

## Registration

```go
engine, err := pipeline.New(
    config,
    providers,
    []executor.Executor{
        executor.NewLogExecutor(),
        executor.NewHTTPExecutor(),
        &PublishExecutor{client: client},
    },
)
```

The lower-level `executor.Registry` is public for applications that need custom orchestration, but most applications should register executors through `pipeline.New`.

## Templates

Built-in executors use Go templates:

```yaml
template: "type={{.Type}} id={{.ID}} content={{.Content}}"
```

Available values are `.ID`, `.Type`, `.Content`, `.UserID`, `.Timestamp`, `.Metadata`, and `.Payload` (for example `{{.Payload.channel.name}}`).

Referencing a map key that is not present, such as `{{.Payload.channel.name}}` on an event without a channel, or a misspelled name such as `{{.Contnet}}`, is an action error instead of the text `<no value>`. Template errors, including invalid syntax, are permanent and never retried.

Helpers:

| Helper | Use |
| --- | --- |
| `json VALUE` | Renders VALUE as JSON. Strings are quoted and escaped, so user text cannot break the body or add fields: `{"text": {{json .Content}}}`. Chat markup such as `<@user>` is not HTML-escaped. |
| `field "PATH"` | Returns the value at a condition path such as `"payload.thread.id"`, or `""` when it is absent. Use it for optional values. |
| `default FALLBACK VALUE` | Returns FALLBACK when VALUE is nil or `""`: `{{field "payload.channel.name" \| default "unknown"}}`. |
| `` capture `PATTERN` VALUE `` | Returns the first group of the regular expression PATTERN in VALUE (the whole match when it has no group), or `""` when it does not match. `` {{capture `!deploy\s+(\S+)` .Content}} `` reads a command's argument. Quote the pattern with backquotes; between double quotes every backslash must be written twice. An invalid pattern fails startup. |

Always use `json` when a template builds JSON from event values. Writing `"{{.Content}}"` produces an invalid body as soon as a message contains a quote or a line break, and lets the sender inject fields.

## Log Executor

```yaml
actions:
  - id: log_event
    executor: log
    priority: 100
    params:
      level: info
      template: "Matched {{.Type}} message {{.ID}}"
```

Supported levels are `debug`, `info`, `warn`, and `error`. An empty template produces a default message. Unknown levels use `info`.

## HTTP Executor

```yaml
actions:
  - id: post_event
    executor: http
    priority: 100
    params:
      method: POST
      url: "http://localhost:9000/events"
      timeout_ms: 3000
      headers:
        X-Source: go-service-platform
        Authorization: "Bearer ${WEBHOOK_TOKEN}"
      body_template: '{"id":{{json .ID}},"type":{{json .Type}},"text":{{json .Content}}}'
```

Behavior:

- `url` is required.
- `method` defaults to `POST`.
- `timeout_ms` defaults to 3000 and accepts positive YAML numeric values.
- `Content-Type` defaults to `application/json` unless supplied.
- Caller-provided headers are preserved.
- In header values, `${NAME}` is replaced by the environment variable `NAME`, so secrets stay out of rule files. Write `$${NAME}` for a literal `${NAME}`; a bare `$NAME` is left as is. An unset or empty variable fails startup, or fails the action as a permanent error when the rule arrives later from a dynamic provider. Only header values are expanded, not `url` or `body_template`: request errors print the URL, so a secret in it would reach the logs.
- Context cancellation and timeout errors are returned.
- Any response outside 200-299 is an action error; up to 1024 bytes of response body are included for diagnosis.

Use `executor.NewHTTPExecutorWithClient(client)` to supply an application-owned `*http.Client` with custom transport, TLS, proxy, tracing, or connection-pool behavior. The action timeout still applies through the request context.

Use a dedicated custom executor when authentication, retries, idempotency, rate limiting, or response parsing is part of the domain contract.

## Custom Executor Example

```go
type PublishExecutor struct {
    client EventPublisher
}

func (e *PublishExecutor) Type() string {
    return "publish"
}

func (e *PublishExecutor) Execute(
    ctx context.Context,
    message ruleengine.Message,
    action ruleengine.Action,
) error {
    topic, _ := action.Params["topic"].(string)
    if topic == "" {
        return fmt.Errorf("publish action requires params.topic")
    }
    return e.client.Publish(ctx, topic, message)
}
```

### Validating Parameters at Startup

An executor can also implement `executor.ActionValidator`:

```go
func (e *PublishExecutor) ValidateAction(action ruleengine.Action) error {
    if topic, _ := action.Params["topic"].(string); topic == "" {
        return errors.New("publish action requires params.topic")
    }
    return nil
}
```

`pipeline.Engine.Start` calls it for every action of every enabled rule and fails startup on the first error, naming the rule and action. A typo in a parameter or a template then stops the process at deploy time instead of failing on the first matching event. Use `executor.ParseTemplate` to check a template without rendering it. The built-in `log`, `http`, `mattermost_post`, and `mattermost_reaction` executors implement it. Keep the checks in `Execute` as well: rules that a provider changes after startup are not validated again.

Keep executors stateless when practical. If an executor owns shared state, make it concurrency-safe because different input callbacks may process messages concurrently.

## Failure Semantics

The pipeline attempts every action in the plan even if an earlier action fails. It then returns one `pipeline.ExecutionError` containing all failures. This is useful for independent notifications, but it is not a transaction.

Each action runs under the engine's timeout and retry policy, described in [Timeouts and Retries](rule-engine.md#timeouts-and-retries). Two things make an executor work well with it:

- Honor the context. The per-attempt timeout is delivered as a context deadline, so an executor that ignores `ctx` cannot be interrupted.
- Mark errors that a retry cannot fix. Wrap them with `executor.Permanent` so the engine stops retrying immediately:

```go
if url == "" {
    return executor.Permanent(errors.New("action requires params.url"))
}
```

The built-in `http` executor treats invalid parameters and `4xx` responses as permanent, except `408` and `429`; network errors and `5xx` responses stay retryable. A panic in an executor is recovered and reported as a permanent failure of that action.

For operations that must be atomic, place the transaction inside one executor or build a domain-specific executor that owns compensation and idempotency.

## Mattermost Executors

`pkg/mattermost` provides `mattermost_post` (post or reply in a thread) and `mattermost_reaction` (add an emoji reaction). The reference runtime registers them when `inputs.mattermost` is enabled. See [Mattermost Bots](mattermost.md#executors).

## Demo Executors

The reference runtime optionally registers `db` from `internal/adapters/badgedb`. It demonstrates an extension point and is intentionally excluded from the public core packages. Enable them with `config/profiles/demo/runtime.yaml` or `make dev`.
