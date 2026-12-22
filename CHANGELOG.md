# Changelog

Versions follow [Semantic Versioning](https://semver.org). Before 1.0, a minor version may contain breaking changes; they are listed first.

## 0.2.0

### Breaking

- The demo Mattermost adapter is gone: the `adapters.mattermost` configuration section, the `mattermost` executor, and the variables `MATTERMOST_SERVER_URL`, `MATTERMOST_WS_URL`, `MATTERMOST_API_TOKEN`, and `MATTERMOST_CHANNEL`. A configuration that still has the section fails to load. Use `inputs.mattermost` with `MATTERMOST_BOT_TOKEN`, and the `mattermost_post` and `mattermost_reaction` executors.
- `fake-server` no longer emulates Mattermost (ports 8091 and 8092, flags `-mm-http-port` and `-mm-ws-port`). Use `make mattermost-up`, or `pkg/mattermost/mattermosttest` in tests.
- A condition with `contains`, `not_contains`, `prefix`, `suffix`, or `regex` and no `value` is rejected. It used to be compared with the text `<nil>`.
- The service rejects unknown command-line arguments instead of ignoring them.

### Added

- `go-service-platform check [-event FILE]` (`make check`, `make mattermost-check`): validates the configuration and rules offline, and shows which rules match an event, why the others do not, and what would run.
- `capture` template helper, which reads a value such as a command's argument out of text with a regular expression.
- `pipeline.Engine.Plan`, `ruleengine.ExplainMismatch`, and `ruleengine.ActionIDConflicts`.
- A startup warning when rules use one action ID for different actions, because only the first of them runs when both match.
- `adapters.confluence.action_executor` chooses the executor for Confluence-managed rules.

### Fixed

- `mattermost_post` lost a reply when two actions without distinct IDs answered one event in the same channel: Mattermost took the second post for a retry of the first.
- Action deduplication dropped different actions without an ID when their params contained a map with non-text keys.
- Health reports show the release version (`0.2.0`); they always said `1.0.0`.
- A failed startup names the reason in its final error, not only the service.
- Fatal and panic log lines have the level `fatal` and `panic` instead of `error+4` and `error+8`.
- Regular expressions are no longer recompiled for every message.

## 0.1.0

First tagged release: the rule engine, pipeline, dispatcher, executors, Mattermost bot integration, reference runtime, and examples.
