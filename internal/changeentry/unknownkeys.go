package changeentry

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Unknown keys are warnings, not errors: chagg ignored them so far, and a new
// version must not fail the CI of a repository whose entries it still reads the
// same way.

var unknownKeyPattern = regexp.MustCompile(`^line (\d+): field (.*) not found in type (\S+)$`)

// unknownKeys returns a warning for each key of content that target, a pointer
// to the struct it is read into, has no field for. firstLine is the line of the
// file content starts at. Content that is not valid YAML gives none: reading it
// is an error already.
func unknownKeys(content string, target any, firstLine int) []string {
	decoder := yaml.NewDecoder(bytes.NewReader([]byte(content)))
	decoder.KnownFields(true)
	typeErr, ok := errors.AsType[*yaml.TypeError](decoder.Decode(target))
	if !ok {
		return nil
	}

	fields := make(map[string][]string)
	collectFields(reflect.TypeOf(target), fields)
	var warnings []string
	for _, message := range typeErr.Errors {
		m := unknownKeyPattern.FindStringSubmatch(message)
		if m == nil {
			continue
		}
		line, _ := strconv.Atoi(m[1])
		warning := fmt.Sprintf("line %d: unknown key %q is ignored", line+firstLine-1, m[2])
		known := fields[m[3]]
		if similar := mostSimilar(m[2], known); similar != "" {
			warning += fmt.Sprintf("; did you mean %q?", similar)
		} else {
			warning += "; known keys here: " + strings.Join(known, ", ")
		}
		warnings = append(warnings, warning)
	}
	return warnings
}

// collectFields maps the name of each struct type in t to its YAML keys.
func collectFields(t reflect.Type, fields map[string][]string) {
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice:
		collectFields(t.Elem(), fields)
	case reflect.Struct:
		if _, done := fields[t.String()]; done {
			return
		}
		fields[t.String()] = nil
		for field := range t.Fields() {
			if tag := field.Tag.Get("yaml"); tag != "" {
				key, _, _ := strings.Cut(tag, ",")
				fields[t.String()] = append(fields[t.String()], key)
				collectFields(field.Type, fields)
			}
		}
	}
}

// mostSimilar returns the one of known that key is most likely a typo of, or "".
func mostSimilar(key string, known []string) string {
	best, distance := "", 3
	for _, k := range known {
		if d := editDistance(strings.ToLower(key), k); d < distance && d < len(k) {
			best, distance = k, d
		}
	}
	return best
}

// editDistance counts the letters to add, remove, replace or swap.
func editDistance(a, b string) int {
	rows := make([][]int, len(a)+1)
	for i := range rows {
		rows[i] = make([]int, len(b)+1)
		rows[i][0] = i
	}
	for j := range rows[0] {
		rows[0][j] = j
	}
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			rows[i][j] = min(rows[i-1][j]+1, rows[i][j-1]+1, rows[i-1][j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				rows[i][j] = min(rows[i][j], rows[i-2][j-2]+1)
			}
		}
	}
	return rows[len(a)][len(b)]
}

// EntryWarnings returns what is suspicious in a change entry that is read
// without an error: keys chagg does not know.
func EntryWarnings(content string) []string {
	parts, err := splitFrontMatter(content)
	if err != nil {
		return nil
	}
	return unknownKeys(parts.header, &frontMatter{}, 2)
}

// ConfigWarnings returns the keys of the repo config and the user config that
// chagg does not know, each with its file.
func ConfigWarnings(repoRoot string) ([]string, error) {
	repoPath, hasRepo, err := resolveConfigPath(repoRoot)
	if err != nil {
		return nil, err
	}
	userPath, hasUser, err := resolveUserConfigPath()
	if err != nil {
		return nil, err
	}

	var warnings []string
	read := func(path, label string) error {
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, w := range unknownKeys(string(content), &RawConfig{}, 1) {
			warnings = append(warnings, label+", "+w)
		}
		return nil
	}
	if hasRepo {
		if err := read(repoPath, filepath.Base(repoPath)); err != nil {
			return nil, err
		}
	}
	if hasUser {
		if err := read(userPath, userPath); err != nil {
			return nil, err
		}
	}
	return slices.Clip(warnings), nil
}
