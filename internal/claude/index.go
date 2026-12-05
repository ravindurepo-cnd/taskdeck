package claude

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ChatInfo is what the index knows about one transcript, wherever it is stored.
type ChatInfo struct {
	SessionID string
	Path      string
	ModTime   time.Time
	Size      int64
	Title     string
	FirstDir  string
	ResumeDir string
	dirs      map[string]bool
}

// RecordsDir reports whether the chat ever worked in dir (exact path).
func (chat ChatInfo) RecordsDir(dir string) bool {
	return chat.dirs[filepath.Clean(dir)]
}

// ChatIndex knows, for every transcript under the projects root, which working directories
// it recorded and its latest title. It remembers how far it has searched each file, so a
// refresh only reads what sessions appended since; transcripts are found wherever they live,
// because a session can start in one folder and work in another.
type ChatIndex struct {
	root  string
	mutex sync.Mutex
	chats map[string]*indexedChat
}

type indexedChat struct {
	info     ChatInfo
	searched int64
}

// NewChatIndex indexes the transcripts under root (normally ~/.claude/projects).
func NewChatIndex(root string) *ChatIndex {
	return &ChatIndex{root: root, chats: map[string]*indexedChat{}}
}

// Refresh picks up new, grown, shrunk and deleted transcripts.
func (index *ChatIndex) Refresh() error {
	paths, err := filepath.Glob(filepath.Join(index.root, "*", "*.jsonl"))
	if err != nil {
		return err
	}
	index.mutex.Lock()
	defer index.mutex.Unlock()
	seen := map[string]bool{}
	for _, path := range paths {
		sessionID := strings.TrimSuffix(filepath.Base(path), ".jsonl")
		if !IsSessionID(sessionID) {
			continue
		}
		seen[path] = true
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		chat, known := index.chats[path]
		if !known || info.Size() < chat.searched {
			chat = &indexedChat{info: ChatInfo{SessionID: sessionID, Path: path, dirs: map[string]bool{}}}
			index.chats[path] = chat
		}
		chat.info.ModTime, chat.info.Size = info.ModTime(), info.Size()
		if info.Size() > chat.searched {
			consumed, _ := searchNewBytes(path, chat.searched, &chat.info)
			chat.searched += consumed
			chat.info.ResumeDir = index.resumeDirOf(chat.info)
		}
	}
	for path := range index.chats {
		if !seen[path] {
			delete(index.chats, path)
		}
	}
	return nil
}

// resumeDirOf is the recorded directory whose project folder holds the transcript:
// claude --resume finds a session from there.
func (index *ChatIndex) resumeDirOf(chat ChatInfo) string {
	folder := filepath.Base(filepath.Dir(chat.Path))
	for dir := range chat.dirs {
		if filepath.Base(ProjectDir(index.root, dir)) == folder {
			return dir
		}
	}
	return chat.FirstDir
}

// ChatsRecording lists the chats that worked in dir, newest first.
func (index *ChatIndex) ChatsRecording(dir string) []ChatInfo {
	return index.collect(func(chat ChatInfo) bool { return chat.RecordsDir(dir) })
}

// Recent lists chats changed since the given time, newest first.
func (index *ChatIndex) Recent(since time.Time) []ChatInfo {
	return index.collect(func(chat ChatInfo) bool { return chat.ModTime.After(since) })
}

// Get returns the chat with the given session id.
func (index *ChatIndex) Get(sessionID string) (ChatInfo, bool) {
	chats := index.collect(func(chat ChatInfo) bool { return chat.SessionID == sessionID })
	if len(chats) == 0 {
		return ChatInfo{}, false
	}
	return chats[0], true
}

func (index *ChatIndex) collect(keep func(ChatInfo) bool) []ChatInfo {
	index.mutex.Lock()
	defer index.mutex.Unlock()
	var chats []ChatInfo
	for _, chat := range index.chats {
		if keep(chat.info) {
			chats = append(chats, chat.info)
		}
	}
	sort.Slice(chats, func(first, second int) bool { return chats[first].ModTime.After(chats[second].ModTime) })
	return chats
}

var (
	cwdKey   = []byte(`"cwd":"`)
	titleKey = []byte(`"aiTitle":"`)
)

// searchNewBytes reads complete lines from offset on, collecting recorded working
// directories and the latest title; it returns how many bytes it consumed.
func searchNewBytes(path string, offset int64, chat *ChatInfo) (int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return 0, err
	}
	buffer := make([]byte, 4<<20)
	var consumed int64
	carry := 0
	for {
		count, readErr := file.Read(buffer[carry:])
		window := buffer[:carry+count]
		lastNewline := bytes.LastIndexByte(window, '\n')
		if lastNewline >= 0 {
			complete := window[:lastNewline+1]
			collectDirs(complete, chat)
			collectTitle(complete, chat)
			consumed += int64(len(complete))
			carry = copy(buffer, window[lastNewline+1:])
		} else {
			carry = len(window)
		}
		if carry == len(buffer) {
			buffer = append(buffer, make([]byte, len(buffer))...)
		}
		if errors.Is(readErr, io.EOF) || (readErr == nil && count == 0) {
			return consumed, nil
		}
		if readErr != nil {
			return consumed, readErr
		}
	}
}

func collectDirs(data []byte, chat *ChatInfo) {
	for _, value := range jsonStringValues(data, cwdKey) {
		dir := filepath.Clean(value)
		if chat.FirstDir == "" {
			chat.FirstDir = dir
		}
		chat.dirs[dir] = true
	}
}

func collectTitle(data []byte, chat *ChatInfo) {
	if values := jsonStringValues(data, titleKey); len(values) > 0 {
		chat.Title = values[len(values)-1]
	}
}

// jsonStringValues returns the string values that follow key in raw JSON lines, undoing
// the two escapes paths and titles use in practice.
func jsonStringValues(data, key []byte) []string {
	var values []string
	for start := 0; ; {
		found := bytes.Index(data[start:], key)
		if found < 0 {
			return values
		}
		valueStart := start + found + len(key)
		end := valueStart
		for end < len(data) && (data[end] != '"' || data[end-1] == '\\') {
			end++
		}
		if end >= len(data) {
			return values
		}
		raw := string(data[valueStart:end])
		values = append(values, strings.NewReplacer(`\\`, `\`, `\"`, `"`, `\/`, `/`).Replace(raw))
		start = end + 1
	}
}

// CountMentions counts how often needle appears in a transcript, to suggest the chats that
// work on a folder from somewhere else.
func CountMentions(path, needle string) int {
	file, err := os.Open(path)
	if err != nil || needle == "" {
		return 0
	}
	defer file.Close()
	pattern := []byte(needle)
	buffer := make([]byte, 4<<20)
	carry, count := 0, 0
	for {
		read, readErr := file.Read(buffer[carry:])
		window := buffer[:carry+read]
		count += bytes.Count(window, pattern)
		if readErr != nil {
			return count
		}
		keep := min(len(pattern)-1, len(window))
		carry = copy(buffer, window[len(window)-keep:])
	}
}
