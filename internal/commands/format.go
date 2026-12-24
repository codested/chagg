package commands

import (
	"fmt"
	"slices"
	"strings"

	"github.com/codested/chagg/internal/changeentry"
	"github.com/urfave/cli/v3"
)

// parseFormat returns the --format flag, which must be one of formats.
func parseFormat(cmd *cli.Command, formats ...string) (string, error) {
	format := strings.ToLower(strings.TrimSpace(cmd.String("format")))
	if format == "" {
		return formats[0], nil
	}
	if !slices.Contains(formats, format) {
		return "", changeentry.NewValidationError("format",
			fmt.Sprintf("unsupported format %q (use %s)", cmd.String("format"), strings.Join(formats, " or ")))
	}
	return format, nil
}
