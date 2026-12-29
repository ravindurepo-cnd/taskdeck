// Package config loads taskdeck's settings and creates its folder layout on first use.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"taskdeck/internal/timeutil"
)

// DefaultBriefPrompt is the starting text of prompts/brief.md. Its first paragraph is the
// task card's Summary; the rest is the handoff a fresh agent gets.
const DefaultBriefPrompt = `Write a brief for this task in two parts, with no preamble.

First, one paragraph that starts with "About:" and says in plain words, in at most two short
lines, what the task is about: the problem, who it affects, and the ticket if there is one.
No history, file paths or status.

Then exactly one empty line, then the handoff for an agent picking the task up, one line each:
Done: what is finished.
Next action: the single next step.
Open questions: what is still undecided, or "none".
Key files: the files that matter.

At most 12 lines in all.
`

// DefaultInvestigatePrompt is the starting text of prompts/investigate.md; {{ticket}} is
// replaced with the pasted ticket text.
const DefaultInvestigatePrompt = "Read the ticket below. Explain what it needs, list the files " +
	"likely involved, and propose a plan in 5 steps or fewer. Do not change code until I " +
	"confirm.\n\nTicket:\n{{ticket}}\n"

// TicketPlaceholder marks where the ticket text goes in prompts/investigate.md.
const TicketPlaceholder = "{{ticket}}"

// DefaultSummaryPrompt is the starting text of prompts/summary.md: how a finished agent turn
// becomes a task's status, next action and whose move it is.
const DefaultSummaryPrompt = `You read the end of a chat between a user and a coding agent, for one task on the user's
to-do list. Reply with one JSON object and nothing else:
{"status": "", "next_action": "", "whose_move": "me", "waiting_on": "", "check_back_minutes": null}

- status: where things stand, one short concrete sentence (name the PR, CI run, file), at most
  100 characters, no filler.
- next_action: what the user should do next, as one short sentence starting with a verb, at
  most 80 characters, or "" when there is nothing for them to do.
- whose_move: "me" when the agent is waiting for the user to do, decide or answer something;
  "others" when the work is waiting on someone or something else (CI, a reviewer, a deploy);
  "agent" when the agent says it is still working.
- waiting_on: what it waits on when whose_move is "others" (for example "CircleCI"), else "".
- check_back_minutes: when whose_move is "others" and the chat says how long it will take, the
  minutes until the user should look again; otherwise null.
`

// DefaultUpdatePrompt is the starting text of prompts/update.md: how a typed update is read.
const DefaultUpdatePrompt = `The user typed a quick update about one task on their to-do list. Work out what it means
and reply with one JSON object and nothing else:
{"status": "", "next_action": "", "whose_move": "", "waiting_on": "", "check_back_minutes": null, "ambiguous": false}

- status: what happened, as one short sentence (keep the user's meaning), at most 100 characters.
- next_action: what the user will do next, starting with a verb, or "" when the update does not say.
- whose_move: "me" when it is now the user's turn, "others" when they are waiting on someone or
  something (CI, a person, a deploy), or "" when the update does not say.
- waiting_on: what they are waiting on, when they say, else "".
- check_back_minutes: when they say when to look again ("check in 15 min", "after lunch",
  "tomorrow morning"), the minutes from now until then; otherwise null.
- ambiguous: true when you cannot tell what they mean; then leave the other fields empty except
  status.
`

// PreferencesPlaceholderPrefix starts the unedited preferences.md, which is not sent.
const PreferencesPlaceholderPrefix = "<!-- Write your preferences"

// DefaultPreferences is the starting text of preferences.md, read by both AI steps.
const DefaultPreferences = PreferencesPlaceholderPrefix + ` here, in plain words, and remove this line.
For example: "CircleCI usually takes 20 minutes." or "PR reviews from Sam take a day." -->
`

// Config mirrors config.json; keys missing from the file keep their defaults.
type Config struct {
	StaleAfterDefault string `json:"stale_after_default"`
	ResumeMaxMessages int    `json:"resume_max_messages"`
	ResumeMaxAge      string `json:"resume_max_age"`
	BriefEveryTurns   int    `json:"brief_every_turns"`
	TmuxSession       string `json:"tmux_session"`
	ClaudeBin         string `json:"claude_bin"`
	DefaultRepo       string `json:"default_repo"`
	Mouse             *bool  `json:"mouse"`
	Notifications     *bool  `json:"notifications"`
	AutoSummary       *bool  `json:"auto_summary"`
	SummaryModel      string `json:"summary_model"`
	Surface           string `json:"surface,omitempty"`
	OrcaBin           string `json:"orca_bin,omitempty"`
	// BaseBranches names, per repo root, the branch new tickets start from when it is not the
	// remote's default branch (for example a repo whose pull requests target main, not release).
	BaseBranches map[string]string `json:"base_branches,omitempty"`
}

// Places config.json's surface can name: "here" (the default) opens chats where the person is,
// in the terminal or in Orca; "tmux" and "orca" force one place. "auto", from before, reads as
// "here".
const (
	SurfaceHere = "here"
	SurfaceAuto = "auto"
	SurfaceOrca = "orca"
	SurfaceTmux = "tmux"
)

// DefaultOrcaBin is where Orca installs its command-line tool on macOS.
const DefaultOrcaBin = "/Applications/Orca.app/Contents/Resources/bin/orca"

// AutoSummaryEnabled reports whether finished agent turns and typed updates are read by the
// summary model.
func (config Config) AutoSummaryEnabled() bool {
	return config.AutoSummary == nil || *config.AutoSummary
}

// MouseEnabled reports whether the workspace takes mouse clicks (the clickable status bar).
func (config Config) MouseEnabled() bool {
	return config.Mouse == nil || *config.Mouse
}

// NotificationsEnabled reports whether taskdeck sends desktop notifications.
func (config Config) NotificationsEnabled() bool {
	return config.Notifications == nil || *config.Notifications
}

// Defaults returns the settings used when config.json leaves a key out.
func Defaults() Config {
	enabled := true
	notify := true
	summarize := true
	return Config{
		AutoSummary:       &summarize,
		SummaryModel:      "haiku",
		StaleAfterDefault: "24h",
		ResumeMaxMessages: 200,
		ResumeMaxAge:      "72h",
		BriefEveryTurns:   5,
		TmuxSession:       "taskdeck",
		ClaudeBin:         "claude",
		Mouse:             &enabled,
		Notifications:     &notify,
		Surface:           SurfaceHere,
		OrcaBin:           DefaultOrcaBin,
	}
}

// HomeDir returns the taskdeck root: $TASKDECK_HOME, or ~/.taskdeck.
func HomeDir() (string, error) {
	if override := os.Getenv("TASKDECK_HOME"); override != "" {
		return filepath.Abs(override)
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(userHome, ".taskdeck"), nil
}

// Load reads config.json under home; a missing file means all defaults, and an empty or
// zero value also falls back to its default.
func Load(home string) (Config, error) {
	config := Defaults()
	data, err := os.ReadFile(filepath.Join(home, "config.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return config, nil
	}
	if err != nil {
		return config, err
	}
	if err := json.Unmarshal(data, &config); err != nil {
		return Defaults(), fmt.Errorf("config.json: %w", err)
	}
	config = config.fillZeroValuesWithDefaults()
	if err := config.validateDurations(); err != nil {
		return Defaults(), err
	}
	return config, nil
}

// fillZeroValuesWithDefaults treats "" and 0 the same as a missing key.
func (config Config) fillZeroValuesWithDefaults() Config {
	defaults := Defaults()
	if config.StaleAfterDefault == "" {
		config.StaleAfterDefault = defaults.StaleAfterDefault
	}
	if config.ResumeMaxMessages <= 0 {
		config.ResumeMaxMessages = defaults.ResumeMaxMessages
	}
	if config.ResumeMaxAge == "" {
		config.ResumeMaxAge = defaults.ResumeMaxAge
	}
	if config.BriefEveryTurns <= 0 {
		config.BriefEveryTurns = defaults.BriefEveryTurns
	}
	if config.TmuxSession == "" {
		config.TmuxSession = defaults.TmuxSession
	}
	if config.ClaudeBin == "" {
		config.ClaudeBin = defaults.ClaudeBin
	}
	if config.Mouse == nil {
		config.Mouse = defaults.Mouse
	}
	if config.Notifications == nil {
		config.Notifications = defaults.Notifications
	}
	if config.AutoSummary == nil {
		config.AutoSummary = defaults.AutoSummary
	}
	if config.SummaryModel == "" {
		config.SummaryModel = defaults.SummaryModel
	}
	if config.Surface == "" || config.Surface == SurfaceAuto {
		config.Surface = defaults.Surface
	}
	if config.OrcaBin == "" {
		config.OrcaBin = defaults.OrcaBin
	}
	return config
}

func (config Config) validateDurations() error {
	for name, value := range map[string]string{
		"stale_after_default": config.StaleAfterDefault,
		"resume_max_age":      config.ResumeMaxAge,
	} {
		if _, err := timeutil.ParseDuration(value); err != nil {
			return fmt.Errorf("config.json: %s: %w", name, err)
		}
	}
	return nil
}

// StaleAfter is how long an untouched task waits before it needs the user; Load has
// already validated it.
func (config Config) StaleAfter() time.Duration {
	duration, _ := timeutil.ParseDuration(config.StaleAfterDefault)
	return duration
}

// ResumeMaxAgeDuration is the oldest transcript that is resumed rather than re-seeded.
func (config Config) ResumeMaxAgeDuration() time.Duration {
	duration, _ := timeutil.ParseDuration(config.ResumeMaxAge)
	return duration
}

// Init creates the folder layout plus a default config.json and prompts, never overwriting
// files the user may have edited.
func Init(home string) error {
	for _, folder := range []string{"tasks", "archive", "prompts"} {
		if err := os.MkdirAll(filepath.Join(home, folder), 0o755); err != nil {
			return err
		}
	}
	defaultConfig, err := json.MarshalIndent(Defaults(), "", "  ")
	if err != nil {
		return err
	}
	files := map[string]string{
		"config.json":            string(defaultConfig) + "\n",
		"prompts/brief.md":       DefaultBriefPrompt,
		"prompts/investigate.md": DefaultInvestigatePrompt,
		"prompts/summary.md":     DefaultSummaryPrompt,
		"prompts/update.md":      DefaultUpdatePrompt,
		"prompts/preferences.md": DefaultPreferences,
	}
	for name, content := range files {
		if err := writeIfMissing(filepath.Join(home, name), content); err != nil {
			return err
		}
	}
	return nil
}

func writeIfMissing(path, content string) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := file.WriteString(content); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

// ReadPrompt returns prompts/<name>, or the built-in text when the file is missing or empty.
func ReadPrompt(home, name, fallback string) string {
	data, err := os.ReadFile(filepath.Join(home, "prompts", name))
	if err != nil || strings.TrimSpace(string(data)) == "" {
		return fallback
	}
	return string(data)
}

// State is what taskdeck remembers between runs that is not a setting.
type State struct {
	LastRepo         string               `json:"last_repo"`
	Notified         map[string]time.Time `json:"notified,omitempty"`
	AssistantSession string               `json:"assistant_session,omitempty"`
	AssistantStarted time.Time            `json:"assistant_started,omitempty"`
	// OrcaIgnored lists Orca worktrees the person chose never to see in taskdeck.
	OrcaIgnored []string `json:"orca_ignored,omitempty"`
	// OrcaChecklistDone is set once the person sorted Orca's worktrees the first time.
	OrcaChecklistDone bool `json:"orca_checklist_done,omitempty"`
	// OrcaHomePane is the pane key of the home's tab in Orca.
	OrcaHomePane string `json:"orca_home_pane,omitempty"`
	// OrcaHomePID is the process of the home running in that tab.
	OrcaHomePID int `json:"orca_home_pid,omitempty"`
	// AskOrcaSession and AskOrcaPane are where Ask lives in Orca (a chat, or a terminal's pane).
	AskOrcaSession string `json:"ask_orca_session,omitempty"`
	AskOrcaPane    string `json:"ask_orca_pane,omitempty"`
}

// LoadState reads state.json; a missing or unreadable file is an empty state.
func LoadState(home string) State {
	var state State
	data, err := os.ReadFile(filepath.Join(home, "state.json"))
	if err == nil {
		_ = json.Unmarshal(data, &state)
	}
	return state
}

// SaveState writes state.json atomically.
func SaveState(home string, state State) error {
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(home, "state.json")
	if err := os.WriteFile(path+".tmp", append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// UpdateState reads state.json, lets change edit it and saves it, holding a lock file so
// several taskdeck processes saving at once never undo each other's changes.
func UpdateState(home string, change func(*State)) error {
	file, err := os.OpenFile(filepath.Join(home, "state.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	state := LoadState(home)
	change(&state)
	return SaveState(home, state)
}
