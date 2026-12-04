package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// lineEditor is a one-line text field. Typing and pasting append (pasted newlines become
// spaces), backspace deletes, ctrl+u clears and ctrl+w deletes the last word.
type lineEditor struct {
	label string
	text  []rune
}

type editorOutcome int

const (
	editorEditing editorOutcome = iota
	editorSubmitted
	editorCancelled
)

func newLineEditor(label, initial string) lineEditor {
	return lineEditor{label: label, text: []rune(initial)}
}

func (editor *lineEditor) handleKey(key tea.KeyMsg) editorOutcome {
	switch key.Type {
	case tea.KeyEnter:
		return editorSubmitted
	case tea.KeyEsc, tea.KeyCtrlC:
		return editorCancelled
	case tea.KeyBackspace:
		if len(editor.text) > 0 {
			editor.text = editor.text[:len(editor.text)-1]
		}
	case tea.KeyCtrlU:
		editor.text = nil
	case tea.KeyCtrlW:
		trimmed := strings.TrimRight(string(editor.text), " ")
		cut := strings.LastIndex(trimmed, " ") + 1
		editor.text = []rune(trimmed[:cut])
	case tea.KeySpace:
		editor.text = append(editor.text, ' ')
	case tea.KeyRunes:
		for _, typed := range key.Runes {
			if typed == '\n' || typed == '\r' || typed == '\t' {
				typed = ' '
			}
			editor.text = append(editor.text, typed)
		}
	}
	return editorEditing
}

func (editor lineEditor) value() string {
	return strings.TrimSpace(string(editor.text))
}

func (editor lineEditor) render() string {
	return editor.label + string(editor.text) + "_"
}
