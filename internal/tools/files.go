package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/ramsterr/Wombat/internal/media"
)

const maxFileBytes = 8 << 20

type Read struct{}

// imageMIME reports whether a path is an image the model can look at.
func imageMIME(path string) (string, bool) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png":
		return "image/png", true
	case ".jpg", ".jpeg":
		return "image/jpeg", true
	case ".gif":
		return "image/gif", true
	case ".webp":
		return "image/webp", true
	case ".bmp":
		return "image/bmp", true
	}
	return "", false
}

// readImage hands an image to the model so it can look at it, instead of
// returning the bytes as text. Every image goes through the shared memory-safe
// preparation path: large images are downscaled, and images whose decode would
// not fit on a small machine are refused with a clear error.
func (t *Read) readImage(env *Env, path, mime string) (string, error) {
	prepared, err := media.PreparePath(imageOptions(env), path, mime)
	if err != nil {
		return "", err
	}
	env.AddMedia(Media{Path: prepared.Path, Size: prepared.Size, MIME: prepared.MIME, Name: filepath.Base(path), Note: prepared.Note})
	extra := ""
	if prepared.Note != "" {
		extra = " " + prepared.Note + "."
	}
	return fmt.Sprintf("image: %s (%s, %d bytes). It is attached to this message for you to look at.%s", path, prepared.MIME, prepared.Size, extra), nil
}

type readArgs struct {
	Path     string `json:"path"`
	FilePath string `json:"file_path"`
	Offset   int    `json:"offset"`
	Limit    int    `json:"limit"`
}

func (a *readArgs) normalize() {
	if strings.TrimSpace(a.Path) == "" {
		a.Path = a.FilePath
	}
}

func (t *Read) Name() string  { return "read" }
func (t *Read) Class() string { return "read" }
func (t *Read) Description() string {
	return "Read a text file with line numbers. Use offset/limit for large files. Default reads up to 2000 lines. Images are attached for you to look at; binary files are refused instead of flooding the context."
}
func (t *Read) Schema() map[string]any {
	return obj(map[string]any{
		"path":   desc("file path, absolute or relative to the working directory"),
		"offset": map[string]any{"type": "integer", "description": "1-based starting line"},
		"limit":  map[string]any{"type": "integer", "description": "max lines to read (default 2000)"},
	}, "path")
}

func (t *Read) Run(_ context.Context, raw json.RawMessage, env *Env) (string, error) {
	a, err := decode[readArgs](raw)
	if err != nil {
		return "", fmt.Errorf("bad arguments: %w", err)
	}
	a.normalize()
	if err := env.CheckPath("read", a.Path); err != nil {
		return "", err
	}
	path, err := env.ResolvePath(a.Path)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if st.IsDir() {
		return "", fmt.Errorf("%s is a directory; use glob or grep", a.Path)
	}
	if st.Size() > maxFileBytes {
		return "", fmt.Errorf("file too large (%d bytes)", st.Size())
	}
	if mime, ok := imageMIME(path); ok {
		return t.readImage(env, path, mime)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if isBinaryData(data) {
		return "", fmt.Errorf("%s looks like a binary file (%d bytes, not UTF-8 text); read does not dump it into the context. Use bash with file, xxd, or strings if you need details", a.Path, len(data))
	}
	lines := strings.Split(string(data), "\n")
	total := len(lines)
	offset := a.Offset
	if offset < 1 {
		offset = 1
	}
	limit := a.Limit
	if limit <= 0 {
		limit = 2000
	}
	if limit > 5000 {
		limit = 5000
	}
	if offset > total {
		return fmt.Sprintf("%s: offset %d beyond end of file (%d lines)", a.Path, offset, total), nil
	}
	end := offset + limit - 1
	if end > total {
		end = total
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s (lines %d-%d of %d)\n", a.Path, offset, end, total)
	width := len(fmt.Sprintf("%d", end))
	for i := offset; i <= end; i++ {
		fmt.Fprintf(&b, "%*d| %s\n", width, i, lines[i-1])
	}
	return Truncate(strings.TrimSuffix(b.String(), "\n"), 0, 0, 400*1024), nil
}

// isBinaryData reports whether the bytes look like a binary file. NUL bytes
// and a high share of invalid UTF-8 are the signals; ordinary source files,
// including ones with unicode, pass.
func isBinaryData(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	head := data
	if len(head) > 8192 {
		head = head[:8192]
	}
	if bytes.IndexByte(head, 0) >= 0 {
		return true
	}
	if utf8.Valid(head) {
		return false
	}
	invalid := 0
	control := 0
	for _, b := range head {
		if b < 0x20 && b != '\n' && b != '\r' && b != '\t' && b != '\f' && b != '\b' {
			control++
		}
	}
	for len(head) > 0 {
		_, size := utf8.DecodeRune(head)
		if size == 1 && head[0] >= 0x80 {
			invalid++
		}
		head = head[size:]
	}
	total := len(data)
	if total > 8192 {
		total = 8192
	}
	return control*100/total > 10 || invalid*100/total > 30
}

func truncatedArgsError(tool string, raw json.RawMessage, contentField string) error {
	if bytes.Contains(raw, []byte(`"`+contentField+`"`)) {
		return fmt.Errorf("%s arguments were incomplete: the path is missing. The tool call was probably truncated by the model's output limit. Retry with path first and keep each write under about 8 KB.", tool)
	}
	return fmt.Errorf("%s needs a non-empty path", tool)
}

type Write struct{}

type writeArgs struct {
	Path     string `json:"path"`
	FilePath string `json:"file_path"`
	Content  string `json:"content"`
}

func (a *writeArgs) normalize() {
	if strings.TrimSpace(a.Path) == "" {
		a.Path = a.FilePath
	}
}

func (t *Write) Name() string  { return "write" }
func (t *Write) Class() string { return "write" }
func (t *Write) Description() string {
	return "Write a file, creating it and any parent directories. Overwrites existing content. The permission prompt shows the diff before anything is written."
}
func (t *Write) Schema() map[string]any {
	return obj(map[string]any{
		"path":    desc("file path"),
		"content": desc("full file content"),
	}, "path", "content")
}

func (t *Write) Run(_ context.Context, raw json.RawMessage, env *Env) (string, error) {
	a, err := decode[writeArgs](raw)
	if err != nil {
		if bytes.Contains(raw, []byte(`"content"`)) {
			return "", truncatedArgsError("write", raw, "content")
		}
		return "", fmt.Errorf("bad arguments: %w", err)
	}
	a.normalize()
	if strings.TrimSpace(a.Path) == "" {
		return "", truncatedArgsError("write", raw, "content")
	}
	path, err := env.ResolvePath(a.Path)
	if err != nil {
		return "", err
	}
	var old string
	if err := env.checkPolicy("write", a.Path); err != nil {
		return "", err
	}
	if err := env.checkOldContent(path); err != nil {
		return "", err
	}
	if data, err := os.ReadFile(path); err == nil {
		old = string(data)
	}
	preview := DiffPreview(a.Path, old, a.Content)
	if err := env.CheckPathPreview("write", a.Path, preview); err != nil {
		return "", err
	}
	if err := env.Snapshot("before write", a.Path); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(a.Content), 0o644); err != nil {
		return "", err
	}
	n := 0
	if a.Content != "" {
		n = strings.Count(a.Content, "\n") + 1
	}
	out := fmt.Sprintf("wrote %s (%d lines, %d bytes)", a.Path, n, len(a.Content))
	if w := secretWarning(env, path); w != "" {
		out = w + "\n" + out
	}
	return out, nil
}

type Edit struct{}

type editArgs struct {
	Path       string       `json:"path"`
	FilePath   string       `json:"file_path"`
	OldString  string       `json:"old_string"`
	NewString  string       `json:"new_string"`
	ReplaceAll bool         `json:"replace_all"`
	Edits      []editChange `json:"edits"`
}

type editChange struct {
	OldString string `json:"old_string"`
	NewString string `json:"new_string"`
}

func (a *editArgs) normalize() {
	if strings.TrimSpace(a.Path) == "" {
		a.Path = a.FilePath
	}
}

func (t *Edit) Name() string  { return "edit" }
func (t *Edit) Class() string { return "edit" }
func (t *Edit) Description() string {
	return "Replace text in a file. Use old_string/new_string for one change, or edits[] for several disjoint changes in one call. Every old string must be unique in the original file. Single edits try exact matching, then a line-based match that tolerates CRLF and whitespace differences; edits[] uses exact matching with CRLF normalization. The permission prompt shows the diff."
}
func (t *Edit) Schema() map[string]any {
	return obj(map[string]any{
		"path":        desc("file path"),
		"old_string":  desc("text to replace, with enough context to be unique"),
		"new_string":  desc("replacement text"),
		"replace_all": map[string]any{"type": "boolean", "description": "replace every occurrence"},
		"edits": map[string]any{
			"type":        "array",
			"description": "several disjoint replacements applied to the original file in one call",
			"items": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"old_string": desc("exact text to replace; must be unique in the original file (CRLF is normalized)"),
					"new_string": desc("replacement text"),
				},
				"required": []string{"old_string", "new_string"},
			},
		},
	}, "path")
}

// applyMultiEdits applies several exact, disjoint replacements to the
// original content. Each old string must occur once, and edits may not
// overlap. CRLF is normalized so a multi-line old string written with LF
// still matches a Windows-line-ending file.
func applyMultiEdits(content string, edits []editChange) (string, error) {
	type span struct {
		start       int
		end         int
		replacement string
	}
	spans := make([]span, 0, len(edits))
	for i, edit := range edits {
		if edit.OldString == "" {
			return "", fmt.Errorf("edits[%d].old_string is required", i)
		}
		if edit.OldString == edit.NewString {
			return "", fmt.Errorf("edits[%d] has identical old_string and new_string", i)
		}
		old := edit.OldString
		new := edit.NewString
		if strings.Contains(content, "\r\n") {
			if strings.Contains(old, "\n") && !strings.Contains(old, "\r\n") {
				old = strings.ReplaceAll(old, "\n", "\r\n")
			}
			if strings.Contains(new, "\n") && !strings.Contains(new, "\r\n") {
				new = strings.ReplaceAll(new, "\n", "\r\n")
			}
		}
		count := overlappingCount(content, old)
		if count != 1 {
			return "", fmt.Errorf("edits[%d].old_string matches %d times (including overlapping matches); it must be unique in the original file", i, count)
		}
		start := strings.Index(content, old)
		end := start + len(old)
		for _, other := range spans {
			if start < other.end && end > other.start {
				return "", fmt.Errorf("edits[%d] overlaps another edit", i)
			}
		}
		spans = append(spans, span{start: start, end: end, replacement: new})
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].start > spans[j].start })
	out := content
	for _, span := range spans {
		out = out[:span.start] + span.replacement + out[span.end:]
	}
	return out, nil
}

func (t *Edit) Run(_ context.Context, raw json.RawMessage, env *Env) (string, error) {
	a, err := decode[editArgs](raw)
	if err != nil {
		if bytes.Contains(raw, []byte(`"new_string"`)) {
			return "", truncatedArgsError("edit", raw, "new_string")
		}
		return "", fmt.Errorf("bad arguments: %w", err)
	}
	a.normalize()
	if strings.TrimSpace(a.Path) == "" {
		return "", truncatedArgsError("edit", raw, "new_string")
	}
	if len(a.Edits) == 0 {
		if strings.TrimSpace(a.OldString) == "" {
			return "", fmt.Errorf("old_string or edits is required")
		}
		if a.OldString == a.NewString {
			return "", fmt.Errorf("old_string and new_string are identical")
		}
	}
	if err := env.checkPolicy("edit", a.Path); err != nil {
		return "", err
	}
	path, err := env.ResolvePath(a.Path)
	if err != nil {
		return "", err
	}
	if err := env.checkOldContent(path); err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	updated := string(data)
	count := 0
	fuzzy := false
	if len(a.Edits) > 0 {
		updated, err = applyMultiEdits(string(data), a.Edits)
		count = len(a.Edits)
	} else {
		updated, count, fuzzy, err = replaceTextIn(path, string(data), a.OldString, a.NewString, a.ReplaceAll)
	}
	if err != nil {
		return "", fmt.Errorf("%s: %w", a.Path, err)
	}
	if err := env.CheckPathPreview("edit", a.Path, DiffPreview(a.Path, string(data), updated)); err != nil {
		return "", err
	}
	if err := env.Snapshot("before edit", a.Path); err != nil {
		return "", err
	}
	st, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(updated), st.Mode().Perm()); err != nil {
		return "", err
	}
	out := fmt.Sprintf("edited %s (%d replacement(s))", a.Path, count)
	if fuzzy {
		out += " [matched ignoring whitespace/line endings]"
	}
	if w := secretWarning(env, path); w != "" {
		out = w + "\n" + out
	}
	return out, nil
}
