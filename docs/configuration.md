# Configuration

The reference runtime uses three strict YAML files. Runtime wiring, rule composition, and rule content are deliberately separate so that operational changes do not require recompiling the service.

## Configuration Layers

Values are resolved in this order:

1. Built-in defaults from Go code.
2. The selected YAML file.
3. Supported environment-variable overrides.

The entry point selects files with:

| Variable | Default |
| --- | --- |
| `RUNTIME_CONFIG` | `config/runtime.yaml` |
| `RULE_ENGINE_CONFIG` | `config/rule-engine.yaml` |
| `WORKFLOW_RULES` | `config/workflow-rules.yaml` |

An explicitly selected file must exist. YAML decoding rejects unknown fields and multiple-document files. Invalid configuration fails startup before the admin server begins accepting traffic.

## Base and Demo Profiles

The base profile is YAML-first and disables business-specific adapters:

```bash
make fake-server
# Run this in another terminal.
make run
```

The full demo profile enables Confluence and BadgeDB:

```bash
make dev
```

The demo profile uses a five-second Confluence refresh interval so local and Compose startup can recover quickly if the fake dependency becomes ready slightly later than the runtime.

The equivalent explicit command is:

```bash
RUNTIME_CONFIG=config/profiles/demo/runtime.yaml \
RULE_ENGINE_CONFIG=config/profiles/demo/rule-engine.yaml \
WORKFLOW_RULES=config/profiles/demo/workflow-rules.yaml \
go run ./cmd/go-service-platform
```

The Mattermost bot profile reads events from a real Mattermost instead of `fake-server`; see [Mattermost Bots](mattermost.md):

```bash
make mattermost-up    # local Mattermost in Docker, provisioned with a bot
make mattermost-bot   # config/profiles/mattermost/*
```

## Runtime Configuration

`config/runtime.yaml` configures the reference application. The repository default is:

```yaml
admin:
  address: "127.0.0.1:18080"
  read_header_timeout: "5s"
  read_timeout: "10s"
  write_timeout: "10s"
  idle_timeout: "120s"

inputs:
  websocket:
    enabled: true
    server_url: "ws://localhost:8093"
    path: "/ws"
    reconnect_interval: "5s"
    ping_interval: "20s"
    read_timeout: "60s"

adapters:
  confluence:
    enabled: false
    api_endpoint: "http://localhost:8090"
    settings_page_id: "settings-page-1"
    refresh_interval: "5m"
    action_executor: "log"
  badgedb:
    enabled: false
    path: "/tmp/go-service-platform-badges.db"
```

### Admin Fields

| Field | Meaning | Validation |
| --- | --- | --- |
| `admin.address` | Admin HTTP listen address | Required `host:port` form |
| `admin.read_header_timeout` | Maximum time to read request headers | Positive Go duration |
| `admin.read_timeout` | Maximum time to read a request | Positive Go duration |
| `admin.write_timeout` | Maximum response write time | Positive Go duration |
| `admin.idle_timeout` | Keep-alive idle timeout | Positive Go duration |

The admin listener is critical. A bind failure stops startup and rolls back services that already started.

### WebSocket Input Fields

| Field | Meaning | Validation when enabled |
| --- | --- | --- |
| `enabled` | Registers and starts the input service | Boolean |
| `server_url` | WebSocket server base URL | Absolute `ws` or `wss` URL |
| `path` | WebSocket endpoint path | Must start with `/` |
| `reconnect_interval` | Delay between reconnect attempts | Positive Go duration |
| `ping_interval` | How often a keep-alive ping is sent (default `20s`) | Go duration; `0s` disables pings |
| `read_timeout` | How long the connection may stay silent, with no event and no pong, before it is dropped and redialed (default `60s`) | Go duration; `0s` disables the check. When set, `ping_interval` must be greater than zero and less than `read_timeout` |

The final local endpoint is `server_url + path`, for example `ws://localhost:8093/ws`.

The heartbeat catches connections that died without a close frame, such as after a network change or a proxy timeout. Without it the input would keep reporting a healthy connection while receiving nothing. A frame that is not a valid event (bad JSON, or a field of the wrong type) is logged, counted in the service's `malformed_messages` metric, and skipped; the connection stays open.

On shutdown the runtime stops this input first, then lets the dispatcher finish the events already queued, and only then stops the remaining services such as BadgeDB, so accepted events can still deliver their actions.

### Mattermost Input Fields

`inputs.mattermost` connects to Mattermost as a bot and registers the `mattermost_post` and `mattermost_reaction` executors. See [Mattermost Bots](mattermost.md) for the message payload.

| Field | Meaning | Validation when enabled |
| --- | --- | --- |
| `enabled` | Registers and starts the bot input | Boolean (default `false`) |
| `server_url` | Mattermost base URL | Absolute `http` or `https` URL |
| `reconnect_interval` | Delay between reconnect attempts (default `5s`) | Positive Go duration |
| `ping_interval` | Keep-alive ping interval (default `20s`) | Positive, less than `read_timeout` |
| `read_timeout` | Silence after which the connection is redialed (default `60s`) | Positive Go duration |

The bot token has no YAML field: set `MATTERMOST_BOT_TOKEN`. Startup fails when the input is enabled without it.

### Demo Adapter Fields

| Field | Meaning | Validation when enabled |
| --- | --- | --- |
| `adapters.confluence.api_endpoint` | Confluence-like HTTP base URL | Absolute `http` or `https` URL |
| `adapters.confluence.settings_page_id` | Settings page identifier | Required |
| `adapters.confluence.refresh_interval` | Refresh interval | Positive Go duration |
| `adapters.confluence.action_executor` | Executor of the action generated for each settings row (default `log`) | Non-empty; must be a registered executor once rows arrive |
| `adapters.badgedb.path` | Demo database identity/path | Required |

Runtime `enabled` values control registration. A disabled provider or executor is not available to the rule pipeline. If filtering disabled providers leaves a workflow with no provider, startup fails instead of silently changing the workflow policy.

The local profiles bind the unauthenticated admin API to loopback. Set `ADMIN_ADDR=:18080` only when an all-interface listener is intentionally required. The container image sets `ADMIN_ADDR=:8080` explicitly because published container ports must be reachable outside the container network namespace.

Each Confluence settings row becomes a rule with one action for `adapters.confluence.action_executor`, carrying the row's `channel_id` and `template` as params. The default `log` writes the rendered template to the log. Set it to `mattermost_post`, together with `inputs.mattermost`, to post each match to the row's channel through the bot. An executor that is not registered fails startup if the first snapshot already has rows; rows that arrive later fail their action instead.

Versions up to v0.1.0 had an `adapters.mattermost` demo adapter that posted through a fake Mattermost. It has been removed, and strict loading now rejects that section: delete it from older runtime files.

## Runtime Environment Overrides

| Variable | Field |
| --- | --- |
| `ADMIN_ADDR` | `admin.address` |
| `ADMIN_READ_HEADER_TIMEOUT` | `admin.read_header_timeout` |
| `ADMIN_READ_TIMEOUT` | `admin.read_timeout` |
| `ADMIN_WRITE_TIMEOUT` | `admin.write_timeout` |
| `ADMIN_IDLE_TIMEOUT` | `admin.idle_timeout` |
| `WEBSOCKET_SERVER_URL` | `inputs.websocket.server_url` |
| `WEBSOCKET_PATH` | `inputs.websocket.path` |
| `MATTERMOST_BOT_URL` | `inputs.mattermost.server_url` |
| `MATTERMOST_BOT_TOKEN` | the bot token for `inputs.mattermost` (environment only) |
| `CONFLUENCE_API_ENDPOINT` | `adapters.confluence.api_endpoint` |
| `CONFLUENCE_SETTINGS_PAGE_ID` | `adapters.confluence.settings_page_id` |
| `BADGEDB_PATH` | `adapters.badgedb.path` |

Logging is configured independently with `LOG_LEVEL`, `LOG_FORMAT`, `LOG_TIME_FORMAT`, `LOG_CALLER_INFO`, and `LOG_OUTPUT`.

## Rule Engine Configuration

`config/rule-engine.yaml` selects providers and composition behavior:

```yaml
workflows:
  - name: WorkflowEngine
    providers:
      - yaml
    mode: single
    pipeline_order:
      - yaml
    action_merge:
      dedup: true
      order: priority

action_merge:
  dedup: true
  order: priority

execution:
  timeout: "10s"
  retry:
    max_attempts: 1
```

The repository profiles also carry a `dispatch` block that controls concurrent event processing, per-key ordering, queue backpressure, and event deduplication; see [Concurrent Dispatch and Deduplication](rule-engine.md#concurrent-dispatch-and-deduplication). Because deduplication is enabled there, sending the same event `id` twice within ten minutes processes it once; change the `id` when resending a test event.

The `execution` block sets the default per-attempt timeout and retry policy for every action; see [Timeouts and Retries](rule-engine.md#timeouts-and-retries). Omitting it means no timeout and a single attempt.

The demo profile adds the `confluence` provider and uses `or` composition. Supported modes are:

- `single`: use one authoritative provider; exactly one provider is required.
- `or`: accept matches from any configured provider.
- `and`: require every configured provider to match.
- `pipeline`: require every provider to match in `pipeline_order`.

Provider names and workflow names must be unique. A `single` workflow must configure exactly one provider. `pipeline_order` must contain every configured provider exactly once when mode is `pipeline`. A rule with an explicit `workflow` must name an existing policy, and its provider must be usable by that policy. The only action order currently supported is `priority`.

Omitted workflow and provider fields receive documented defaults. Explicit empty `workflows: []` or `providers: []` values are configuration errors; they are never silently replaced with defaults.

A workflow-level `action_merge` block overrides the global block. Explicit `dedup: false` disables deduplication for that workflow; an omitted `dedup` value inherits the global setting. Runtime processing requires an exact workflow policy and never silently falls back to the first configured workflow.

The reference runtime recognizes `yaml` and, when enabled by runtime configuration, `confluence`. Applications built with `pkg/pipeline` can register any provider name they own.

## YAML Rules

`config/workflow-rules.yaml` defines local rules:

```yaml
version: "1"
rules:
  - id: yaml_log_aaa
    workflow: WorkflowEngine
    enabled: true
    priority: 100
    conditions:
      - field: type
        op: eq
        value: AAA
    actions:
      - id: log_aaa
        executor: log
        priority: 100
        params:
          level: info
          template: "YAML matched event type={{.Type}} id={{.ID}}"
```

Rule behavior:

- `id` is required and unique within the file.
- `workflow` defaults to `WorkflowEngine` when omitted.
- `enabled` defaults to `true` when omitted.
- Lower numeric priorities run first.
- A rule with no conditions matches every message for its workflow.
- Every rule requires at least one action.
- Every action requires an `executor`.
- An action may set `timeout` and `retry` to override the engine `execution` defaults.
- Conditions support comparison operators and `any` / `all` / `not` groups over the fixed message fields and `payload.<path>` / `metadata.<path>`; see [Conditions](rule-engine.md#conditions).
- Referencing an executor that was not registered fails pipeline startup.

## Checking a Configuration Offline

```bash
make check                                             # or: go-service-platform check
make check EVENT=examples/events/aaa.json              # also dry-run one event
```

`check` reads the same three files and environment variables as the service and applies the same validation, without opening a connection or a port. Variables that hold secrets, such as `MATTERMOST_BOT_TOKEN`, must be set, but any non-empty value will do. Rules that come from Confluence are not checked. The exit status is non-zero on any error.

## Strict Validation Examples

These errors intentionally stop the process:

```text
parse runtime config: field reconnect_intervl not found
inputs.websocket.server_url must use one of these schemes: ws, wss
workflows[0].mode "orr" is invalid
provider yaml rule duplicate-id references unregistered executor custom
```

This fail-fast behavior keeps misspelled or partially wired policies from running with surprising semantics.
