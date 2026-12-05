package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"taskdeck/internal/store"
)

// Palette: one accent for things you act on, one colour per reason a task is where it is,
// and quiet greys for everything else. Adaptive so light terminal themes stay readable.
var (
	colorText      = lipgloss.AdaptiveColor{Light: "#343b58", Dark: "#c0caf5"}
	colorMuted     = lipgloss.AdaptiveColor{Light: "#6c6e75", Dark: "#737aa2"}
	colorFaint     = lipgloss.AdaptiveColor{Light: "#b4b8cc", Dark: "#3b4261"}
	colorAccent    = lipgloss.AdaptiveColor{Light: "#34548a", Dark: "#7aa2f7"}
	colorOnAccent  = lipgloss.AdaptiveColor{Light: "#ffffff", Dark: "#1a1b26"}
	colorYourMove  = lipgloss.AdaptiveColor{Light: "#8c4351", Dark: "#f7768e"}
	colorAttention = lipgloss.AdaptiveColor{Light: "#8f5e15", Dark: "#e0af68"}
	colorRunning   = lipgloss.AdaptiveColor{Light: "#485e30", Dark: "#9ece6a"}
	colorWaiting   = lipgloss.AdaptiveColor{Light: "#0f4b6e", Dark: "#2ac3de"}
	colorParked    = lipgloss.AdaptiveColor{Light: "#5a607a", Dark: "#9aa5ce"}
	colorSelected  = lipgloss.AdaptiveColor{Light: "#e1e2e7", Dark: "#292e42"}
	colorChipIdle  = lipgloss.AdaptiveColor{Light: "#e9e9ed", Dark: "#2f334d"}
)

var kindColors = map[string]lipgloss.AdaptiveColor{
	store.KindCode:   {Light: "#166775", Dark: "#7dcfff"},
	store.KindReview: {Light: "#5a4a78", Dark: "#bb9af7"},
	store.KindEmail:  {Light: "#33635c", Dark: "#73daca"},
	store.KindOther:  {Light: "#6c6e75", Dark: "#a9b1d6"},
}

var (
	styleText    = lipgloss.NewStyle().Foreground(colorText)
	styleMuted   = lipgloss.NewStyle().Foreground(colorMuted)
	styleFaint   = lipgloss.NewStyle().Foreground(colorFaint)
	styleAccent  = lipgloss.NewStyle().Foreground(colorAccent)
	styleTitle   = lipgloss.NewStyle().Foreground(colorText).Bold(true)
	styleLabel   = lipgloss.NewStyle().Foreground(colorMuted).Bold(true)
	styleError   = lipgloss.NewStyle().Foreground(colorYourMove)
	styleSuccess = lipgloss.NewStyle().Foreground(colorRunning)
)

// buttonVariant picks how strongly a button asks to be pressed.
type buttonVariant int

const (
	buttonSecondary buttonVariant = iota
	buttonPrimary
	buttonDanger
)

// renderButton draws a boxed button three rows tall. The primary one is a solid accent block
// whose half-block top and bottom edges line up with the outlined buttons' borders.
func renderButton(label string, variant buttonVariant) string {
	style := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1)
	switch variant {
	case buttonPrimary:
		face := lipgloss.NewStyle().Background(colorAccent).Foreground(colorOnAccent).Bold(true).
			Padding(0, 2).Render(label)
		edge := lipgloss.NewStyle().Foreground(colorAccent)
		width := lipgloss.Width(face)
		return edge.Render(strings.Repeat("▄", width)) + "\n" + face + "\n" + edge.Render(strings.Repeat("▀", width))
	case buttonDanger:
		return style.BorderForeground(colorYourMove).Foreground(colorYourMove).Bold(true).Render(label)
	default:
		return style.BorderForeground(colorFaint).Foreground(colorText).Render(label)
	}
}

// renderChip draws one option of a choice field on a single line.
func renderChip(label string, chosen bool) string {
	style := lipgloss.NewStyle().Padding(0, 1)
	if chosen {
		return style.Background(colorAccent).Foreground(colorOnAccent).Bold(true).Render(label)
	}
	return style.Background(colorChipIdle).Foreground(colorText).Render(label)
}

// renderInputBox frames a text field; the focused one gets the accent border.
func renderInputBox(content string, width int, focused bool) string {
	border := colorFaint
	if focused {
		border = colorAccent
	}
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(border).
		Padding(0, 1).Width(width - 2).Render(content)
}

// renderKindTag is the coloured capitalised kind, padded so titles line up.
func renderKindTag(kind string, background lipgloss.TerminalColor) string {
	color, ok := kindColors[kind]
	if !ok {
		color = kindColors[store.KindOther]
	}
	style := lipgloss.NewStyle().Foreground(color).Bold(true).Width(8)
	if background != nil {
		style = style.Background(background)
	}
	return style.Render(strings.ToUpper(kind))
}

// reasonColor maps a ranked task's reason to its colour: your move, needs a look, running,
// or parked.
func reasonColor(ranked store.RankedTask) lipgloss.AdaptiveColor {
	switch ranked.Group {
	case store.GroupNeedsYou:
		if strings.HasPrefix(ranked.Reason, "waiting on you") {
			return colorYourMove
		}
		return colorAttention
	case store.GroupInProgress:
		if ranked.Reason == "agent working" {
			return colorRunning
		}
		return colorWaiting
	default:
		return colorParked
	}
}

// flowButtons lays buttons out left to right, starting a new row when the next one would
// not fit in width.
func flowButtons(buttons []string, width int) string {
	var rows []string
	var current []string
	currentWidth := 0
	for _, button := range buttons {
		buttonWidth := lipgloss.Width(button)
		if len(current) > 0 && currentWidth+1+buttonWidth > width {
			rows = append(rows, lipgloss.JoinHorizontal(lipgloss.Top, current...))
			current, currentWidth = nil, 0
		}
		if len(current) > 0 {
			current = append(current, " ")
			currentWidth++
		}
		current = append(current, button)
		currentWidth += buttonWidth
	}
	if len(current) > 0 {
		rows = append(rows, lipgloss.JoinHorizontal(lipgloss.Top, current...))
	}
	return lipgloss.JoinVertical(lipgloss.Left, rows...)
}

// truncateText cuts text (which may contain styling) to width cells, ending in "…".
func truncateText(text string, width int) string {
	if width <= 0 {
		return ""
	}
	return ansi.Truncate(text, width, "…")
}

// oneLine collapses whitespace so free text fits a single row.
func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}
