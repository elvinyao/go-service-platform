package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/elvinyao/go-service-platform/internal/workflow"
	"github.com/elvinyao/go-service-platform/pkg/config"
	"github.com/elvinyao/go-service-platform/pkg/logger"
	"github.com/elvinyao/go-service-platform/pkg/ruleengine"
)

const usage = `Usage:
  go-service-platform                      run the service
  go-service-platform check [-event FILE]  validate the configuration and rules offline

check connects to nothing. With -event it also shows which rules match the JSON
event in FILE ("-" for standard input) and which actions would run.

Both read RUNTIME_CONFIG, RULE_ENGINE_CONFIG and WORKFLOW_RULES, and need the
same environment variables, such as MATTERMOST_BOT_TOKEN; for check, any
non-empty value will do.
`

// usageError is a failure of a command a person ran, reported as plain text
// instead of a log line.
type usageError struct{ err error }

func (e *usageError) Error() string { return e.err.Error() }
func (e *usageError) Unwrap() error { return e.err }

// execute runs the command named by args; no arguments start the service.
func execute(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 0 {
		return run(ctx)
	}
	var err error
	switch args[0] {
	case "check":
		err = check(ctx, args[1:], stdin, stdout)
	case "help", "-h", "-help", "--help":
		_, err = io.WriteString(stdout, usage)
	default:
		err = fmt.Errorf("unknown argument %q; run with -h for usage", args[0])
	}
	if err != nil {
		return &usageError{err: err}
	}
	return nil
}

func check(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := flag.NewFlagSet("check", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	eventPath := flags.String("event", "", "")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err := io.WriteString(stdout, usage)
			return err
		}
		return fmt.Errorf("%w; run with -h for usage", err)
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("unknown argument %q; run with -h for usage", flags.Arg(0))
	}

	// The report is the output; it already includes what startup would log.
	logConfig := logger.DefaultConfig()
	logConfig.Level = "error"
	logConfig.Output = "stderr"
	logger.Configure(logConfig)

	paths := configPathsFromEnv()
	cfg, err := config.LoadRuntimeConfig(paths.runtime)
	if err != nil {
		return fmt.Errorf("load runtime config: %w", err)
	}
	var event *ruleengine.Message
	if *eventPath != "" {
		if event, err = readEvent(*eventPath, stdin, stdout); err != nil {
			return fmt.Errorf("read event: %w", err)
		}
	}
	if err := workflow.Check(ctx, stdout, paths.engine, paths.rules, cfg, event); err != nil {
		return fmt.Errorf("check failed: %w", err)
	}
	return nil
}

// readEvent decodes one event the way the runtime does, and points out fields
// the runtime would ignore.
func readEvent(path string, stdin io.Reader, stdout io.Writer) (*ruleengine.Message, error) {
	var data []byte
	var err error
	if path == "-" {
		data, err = io.ReadAll(stdin)
	} else {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, err
	}
	var event ruleengine.Message
	if err := json.Unmarshal(data, &event); err != nil {
		return nil, err
	}
	strict := json.NewDecoder(bytes.NewReader(data))
	strict.DisallowUnknownFields()
	if err := strict.Decode(new(ruleengine.Message)); err != nil {
		fmt.Fprintf(stdout, "warning: the runtime ignores part of this event: %v (custom data belongs in payload)\n", err)
	}
	return &event, nil
}
