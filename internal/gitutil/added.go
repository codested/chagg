package gitutil

import (
	"cmp"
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
	History          FileHistory
}

// FileHistory has all commits that added a file, and those that removed it
// again. Several added it when it was cherry-picked, or reverted and added
// again. Moves are neither.
type FileHistory struct {
	Added, Removed []string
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
// file with the same name and mostly the same text in the same .changes
// directory, or when its whole module moved. Any other new file is a new
// entry: in doubt, an entry is announced again rather than never.
//
// Paths may be absolute; the returned map is keyed by them. Files git does not
// know are missing from it, as are all files when there is no git history. The
// error says that there is a history but reading it failed.
func FileAddedMetaMany(repoRoot string, paths []string) (map[string]FileMetaResult, error) {
	h := addedHistory{
		root: repoRoot, result: make(map[string]FileMetaResult), at: make(map[string]string),
		removed: make(map[string][]removal),
	}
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
	if err := h.setRemoved(); err != nil {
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

	removed map[string][]removal // by file
}

// removal is a commit that deleted the text blob at a path.
type removal struct{ hash, path, blob string }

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
		if err := h.apply(c, tracked); err != nil {
			return err
		}
	}
	return h.traceMovedDirs(files)
}

// apply takes one commit into account. tracked has the files' paths after the
// commit and gets those before it.
func (h *addedHistory) apply(c commitChanges, tracked map[string][]string) error {
	moves, err := h.movesWithin(c.changes, tracked)
	if err != nil {
		return err
	}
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
		if ch.status == 'D' && !isSource {
			for _, file := range tracked[ch.path] {
				h.removed[file] = append(h.removed[file], removal{c.hash, ch.path, ch.oldBlob})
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
	return nil
}

func (h *addedHistory) add(file, at string, c commitChanges) {
	history := h.result[file].History
	history.Added = append(history.Added, c.hash)
	h.result[file] = FileMetaResult{AddedAt: c.at, AddedCommitHash: c.hash, OriginalFilename: path.Base(at), History: history}
	h.at[file] = at
}

// setRemoved adds the removals to the results. A commit that put the same text
// into another module moved the entry there and did not remove it.
func (h *addedHistory) setRemoved() error {
	var commits []string
	for file, removals := range h.removed {
		if _, ok := h.result[file]; !ok {
			continue
		}
		for _, r := range removals {
			commits = append(commits, r.hash)
		}
	}
	if len(commits) == 0 {
		return nil
	}
	slices.Sort(commits)
	raw, err := runGitInput(h.root, strings.Join(slices.Compact(commits), "\n")+"\n",
		"-c", "log.showRoot=true", "log", "-z", "--no-walk=unsorted", "--stdin", "--raw", "--no-abbrev", "--no-renames",
		"--no-relative", "--no-show-signature", "--no-color", "--format="+commitMarker+"%H %aI",
		"--", ":(top,glob)**/.changes/**")
	if err != nil {
		return fmt.Errorf("read the commits that removed change entries: %w", err)
	}
	type text struct{ hash, name, blob string }
	elsewhere := make(map[text]bool)
	for _, c := range parseRawLog(raw) {
		for _, ch := range c.changes {
			if ch.status == 'A' {
				elsewhere[text{c.hash, path.Base(ch.path), ch.newBlob}] = true
			}
		}
	}
	for file, meta := range h.result {
		for _, r := range h.removed[file] {
			if !elsewhere[text{r.hash, path.Base(r.path), r.blob}] {
				meta.History.Removed = append(meta.History.Removed, r.hash)
			}
		}
		h.result[file] = meta
	}
	return nil
}

// traceMovedDirs goes on with the files whose first commit so far created
// their .changes directory: when that commit moved the whole module there,
// they are older.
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
		sources, err := h.movedDir(key.hash, key.dir)
		if err != nil {
			return err
		}
		for _, file := range created[key] {
			if from, ok := sources[h.at[file]]; ok {
				if older[key.hash] == nil {
					older[key.hash] = make(map[string][]string)
				}
				older[key.hash][from] = append(older[key.hash][from], file)
			}
		}
	}
	for hash, tracked := range older {
		if err := h.trace(hash+"^", tracked); err != nil {
			return err
		}
	}
	return nil
}

// movedDir returns where the files of the .changes directory dir, which the
// commit created, were before it: nothing unless one module that is gone after
// the commit has the most unchanged files in common with it.
func (h *addedHistory) movedDir(hash, dir string) (map[string]string, error) {
	raw, err := RunGit(h.root, "diff-tree", "-r", "-z", "--raw", "--no-abbrev", "--no-renames", "--no-relative",
		"--no-commit-id", hash, "--", ":(top,glob)**/.changes/**")
	if err != nil {
		return nil, fmt.Errorf("read commit %s: %w", hash, err)
	}
	added := make(map[string]change)              // by path inside .changes
	deleted := make(map[string]map[string]change) // by directory, then likewise
	for _, ch := range parseRaw(strings.Split(raw, "\x00")) {
		from := changesDirOf(ch.path)
		inside := strings.TrimPrefix(ch.path, from)
		switch {
		case ch.status == 'A' && from == dir:
			added[inside] = ch
		case ch.status == 'D' && from != dir:
			if deleted[from] == nil {
				deleted[from] = make(map[string]change)
			}
			deleted[from][inside] = ch
		}
	}

	best, most, tie := "", 0, false
	for from, files := range deleted {
		same := 0
		for inside, ch := range files {
			if a, ok := added[inside]; ok && a.newBlob == ch.oldBlob {
				same++
			}
		}
		// Modules may start with the same entry; then their names decide.
		switch order := cmp.Or(cmp.Compare(same, most), cmp.Compare(commonEnd(dir, from), commonEnd(dir, best))); {
		case same == 0:
		case order > 0:
			best, most, tie = from, same, false
		case order == 0:
			tie = true
		}
	}
	if most == 0 || tie {
		return nil, nil
	}
	// The .changes directory of the repository root has no module directory
	// that could be gone.
	gone := []string{hash + ":" + best}
	if module := path.Dir(best); module != "." {
		gone = append(gone, hash+":"+module)
	}
	exist, err := h.exist(gone)
	if err != nil || slices.Contains(exist, true) {
		return nil, err
	}

	var pairs []pair
	for inside, a := range added {
		if from, ok := deleted[best][inside]; ok {
			pairs = append(pairs, pair{add: a, from: from})
		}
	}
	if err := h.rate(pairs); err != nil {
		return nil, err
	}
	sources := make(map[string]string)
	for _, p := range pairs {
		if p.likeness > 0 {
			sources[p.add.path] = p.from.path
		}
	}
	return sources, nil
}

// exist reports for each object, such as "<commit>:<path>", whether it exists.
func (h *addedHistory) exist(objects []string) ([]bool, error) {
	result := make([]bool, len(objects))
	if len(objects) == 0 {
		return result, nil
	}
	out, err := h.catFile("--batch-check=%(objecttype)", objects)
	if err != nil {
		return nil, err
	}
	lines := SplitLines(out)
	if len(lines) != len(objects) {
		return nil, fmt.Errorf("git cat-file: %d answers to %d questions", len(lines), len(objects))
	}
	for i, line := range lines {
		result[i] = line == "tree"
	}
	return result, nil
}

// texts returns the contents of blobs.
func (h *addedHistory) texts(blobs []string) (map[string]string, error) {
	texts := make(map[string]string, len(blobs))
	if len(blobs) == 0 {
		return texts, nil
	}
	out, err := h.catFile("--batch", blobs)
	if err != nil {
		return nil, err
	}
	// "<blob> blob <size>", the content, and a newline each.
	for _, blob := range blobs {
		header, rest, _ := strings.Cut(out, "\n")
		var size int
		if _, err := fmt.Sscanf(header, blob+" blob %d", &size); err != nil || size >= len(rest) {
			return nil, fmt.Errorf("git cat-file: unexpected answer %q", header)
		}
		texts[blob], out = rest[:size], rest[size+1:]
	}
	return texts, nil
}

func (h *addedHistory) catFile(mode string, objects []string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), defaultGitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "cat-file", mode)
	cmd.Dir = h.root
	cmd.Stdin = strings.NewReader(strings.Join(objects, "\n") + "\n")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git cat-file: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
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

// pair is an added file and the change its text may have come from.
type pair struct {
	add, from change
	likeness  float64 // 0: another entry
}

// movesWithin finds the entries the commit moved inside their .changes
// directory, as far as tracked needs them: the new path, and the change at the old one. That one is
// a deletion, or the old name got another text in the same commit.
func (h *addedHistory) movesWithin(changes []change, tracked map[string][]string) (map[string]change, error) {
	wanted := make(map[string]bool) // file names
	for _, ch := range changes {
		if len(tracked[ch.path]) > 0 && changesDirOf(ch.path) != "" {
			wanted[path.Base(ch.path)] = true
		}
	}
	if len(wanted) == 0 {
		return nil, nil
	}

	var adds, froms []change
	for _, ch := range changes {
		switch {
		case !wanted[path.Base(ch.path)]:
		case ch.status == 'A':
			adds = append(adds, ch)
		case ch.status == 'D' || ch.status == 'M':
			froms = append(froms, ch)
		}
	}
	var pairs []pair
	for _, add := range adds {
		for _, from := range froms {
			if path.Base(add.path) == path.Base(from.path) && changesDirOf(add.path) == changesDirOf(from.path) &&
				(from.status == 'D' || from.oldBlob == add.newBlob) {
				pairs = append(pairs, pair{add: add, from: from})
			}
		}
	}
	if err := h.rate(pairs); err != nil {
		return nil, err
	}

	// The surest pairs first, so that they are not taken by others.
	slices.SortStableFunc(pairs, func(a, b pair) int {
		return cmp.Or(
			cmp.Compare(b.likeness, a.likeness),
			cmp.Compare(a.from.status, b.from.status), // 'D' before 'M'
			cmp.Compare(commonEnd(b.add.path, b.from.path), commonEnd(a.add.path, a.from.path)),
		)
	})
	moves := make(map[string]change)
	used := make(map[string]bool)
	for _, p := range pairs {
		if _, found := moves[p.add.path]; !found && !used[p.from.path] && p.likeness > 0 {
			moves[p.add.path] = p.from
			used[p.from.path] = true
		}
	}
	return moves, nil
}

// rate sets how alike the two texts of each pair are.
func (h *addedHistory) rate(pairs []pair) error {
	var blobs []string
	for _, p := range pairs {
		if p.add.newBlob != p.from.oldBlob {
			blobs = append(blobs, p.add.newBlob, p.from.oldBlob)
		}
	}
	slices.Sort(blobs)
	texts, err := h.texts(slices.Compact(blobs))
	if err != nil {
		return err
	}
	for i, p := range pairs {
		if p.add.newBlob == p.from.oldBlob {
			pairs[i].likeness = 2
		} else {
			pairs[i].likeness = likeness(texts[p.add.newBlob], texts[p.from.oldBlob])
		}
	}
	return nil
}

// likeness is the share of lines two entries have in common, without their
// front matter, or 0 when it is less than half.
func likeness(a, b string) float64 {
	as, bs := entryLines(a), entryLines(b)
	longer := max(len(as), len(bs))
	same := 0
	for _, line := range as {
		if i := slices.Index(bs, line); i >= 0 {
			bs = slices.Delete(bs, i, i+1)
			same++
		}
	}
	if same == 0 || 2*same < longer {
		return 0
	}
	return float64(same) / float64(longer)
}

func entryLines(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if front, ok := strings.CutPrefix(text, "---\n"); ok {
		if _, body, ok := strings.Cut(front, "\n---\n"); ok {
			text = body
		}
	}
	var lines []string
	for line := range strings.Lines(text) {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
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
