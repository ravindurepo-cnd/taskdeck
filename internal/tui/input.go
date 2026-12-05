package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// lineEditor is a one-line text field with a cursor. Typing and pasting insert at the
// cursor (pasted newlines become spaces); arrows, home/end, ctrl+a/e move; backspace and
// delete remove; ctrl+u clears to the start and ctrl+w deletes the previous word.
type lineEditor struct {
	text        []rune
	cursor      int
	placeholder string
}

func newLineEditor(initial, placeholder string) lineEditor {
	text := []rune(initial)
	return lineEditor{text: text, cursor: len(text), placeholder: placeholder}
}

// handleKey edits the text and reports whether the key was an editing key.
func (editor *lineEditor) handleKey(key tea.KeyMsg) bool {
	switch key.Type {
	case tea.KeyBackspace:
		if editor.cursor > 0 {
			editor.text = append(editor.text[:editor.cursor-1], editor.text[editor.cursor:]...)
			editor.cursor--
		}
	case tea.KeyDelete:
		if editor.cursor < len(editor.text) {
			editor.text = append(editor.text[:editor.cursor], editor.text[editor.cursor+1:]...)
		}
	case tea.KeyLeft:
		editor.cursor = max(0, editor.cursor-1)
	case tea.KeyRight:
		editor.cursor = min(len(editor.text), editor.cursor+1)
	case tea.KeyHome, tea.KeyCtrlA:
		editor.cursor = 0
	case tea.KeyEnd, tea.KeyCtrlE:
		editor.cursor = len(editor.text)
	case tea.KeyCtrlU:
		editor.text = editor.text[editor.cursor:]
		editor.cursor = 0
	case tea.KeyCtrlW:
		editor.deletePreviousWord()
	case tea.KeySpace:
		editor.insert([]rune{' '})
	case tea.KeyRunes:
		editor.insert(key.Runes)
	default:
		return false
	}
	return true
}

func (editor *lineEditor) insert(typed []rune) {
	cleaned := make([]rune, 0, len(typed))
	for _, character := range typed {
		if character == '\n' || character == '\r' || character == '\t' {
			character = ' '
		}
		cleaned = append(cleaned, character)
	}
	tail := append([]rune(nil), editor.text[editor.cursor:]...)
	editor.text = append(append(editor.text[:editor.cursor], cleaned...), tail...)
	editor.cursor += len(cleaned)
}

func (editor *lineEditor) deletePreviousWord() {
	start := editor.cursor
	for start > 0 && editor.text[start-1] == ' ' {
		start--
	}
	for start > 0 && editor.text[start-1] != ' ' {
		start--
	}
	editor.text = append(editor.text[:start], editor.text[editor.cursor:]...)
	editor.cursor = start
}

func (editor lineEditor) value() string {
	return strings.TrimSpace(string(editor.text))
}

// render shows the text in width cells, scrolled so the cursor stays visible; the cursor is
// a reversed cell, and an empty unfocused field shows its placeholder.
func (editor lineEditor) render(width int, focused bool) string {
	if len(editor.text) == 0 && editor.placeholder != "" && !focused {
		return truncateText(styleMuted.Render(editor.placeholder), width)
	}
	start := 0
	if editor.cursor >= width {
		start = editor.cursor - width + 1
	}
	visible := editor.text[start:]
	cursorIndex := editor.cursor - start
	before := string(visible[:min(cursorIndex, len(visible))])
	if !focused {
		if full := string(editor.text); lipgloss.Width(full) > width {
			return styleText.Render(truncatePathFromLeft(full, width))
		}
		return styleText.Render(string(editor.text))
	}
	cursorStyle := lipgloss.NewStyle().Reverse(true)
	under, after := " ", ""
	if cursorIndex < len(visible) {
		under, after = string(visible[cursorIndex]), string(visible[cursorIndex+1:])
	}
	rendered := styleText.Render(before) + cursorStyle.Render(under) + styleText.Render(after)
	if len(editor.text) == 0 && editor.placeholder != "" {
		rendered += styleMuted.Render(editor.placeholder)
	}
	return truncateText(rendered, width)
}
