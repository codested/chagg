package gitutil

import (
	"context"
	"fmt"
	"log/slog"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// FileMetaResult is the commit that first added a file, also when the file was
// moved since.
type FileMetaResult struct {
	AddedAt          time.Time
	AddedCommitHash  string
	OriginalFilename string
}

// FileAddedMeta is FileAddedMetaMany for one file. The second return value is
// false when the file has no git history.
func FileAddedMeta(repoRoot, file string) (FileMetaResult, bool, error) {
	added, err := FileAddedMetaMany(repoRoot, []string{file})
	meta, ok := added[file]
	return meta, ok, err
}

// FileAddedMetaMany returns, for each of the change entries at paths, the
// commit that first added it. An entry that moved keeps its first commit, and
// so its release and its ID. It moved when one commit removed it and added a
// file of the same name in the same .changes directory, or when its whole
// .changes directory moved. Any other new file is a new entry: entries are
// short and look alike, so a similar text says nothing.
//
// Paths may be absolute; the returned map is keyed by them. Files git does not
// know are missing from it, as are all files when there is no git history. The
// error says that there is a history but reading it failed.
func FileAddedMetaMany(repoRoot string, paths []string) (map[string]FileMetaResult, error) {
	h := addedHistory{root: repoRoot, result: make(map[string]FileMetaResult), at: make(map[string]string)}
	tracked := make(map[string][]string, len(paths))
	rels := make(map[string]string, len(paths))
	for _, p := range paths {
		if rel, err := filepath.Rel(repoRoot, p); err == nil {
			rel = filepath.ToSlash(rel)
			tracked[rel] = append(tracked[rel], p)
			rels[p] = rel
		}
	}
	if len(tracked) == 0 {
		return h.result, nil
	}
	if _, err := RunGit(repoRoot, "rev-parse", "--quiet", "--verify", "HEAD"); err != nil {
		slog.Debug("no git history", "repoRoot", repoRoot)
		return h.result, nil
	}
	if err := h.trace("HEAD", tracked); err != nil {
		return nil, err
	}

	// macOS may spell an umlaut in a file name differently than git does. Ask
	// git for its spelling of the files not found.
	respelled := make(map[string][]string)
	for p, rel := range rels {
		if _, ok := h.result[p]; ok {
			continue
		}
		out, err := RunGit(repoRoot, "ls-files", "-z", "--", ":(top,literal)"+rel)
		if err != nil {
			return nil, err
		}
		if name := strings.TrimSuffix(out, "\x00"); name != "" && name != rel {
			respelled[name] = append(respelled[name], p)
		}
	}
	if err := h.trace("HEAD", respelled); err != nil {
		return nil, err
	}
	return h.result, nil
}

// addedHistory collects the first commits of files while reading the history
// backwards.
type addedHistory struct {
	root   string
	result map[string]FileMetaResult
	at     map[string]string // where each file in result was at its commit
}

// trace reads the history of rev for the files of today in tracked, keyed by
// their path at rev.
func (h *addedHistory) trace(rev string, tracked map[string][]string) error {
	if len(tracked) == 0 {
		return nil
	}

	var files, specs []string
	for p, fs := range tracked {
		files = append(files, fs...)
		spec := changesDirOf(p)
		if spec == "" {
			spec = p
		}
		specs = append(specs, ":(top,literal)"+spec)
	}
	slices.Sort(specs)

	// Newest commit first and never a commit before its children, on all
	// branches: the last add read is the oldest.
	args := append([]string{
		"-c", "log.showRoot=true", "-c", "log.follow=false", "log", "-z", "--date-order", "--full-history",
		"--raw", "--no-abbrev", "--no-renames", "--no-relative", "--no-show-signature", "--no-color",
		"--format=" + commitMarker + "%H %aI", rev, "--",
	}, slices.Compact(specs)...)
	raw, err := RunGit(h.root, args...)
	if err != nil {
		return fmt.Errorf("read the history of change entries: %w", err)
	}
	for _, c := range parseRawLog(raw) {
		h.apply(c, tracked)
	}
	return h.traceMovedDirs(files)
}

// apply takes one commit into account. tracked has the files' paths after the
// commit and gets those before it.
func (h *addedHistory) apply(c commitChanges, tracked map[string][]string) {
	moves := movesWithin(c.changes)
	movedTo := make(map[string][]string, len(moves))
	for to, from := range moves {
		movedTo[from.path] = append(movedTo[from.path], tracked[to]...)
		// An add read at the new path so far was the same entry's on another
		// branch; the original one is further back.
		delete(tracked, to)
	}

	for _, ch := range c.changes {
		_, isMove := moves[ch.path]
		_, isSource := movedTo[ch.path]
		// A text replaced by a new one while the old text moved away is new too.
		if ch.status == 'A' && !isMove || ch.status != 'D' && isSource {
			for _, file := range tracked[ch.path] {
				h.add(file, ch.path, c)
			}
		}
	}

	for from, files := range movedTo {
		// A file added at the old path after this move is another entry: what
		// happened there before the move is not its history.
		before := files
		for _, file := range tracked[from] {
			if _, added := h.result[file]; !added {
				before = append(before, file)
			}
		}
		tracked[from] = before
	}
}

func (h *addedHistory) add(file, at string, c commitChanges) {
	h.result[file] = FileMetaResult{AddedAt: c.at, AddedCommitHash: c.hash, OriginalFilename: path.Base(at)}
	h.at[file] = at
}

// traceMovedDirs goes on with the files whose first commit so far created
// their .changes directory while another one disappeared: there the directory
// moved, and they are older.
func (h *addedHistory) traceMovedDirs(files []string) error {
	type creation struct{ hash, dir string }
	created := make(map[creation][]string)
	for _, file := range files {
		if dir := changesDirOf(h.at[file]); dir != "" {
			key := creation{h.result[file].AddedCommitHash, dir}
			created[key] = append(created[key], file)
		}
	}

	keys := make([]creation, 0, len(created))
	objects := make([]string, 0, len(created))
	for key := range created {
		keys = append(keys, key)
		objects = append(objects, key.hash+"^:"+key.dir)
	}
	existed, err := h.exist(objects)
	if err != nil {
		return err
	}

	older := make(map[string]map[string][]string) // by commit, then by path before it
	for i, key := range keys {
		if existed[i] {
			continue
		}
		gone, err := h.goneWith(key.hash)
		if err != nil {
			return err
		}
		for _, file := range created[key] {
			from, ok := bestSource(change{path: h.at[file]}, gone, func(change) bool { return true })
			if !ok {
				continue
			}
			if older[key.hash] == nil {
				older[key.hash] = make(map[string][]string)
			}
			older[key.hash][from.path] = append(older[key.hash][from.path], file)
		}
	}
	for hash, tracked := range older {
		if err := h.trace(hash+"^", tracked); err != nil {
			return err
		}
	}
	return nil
}

// goneWith returns the files the commit deleted from .changes directories that
// do not exist after it.
func (h *addedHistory) goneWith(hash string) ([]change, error) {
	raw, err := RunGit(h.root, "diff-tree", "-r", "-z", "--raw", "--no-abbrev", "--no-renames", "--no-relative",
		"--no-commit-id", "--diff-filter=D", hash, "--", ":(top,glob)**/.changes/**")
	if err != nil {
		return nil, fmt.Errorf("read commit %s: %w", hash, err)
	}
	deleted := parseRaw(strings.Split(raw, "\x00"))
	objects := make([]string, len(deleted))
	for i, d := range deleted {
		objects[i] = hash + ":" + changesDirOf(d.path)
	}
	exist, err := h.exist(objects)
	if err != nil {
		return nil, err
	}
	var gone []change
	for i, d := range deleted {
		if !exist[i] {
			gone = append(gone, d)
		}
	}
	return gone, nil
}

// exist reports for each object, such as "<commit>:<path>", whether it exists.
func (h *addedHistory) exist(objects []string) ([]bool, error) {
	result := make([]bool, len(objects))
	if len(objects) == 0 {
		return result, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), defaultGitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "cat-file", "--batch-check=%(objecttype)")
	cmd.Dir = h.root
	cmd.Stdin = strings.NewReader(strings.Join(objects, "\n") + "\n")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git cat-file: %w", err)
	}
	lines := SplitLines(string(out))
	if len(lines) != len(objects) {
		return nil, fmt.Errorf("git cat-file: %d answers to %d questions", len(lines), len(objects))
	}
	for i, line := range lines {
		result[i] = line == "tree"
	}
	return result, nil
}

// change is one changed file of a commit; status is git's, such as 'A'.
type change struct {
	status           byte
	oldBlob, newBlob string
	path             string
}

type commitChanges struct {
	hash    string
	at      time.Time
	changes []change
}

const commitMarker = "commit "

// parseRawLog reads `git log -z --raw` with commitMarker, hash and author date
// as the format.
func parseRawLog(raw string) []commitChanges {
	var commits []commitChanges
	fields := strings.Split(raw, "\x00")
	for i := 0; i < len(fields); i++ {
		header, ok := strings.CutPrefix(fields[i], commitMarker)
		if !ok {
			continue
		}
		hash, date, _ := strings.Cut(header, " ")
		at, err := time.Parse(time.RFC3339, date)
		start := i + 1
		for i+2 < len(fields) && strings.HasPrefix(strings.TrimPrefix(fields[i+1], "\n"), ":") {
			i += 2
		}
		if err == nil {
			commits = append(commits, commitChanges{hash: hash, at: at, changes: parseRaw(fields[start : i+1])})
		}
	}
	return commits
}

// parseRaw reads pairs of ":<mode> <mode> <blob> <blob> <status>" and a path.
func parseRaw(fields []string) []change {
	var changes []change
	for i := 0; i+1 < len(fields); i += 2 {
		info := strings.Fields(fields[i])
		if len(info) == 5 {
			changes = append(changes, change{status: info[4][0], oldBlob: info[2], newBlob: info[3], path: fields[i+1]})
		}
	}
	return changes
}

// movesWithin finds the entries a commit moved inside their .changes
// directory: the new path, and the change at the old one. That one is a
// deletion, or the old name got another text in the same commit.
func movesWithin(changes []change) map[string]change {
	moves := make(map[string]change)
	used := make(map[string]bool)
	// The surest pairs first, so that they are not taken by others.
	for _, fits := range []func(add, from change) bool{
		func(add, from change) bool { return from.status == 'D' && from.oldBlob == add.newBlob },
		func(add, from change) bool { return from.status == 'M' && from.oldBlob == add.newBlob },
		func(_, from change) bool { return from.status == 'D' },
	} {
		for _, add := range changes {
			dir := changesDirOf(add.path)
			if _, found := moves[add.path]; found || add.status != 'A' || dir == "" {
				continue
			}
			from, ok := bestSource(add, changes, func(from change) bool {
				return !used[from.path] && fits(add, from) && changesDirOf(from.path) == dir
			})
			if ok {
				moves[add.path] = from
				used[from.path] = true
			}
		}
	}
	return moves
}

// bestSource returns the allowed change with the same file name as add whose
// path ends most like add's.
func bestSource(add change, from []change, allowed func(change) bool) (change, bool) {
	var best change
	most := 0
	for _, c := range from {
		if n := commonEnd(add.path, c.path); n > most && allowed(c) {
			best, most = c, n
		}
	}
	return best, most > 0
}

// commonEnd counts the last path elements a and b share.
func commonEnd(a, b string) int {
	as, bs := strings.Split(a, "/"), strings.Split(b, "/")
	n := 0
	for n < len(as) && n < len(bs) && as[len(as)-1-n] == bs[len(bs)-1-n] {
		n++
	}
	return n
}

// changesDirOf returns the .changes directory a slash-separated path is in, or
// "" when it is in none.
func changesDirOf(p string) string {
	parts := strings.Split(p, "/")
	for i, part := range parts {
		if part == ".changes" {
			return strings.Join(parts[:i+1], "/")
		}
	}
	return ""
}
