package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/elvinyao/go-service-platform/internal/app"
	"github.com/elvinyao/go-service-platform/pkg/config"
	"github.com/elvinyao/go-service-platform/pkg/logger"
)

const (
	appName         = "go-service-platform"
	shutdownTimeout = 30 * time.Second
)

var fatal = func(err error) {
	var problem *usageError
	if errors.As(err, &problem) {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	logger.WithError(err).Fatal("Application failed")
}

type lifecycleApplication interface {
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
}

var newApplication = func(name string, cfg config.RuntimeConfig, ruleConfigPath, rulePath string) lifecycleApplication {
	return app.New(name, cfg, ruleConfigPath, rulePath)
}

// commandArgs is a variable so tests can call main.
var commandArgs = os.Args[1:]

func main() {
	fatalOnError(execute(context.Background(), commandArgs, os.Stdin, os.Stdout))
}

func fatalOnError(err error) {
	if err != nil {
		fatal(err)
	}
}

func run(parent context.Context) error {
	logger.InitFromEnv()

	paths := configPathsFromEnv()
	cfg, err := config.LoadRuntimeConfig(paths.runtime)
	if err != nil {
		return fmt.Errorf("load runtime config: %w", err)
	}

	ctx, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM, syscall.SIGQUIT)
	defer stop()

	application := newApplication(appName, cfg, paths.engine, paths.rules)
	if err := application.Start(ctx); err != nil {
		return fmt.Errorf("start application: %w", err)
	}

	<-ctx.Done()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := application.Stop(shutdownCtx); err != nil {
		return fmt.Errorf("stop application: %w", err)
	}
	return nil
}

type configPaths struct {
	runtime, engine, rules string
}

func configPathsFromEnv() configPaths {
	return configPaths{
		runtime: getenv("RUNTIME_CONFIG", "config/runtime.yaml"),
		engine:  getenv("RULE_ENGINE_CONFIG", "config/rule-engine.yaml"),
		rules:   getenv("WORKFLOW_RULES", "config/workflow-rules.yaml"),
	}
}

func getenv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
