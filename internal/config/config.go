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
	"time"

	"taskdeck/internal/timeutil"
)

// DefaultBriefPrompt is the starting text of prompts/brief.md.
const DefaultBriefPrompt = "Write a brief of at most 12 lines: Goal, Done, Next action, " +
	"Open questions, Key files. No preamble.\n"

// DefaultInvestigatePrompt is the starting text of prompts/investigate.md; {{ticket}} is
// replaced with the pasted ticket text.
const DefaultInvestigatePrompt = "Read the ticket below. Explain what it needs, list the files " +
	"likely involved, and propose a plan in 5 steps or fewer. Do not change code until I " +
	"confirm.\n\nTicket:\n{{ticket}}\n"

// TicketPlaceholder marks where the ticket text goes in prompts/investigate.md.
const TicketPlaceholder = "{{ticket}}"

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
	return Config{
		StaleAfterDefault: "24h",
		ResumeMaxMessages: 200,
		ResumeMaxAge:      "72h",
		BriefEveryTurns:   5,
		TmuxSession:       "taskdeck",
		ClaudeBin:         "claude",
		Mouse:             &enabled,
		Notifications:     &notify,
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
	LastRepo string               `json:"last_repo"`
	Notified map[string]time.Time `json:"notified,omitempty"`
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
