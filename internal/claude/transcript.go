// Package claude reads Claude Code session transcripts. Transcripts are JSON lines at
// ~/.claude/projects/<encoded working dir>/<session-id>.jsonl, checked against Claude Code
// 2.1 on macOS.
package claude

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

var nonAlphanumeric = regexp.MustCompile(`[^A-Za-z0-9]`)

var sessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

var commandNoisePrefixes = []string{
	"<command-", "<local-command-", "<system-reminder>", "Caveat: The messages below",
}

const interruptionPrefix = "[Request interrupted"

// ProjectsRoot is where Claude Code keeps transcripts: $CLAUDE_CONFIG_DIR/projects, else
// ~/.claude/projects.
func ProjectsRoot() (string, error) {
	if configDir := os.Getenv("CLAUDE_CONFIG_DIR"); configDir != "" {
		return filepath.Join(configDir, "projects"), nil
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(userHome, ".claude", "projects"), nil
}

// ProjectDir is the folder Claude Code uses for sessions started in workDir: every
// character other than a letter or digit becomes '-'.
func ProjectDir(root, workDir string) string {
	return filepath.Join(root, nonAlphanumeric.ReplaceAllString(workDir, "-"))
}

// IsSessionID reports whether text can be a session id (and is safe in a file name).
func IsSessionID(text string) bool {
	return sessionIDPattern.MatchString(text)
}

// TranscriptPath finds <sessionID>.jsonl, first in workDir's project folder and then in any
// project folder, since a session may have been started somewhere else.
func TranscriptPath(root, workDir, sessionID string) (string, bool) {
	if !IsSessionID(sessionID) {
		return "", false
	}
	if workDir != "" {
		candidate := filepath.Join(ProjectDir(root, workDir), sessionID+".jsonl")
		if fileExists(candidate) {
			return candidate, true
		}
	}
	matches, _ := filepath.Glob(filepath.Join(root, "*", sessionID+".jsonl"))
	if len(matches) > 0 {
		return matches[0], true
	}
	return "", false
}

// Summary is what taskdeck needs from one transcript.
type Summary struct {
	Path          string
	ModTime       time.Time
	Messages      int
	FirstActivity time.Time
	LastActivity  time.Time
	LastAgentText string
	LastAgentAt   time.Time
	LastUserText  string
	PromptTimes   []time.Time
	WaitingOnUser bool
}

// PromptsSince counts prompts the user typed after moment.
func (summary Summary) PromptsSince(moment time.Time) int {
	count := 0
	for _, promptTime := range summary.PromptTimes {
		if promptTime.After(moment) {
			count++
		}
	}
	return count
}

type transcriptEntry struct {
	Type        string    `json:"type"`
	IsMeta      bool      `json:"isMeta"`
	IsSidechain bool      `json:"isSidechain"`
	Timestamp   time.Time `json:"timestamp"`
	Cwd         string    `json:"cwd"`
	Message     struct {
		Content    json.RawMessage `json:"content"`
		StopReason string          `json:"stop_reason"`
	} `json:"message"`
}

type contentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// conversationalEntry is a user or assistant entry reduced to what taskdeck reads.
type conversationalEntry struct {
	entry        transcriptEntry
	text         string
	isToolResult bool
	isNoise      bool
}

// Reader summarises one transcript incrementally: each Update parses only the complete
// lines appended since the last one, so a long session that keeps growing is cheap to
// follow. A file that shrank (rewritten) is read again from the start.
type Reader struct {
	path                string
	summary             Summary
	lastWasFinishedTurn bool
	offset              int64
}

// NewReader starts a reader at the beginning of the transcript.
func NewReader(path string) *Reader {
	return &Reader{path: path, summary: Summary{Path: path}}
}

// Read summarises a whole transcript once.
func Read(path string) (Summary, error) {
	return NewReader(path).Update()
}

// Update reads what was appended and returns the summary. Messages counts every user and
// assistant entry outside side chains, tool calls included, because they fill the context
// as much as prose does. WaitingOnUser is true when the agent's last turn ended (or the
// user interrupted it) and nothing was sent since.
func (reader *Reader) Update() (Summary, error) {
	info, err := os.Stat(reader.path)
	if err != nil {
		return reader.summary, err
	}
	if info.Size() < reader.offset {
		*reader = *NewReader(reader.path)
	}
	if info.Size() > reader.offset {
		consumed, err := readCompleteLines(reader.path, reader.offset, reader.visit)
		reader.offset += consumed
		if err != nil {
			return reader.summary, err
		}
	}
	reader.summary.ModTime = info.ModTime()
	reader.summary.WaitingOnUser = reader.lastWasFinishedTurn
	return reader.summary, nil
}

func (reader *Reader) visit(line []byte) {
	conversational, ok := parseConversationalLine(line)
	if !ok {
		return
	}
	entry := conversational.entry
	summary := &reader.summary
	if conversational.isNoise {
		if strings.HasPrefix(conversational.text, interruptionPrefix) {
			reader.lastWasFinishedTurn = true
		}
		return
	}
	summary.Messages++
	if summary.FirstActivity.IsZero() || entry.Timestamp.Before(summary.FirstActivity) {
		summary.FirstActivity = entry.Timestamp
	}
	if entry.Timestamp.After(summary.LastActivity) {
		summary.LastActivity = entry.Timestamp
	}
	if entry.Type == "assistant" {
		reader.lastWasFinishedTurn = entry.Message.StopReason == "end_turn" ||
			entry.Message.StopReason == "stop_sequence"
		if conversational.text != "" {
			summary.LastAgentText = conversational.text
			summary.LastAgentAt = entry.Timestamp
		}
		return
	}
	reader.lastWasFinishedTurn = false
	if !conversational.isToolResult && conversational.text != "" {
		summary.LastUserText = conversational.text
		summary.PromptTimes = append(summary.PromptTimes, entry.Timestamp)
	}
}

// Tail renders the last count prose messages as "user: …" and "assistant: …" lines,
// each flattened to one line of at most 500 characters.
func Tail(path string, count int) ([]string, error) {
	var lines []string
	err := eachConversationalEntry(path, func(conversational conversationalEntry) {
		if conversational.isNoise || conversational.isToolResult || conversational.text == "" {
			return
		}
		flattened := strings.Join(strings.Fields(conversational.text), " ")
		if runes := []rune(flattened); len(runes) > 500 {
			flattened = string(runes[:499]) + "…"
		}
		lines = append(lines, conversational.entry.Type+": "+flattened)
		if len(lines) > count {
			lines = lines[1:]
		}
	})
	return lines, err
}

// eachConversationalEntry calls visit for every user and assistant entry that is not
// meta or a side chain, in file order.
func eachConversationalEntry(path string, visit func(conversationalEntry)) error {
	_, err := readCompleteLines(path, 0, func(line []byte) {
		if conversational, ok := parseConversationalLine(line); ok {
			visit(conversational)
		}
	})
	return err
}

// readCompleteLines calls visit for each newline-terminated line from offset on and returns
// how many bytes it consumed; a last line still being written is left for the next read.
func readCompleteLines(path string, offset int64, visit func([]byte)) (int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return 0, err
	}
	reader := bufio.NewReaderSize(file, 1<<20)
	var consumed int64
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 && line[len(line)-1] == '\n' {
			consumed += int64(len(line))
			visit(line)
		}
		if errors.Is(readErr, io.EOF) {
			return consumed, nil
		}
		if readErr != nil {
			return consumed, readErr
		}
	}
}

// parseConversationalLine pre-filters on the raw bytes, because a long transcript is mostly
// attachments and tool output that taskdeck never reads.
func parseConversationalLine(line []byte) (conversationalEntry, bool) {
	if !bytes.Contains(line, []byte(`"user"`)) && !bytes.Contains(line, []byte(`"assistant"`)) {
		return conversationalEntry{}, false
	}
	return parseConversationalEntry(line)
}

func parseConversationalEntry(line []byte) (conversationalEntry, bool) {
	var entry transcriptEntry
	if json.Unmarshal(line, &entry) != nil {
		return conversationalEntry{}, false
	}
	if (entry.Type != "user" && entry.Type != "assistant") || entry.IsMeta || entry.IsSidechain {
		return conversationalEntry{}, false
	}
	text, isToolResult := extractText(entry.Message.Content)
	return conversationalEntry{
		entry:        entry,
		text:         text,
		isToolResult: isToolResult,
		isNoise:      entry.Type == "user" && isCommandNoise(text),
	}, true
}

func extractText(content json.RawMessage) (string, bool) {
	var plain string
	if json.Unmarshal(content, &plain) == nil {
		return strings.TrimSpace(plain), false
	}
	var blocks []contentBlock
	if json.Unmarshal(content, &blocks) != nil {
		return "", false
	}
	var texts []string
	isToolResult := false
	for _, block := range blocks {
		switch block.Type {
		case "text":
			if trimmed := strings.TrimSpace(block.Text); trimmed != "" {
				texts = append(texts, trimmed)
			}
		case "tool_result":
			isToolResult = true
		}
	}
	return strings.Join(texts, "\n"), isToolResult
}

func isCommandNoise(text string) bool {
	if strings.HasPrefix(text, interruptionPrefix) {
		return true
	}
	for _, prefix := range commandNoisePrefixes {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	return false
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// SessionFile is a transcript found on disk.
type SessionFile struct {
	SessionID string
	Path      string
	ModTime   time.Time
}

// SessionsRecordingDir lists the transcripts in workDir's project folder that record workDir
// itself as a working directory on at least one entry, newest first. A session can start
// elsewhere and move into a worktree, and two directories can encode to the same folder, so
// the recorded path is what counts. Session ids in skip are not read at all.
func SessionsRecordingDir(root, workDir string, skip map[string]bool) []SessionFile {
	matches, _ := filepath.Glob(filepath.Join(ProjectDir(root, workDir), "*.jsonl"))
	var sessions []SessionFile
	for _, path := range matches {
		sessionID := strings.TrimSuffix(filepath.Base(path), ".jsonl")
		if !IsSessionID(sessionID) || skip[sessionID] {
			continue
		}
		info, err := os.Stat(path)
		if err != nil || !recordsWorkDir(path, workDir) {
			continue
		}
		sessions = append(sessions, SessionFile{SessionID: sessionID, Path: path, ModTime: info.ModTime()})
	}
	sort.Slice(sessions, func(first, second int) bool {
		return sessions[first].ModTime.After(sessions[second].ModTime)
	})
	return sessions
}

// recordsWorkDir searches the raw bytes for "cwd":"<workDir>", which is far cheaper than
// decoding a transcript that can run to hundreds of megabytes.
func recordsWorkDir(path, workDir string) bool {
	needle := []byte(`"cwd":"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(filepath.Clean(workDir)) + `"`)
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	buffer := make([]byte, 1<<20)
	carry := 0
	for {
		count, readErr := file.Read(buffer[carry:])
		window := buffer[:carry+count]
		if bytes.Contains(window, needle) {
			return true
		}
		if readErr != nil {
			return false
		}
		carry = min(len(needle)-1, len(window))
		copy(buffer, window[len(window)-carry:])
	}
}
