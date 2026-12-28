package app

import (
	"fmt"

	"taskdeck/internal/store"
)

// Agent knows how to start and resume one kind of coding agent; everything else taskdeck does
// is the same for every agent.
type Agent interface {
	Kind() string
	StartCommand(sessionID, firstPrompt string) []string
	ResumeCommand(sessionID string) []string
}

// ClaudeAgent starts and resumes Claude Code.
type ClaudeAgent struct {
	Path string
}

// Kind is "claude".
func (agent ClaudeAgent) Kind() string { return store.AgentClaude }

// StartCommand starts a chat with a chosen session id, so taskdeck knows it up front, and sends
// the first prompt when there is one.
func (agent ClaudeAgent) StartCommand(sessionID, firstPrompt string) []string {
	command := []string{agent.Path, "--session-id", sessionID}
	if firstPrompt == "" {
		return command
	}
	return append(command, "--", firstPrompt)
}

// ResumeCommand resumes a chat by its session id.
func (agent ClaudeAgent) ResumeCommand(sessionID string) []string {
	return []string{agent.Path, "--resume", sessionID}
}

// agentFor is the adapter for an agent kind; an empty kind means Claude.
func (app *App) agentFor(kind string) (Agent, error) {
	switch kind {
	case "", store.AgentClaude:
		return ClaudeAgent{Path: app.claudePath()}, nil
	}
	return nil, fmt.Errorf("no adapter for agent %q", kind)
}

// ChatEnvironmentVariable names the chat an agent runs as, "<taskID>/<chatID>", so the taskdeck
// commands it runs know which chat is calling.
const ChatEnvironmentVariable = "TASKDECK_CHAT"

// WithChatEnvironment runs command with TASKDECK_CHAT set to the chat.
func WithChatEnvironment(taskID, chatID string, command []string) []string {
	return append([]string{"env", ChatEnvironmentVariable + "=" + taskID + "/" + chatID}, command...)
}
