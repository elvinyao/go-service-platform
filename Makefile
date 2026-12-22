.PHONY: test test-fake test-race coverage vet vet-fake verify build build-fake run fake-server dev clean mattermost-up mattermost-down mattermost-reset mattermost-bot mattermost-check check compose-smoke

test:
	go test ./...

test-fake:
	cd fake-server && go test ./...

test-race:
	go test -race ./...
	cd fake-server && go test -race ./...

coverage:
	./scripts/check-coverage.sh
	cd fake-server && ../scripts/check-coverage.sh

vet:
	go vet ./...

vet-fake:
	cd fake-server && go vet ./...

verify: test test-fake vet vet-fake build build-fake

build:
	mkdir -p bin
	go build -o bin/go-service-platform ./cmd/go-service-platform

build-fake:
	mkdir -p bin
	cd fake-server && go build -o ../bin/fake-server ./cmd/fake-server

run:
	go run ./cmd/go-service-platform

# Validates the configuration and rules without connecting to anything.
# EVENT=file.json also shows which rules match that event and what would run.
check:
	@go run ./cmd/go-service-platform check $(if $(EVENT),-event $(EVENT))

# The same for the Mattermost bot profile; needs no server or token.
mattermost-check:
	@RUNTIME_CONFIG=config/profiles/mattermost/runtime.yaml \
	RULE_ENGINE_CONFIG=config/profiles/mattermost/rule-engine.yaml \
	WORKFLOW_RULES=config/profiles/mattermost/workflow-rules.yaml \
	MATTERMOST_BOT_TOKEN=unused-by-check \
	go run ./cmd/go-service-platform check $(if $(EVENT),-event $(EVENT))

fake-server:
	cd fake-server && go run ./cmd/fake-server

dev: build-fake
	@set -e; \
	command -v curl >/dev/null 2>&1 || { printf '%s\n' 'make dev requires curl' >&2; exit 1; }; \
	./bin/fake-server & \
	FAKE_PID=$$!; \
	cleanup() { kill $$FAKE_PID 2>/dev/null || true; wait $$FAKE_PID 2>/dev/null || true; }; \
	trap cleanup INT TERM EXIT; \
	attempts=0; \
	until curl -fsS http://localhost:8093/health >/dev/null 2>&1; do \
		kill -0 $$FAKE_PID 2>/dev/null || { wait $$FAKE_PID; exit 1; }; \
		attempts=$$((attempts + 1)); \
		if [ $$attempts -ge 100 ]; then printf '%s\n' 'Fake server readiness timed out' >&2; exit 1; fi; \
		sleep 0.1; \
	done; \
	printf '%s\n' 'Admin API: http://localhost:18080' \
	  'Health: curl -s http://localhost:18080/health' \
	  'Send event: curl -s -X POST http://localhost:8093/api/send -H "Content-Type: application/json" -d '\''{"id":"m1","type":"AAA","content":"hello","user_id":"u1"}'\''' \
	  'Award badge: curl -s -X POST http://localhost:8093/api/send -H "Content-Type: application/json" -d '\''{"id":"b1","type":"BADGE","content":"first badge","user_id":"u1"}'\'''; \
	RUNTIME_CONFIG=config/profiles/demo/runtime.yaml \
	RULE_ENGINE_CONFIG=config/profiles/demo/rule-engine.yaml \
	WORKFLOW_RULES=config/profiles/demo/workflow-rules.yaml \
	go run ./cmd/go-service-platform

# Local Mattermost for bot development (needs Docker). See docs/mattermost.md.
MATTERMOST_COMPOSE = docker compose -f deploy/mattermost/docker-compose.yml

mattermost-up:
	$(MATTERMOST_COMPOSE) up -d
	go run ./deploy/mattermost/provision

mattermost-down:
	$(MATTERMOST_COMPOSE) down

mattermost-reset:
	$(MATTERMOST_COMPOSE) down -v
	rm -f deploy/mattermost/.env

# Builds and runs docker-compose.yml, routes one event, and checks a clean
# shutdown. Stops and removes the containers afterwards.
compose-smoke:
	bash scripts/compose-smoke.sh

mattermost-bot:
	@test -f deploy/mattermost/.env || { printf '%s\n' 'deploy/mattermost/.env is missing; run make mattermost-up first' >&2; exit 1; }
	@set -a; . ./deploy/mattermost/.env; set +a; \
	RUNTIME_CONFIG=config/profiles/mattermost/runtime.yaml \
	RULE_ENGINE_CONFIG=config/profiles/mattermost/rule-engine.yaml \
	WORKFLOW_RULES=config/profiles/mattermost/workflow-rules.yaml \
	go run ./cmd/go-service-platform

clean:
	rm -rf bin
