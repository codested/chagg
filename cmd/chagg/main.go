package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"

	"github.com/codested/chagg/internal/changeentry"
	"github.com/codested/chagg/internal/commands"
	"github.com/codested/chagg/internal/version"
	"github.com/urfave/cli/v3"
)

func main() {
	if err := newApp().Run(context.Background(), os.Args); err != nil {
		exitCode := changeentry.ExitCodeGeneral
		if codedErr, ok := errors.AsType[changeentry.CodedError](err); ok {
			exitCode = codedErr.ExitCode()
		}

		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(exitCode)
	}
}

func newApp() *cli.Command {
	app := &cli.Command{
		Name:    "chagg",
		Usage:   "A modern release-note workflow tool",
		Version: version.Full(),
		Flags: []cli.Flag{
			&cli.BoolFlag{
				Name:  "verbose",
				Usage: "Enable verbose logging (key operational steps)",
			},
			&cli.BoolFlag{
				Name:  "debug",
				Usage: "Enable debug logging (detailed internals, implies --verbose)",
			},
			&cli.BoolFlag{
				Name:    "quiet",
				Aliases: []string{"q"},
				Usage:   "Suppress informational messages, only show data output and errors",
			},
		},
		Before: func(ctx context.Context, cmd *cli.Command) (context.Context, error) {
			level := slog.LevelWarn // default: only warnings/errors, no operational noise
			if cmd.Bool("verbose") {
				level = slog.LevelInfo
			}
			if cmd.Bool("debug") {
				level = slog.LevelDebug
			}
			if cmd.Bool("quiet") {
				level = slog.LevelError // suppress warnings too
			}
			// Always replace the default handler so the Go runtime's default
			// (which outputs INFO and above) is never active.
			slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
				Level: level,
			})))
			return ctx, nil
		},
		Commands: []*cli.Command{
			commands.InitCommand(changeentry.NewFileConfigIO()),
			commands.AddCommand(),
			commands.CheckCommand(),
			commands.LogCommand(),
			commands.GenerateCommand(),
			commands.ReleaseCommand(),
			commands.ConfigCommand(changeentry.NewFileConfigIO()),
		},
	}

	// Without an action the library answers an unknown command with its own exit
	// code, 3, which means a conflict here.
	app.Action = func(ctx context.Context, cmd *cli.Command) error {
		if cmd.Args().Present() {
			return unknownCommand(cmd, cmd.Args().First())
		}
		return cli.ShowRootCommandHelp(cmd)
	}
	setUsageErrors(app)
	return app
}

// setUsageErrors makes wrong flags and commands validation errors in cmd and all
// commands below it.
func setUsageErrors(cmd *cli.Command) {
	cmd.OnUsageError = func(_ context.Context, cmd *cli.Command, err error, _ bool) error {
		return changeentry.NewValidationError("", fmt.Sprintf("%v\nRun '%s --help' for the flags and commands.", err, cmd.FullName()))
	}
	cmd.CommandNotFound = func(_ context.Context, cmd *cli.Command, name string) {
		cli.HandleExitCoder(unknownCommand(cmd, name))
	}
	for _, sub := range cmd.Commands {
		setUsageErrors(sub)
	}
}

func unknownCommand(cmd *cli.Command, name string) error {
	return changeentry.NewValidationError("", fmt.Sprintf("unknown command %q\nRun '%s --help' for the flags and commands.", name, cmd.FullName()))
}
