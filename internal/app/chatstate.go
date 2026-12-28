package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	"taskdeck/internal/claude"
	"taskdeck/internal/orca"
	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

// ChatState is a chat's state as an agent tool reports it, and which source said so.
type ChatState struct {
	State      string
	WaitingFor string
	Source     string
}

// stateSnapshot is one read of every source of chat state: Claude Code's session list by
// session id, and Orca's agents by workspace folder.
type stateSnapshot struct {
	bySession   map[string]ChatState
	byDirectory map[string][]orca.Agent
}

type claudeSessionEntry struct {
	SessionID  string `json:"sessionId"`
	State      string `json:"state"`
	Status     string `json:"status"`
	WaitingFor string `json:"waitingFor"`
}

// takeStateSnapshot reads claude agents --json --all and, when Orca answers, its workspaces,
// waiting at most stateSourceTimeout for each. A source that fails or is slow is left out;
// chats then fall back to their transcripts.
func (app *App) takeStateSnapshot(ctx context.Context) stateSnapshot {
	snapshot := stateSnapshot{bySession: map[string]ChatState{}, byDirectory: map[string][]orca.Agent{}}
	agentsContext, cancelAgents := context.WithTimeout(ctx, stateSourceTimeout)
	defer cancelAgents()
	output, err := app.Runner.Run(agentsContext, runner.Command{Name: app.claudePath(), Arguments: []string{"agents", "--json", "--all"}})
	if err == nil {
		var entries []claudeSessionEntry
		if jsonStart := strings.Index(output, "["); jsonStart >= 0 &&
			json.Unmarshal([]byte(output[jsonStart:]), &entries) == nil {
			for _, entry := range entries {
				if state, known := claudeSessionState(entry); known {
					snapshot.bySession[entry.SessionID] = state
				}
			}
		}
	}
	if app.orcaAvailable(ctx) {
		orcaContext, cancelOrca := context.WithTimeout(ctx, stateSourceTimeout)
		defer cancelOrca()
		if worktrees, err := app.Orca.Worktrees(orcaContext); err == nil {
			for _, worktree := range worktrees {
				snapshot.byDirectory[filepath.Clean(worktree.Path)] = worktree.Agents
			}
		}
	}
	return snapshot
}

// claudeSessionState maps a claude agents entry: background sessions carry a state, live
// interactive ones only a status.
func claudeSessionState(entry claudeSessionEntry) (ChatState, bool) {
	state := ChatState{WaitingFor: entry.WaitingFor, Source: "claude"}
	switch entry.State {
	case "working":
		state.State = store.ChatWorking
	case "blocked":
		state.State = store.ChatBlocked
	case "done":
		state.State = store.ChatDone
	case "failed", "stopped":
		state.State = store.ChatExited
	case "":
		switch entry.Status {
		case "busy":
			state.State = store.ChatWorking
		case "waiting":
			state.State = store.ChatBlocked
		case "idle":
			state.State = store.ChatIdle
		default:
			return ChatState{}, false
		}
	default:
		return ChatState{}, false
	}
	return state, true
}

// stateOf is a chat's state: Claude Code's report for its session; else Orca's, when the chat
// runs in Orca and is the only chat in a folder with exactly one agent of its kind; else what
// its transcript shows.
func (snapshot stateSnapshot) stateOf(chat store.Chat, liveChatsInDirectory int, summary claude.Summary,
	hasTranscript bool, now time.Time) ChatState {
	if state, found := snapshot.bySession[chat.SessionID]; found && chat.SessionID != "" {
		return state
	}
	if state, found := snapshot.orcaStateOf(chat, liveChatsInDirectory); found {
		return state
	}
	return transcriptState(summary, hasTranscript, now)
}

func (snapshot stateSnapshot) orcaStateOf(chat store.Chat, liveChatsInDirectory int) (ChatState, bool) {
	if chat.Surface != store.SurfaceOrca || liveChatsInDirectory != 1 || chat.Directory == "" {
		return ChatState{}, false
	}
	agentKind := chat.Agent
	if agentKind == "" {
		agentKind = store.AgentClaude
	}
	var matching []orca.Agent
	for _, agent := range snapshot.byDirectory[filepath.Clean(chat.Directory)] {
		if agent.AgentType == agentKind {
			matching = append(matching, agent)
		}
	}
	if len(matching) != 1 {
		return ChatState{}, false
	}
	state := ChatState{Source: "orca"}
	switch matching[0].State {
	case "working":
		state.State = store.ChatWorking
	case "blocked", "waiting":
		state.State = store.ChatBlocked
	case "done":
		state.State = store.ChatDone
	default:
		return ChatState{}, false
	}
	return state, true
}

// transcriptState reads the chat's own transcript: a finished turn is done, recent mid-turn
// activity is working, anything quieter is idle.
func transcriptState(summary claude.Summary, hasTranscript bool, now time.Time) ChatState {
	state := ChatState{State: store.ChatIdle, Source: "transcript"}
	switch {
	case !hasTranscript:
	case summary.WaitingOnUser:
		state.State = store.ChatDone
	case now.Sub(summary.LastActivity) <= agentWorkingWindow:
		state.State = store.ChatWorking
	}
	return state
}
