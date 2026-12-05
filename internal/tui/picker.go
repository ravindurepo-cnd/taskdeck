package tui

import (
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// listItem is one row of a list field: the value it stands for, how it reads, and why it
// cannot be chosen when disabledReason is set.
type listItem struct {
	value          string
	label          string
	detail         string
	footnote       string
	disabledReason string
}

// listState is a searchable list inside a dialog: typing filters it, the arrows (or a
// click) choose a row. status replaces the rows while there is nothing to show.
type listState struct {
	filter   lineEditor
	items    []listItem
	selected int
	rows     int
	status   string
}

func newListState(rows int, placeholder string) *listState {
	return &listState{filter: newLineEditor("", placeholder), rows: rows}
}

// filtered is the items whose label or value contains the filter text, ignoring case.
func (list *listState) filtered() []listItem {
	query := strings.ToLower(list.filter.value())
	if query == "" {
		return list.items
	}
	var matches []listItem
	for _, item := range list.items {
		if strings.Contains(strings.ToLower(item.label), query) || strings.Contains(strings.ToLower(item.value), query) ||
			strings.Contains(strings.ToLower(item.detail), query) {
			matches = append(matches, item)
		}
	}
	return matches
}

func (list *listState) selectedItem() (listItem, bool) {
	items := list.filtered()
	if len(items) == 0 {
		return listItem{}, false
	}
	return items[min(list.selected, len(items)-1)], true
}

func (list *listState) move(step int) {
	count := len(list.filtered())
	if count == 0 {
		return
	}
	list.selected = (list.selected + step + count) % count
}

// handleKey moves the selection with the arrows; any other key edits the filter, which
// brings the selection back to the first match.
func (list *listState) handleKey(key tea.KeyMsg) {
	switch key.String() {
	case "up":
		list.move(-1)
	case "down":
		list.move(1)
	default:
		before := list.filter.value()
		list.filter.handleKey(key)
		if list.filter.value() != before {
			list.selected = 0
		}
	}
}

func (list *listState) setItems(items []listItem, emptyStatus string) {
	list.items, list.selected, list.status = items, 0, ""
	if len(items) == 0 {
		list.status = emptyStatus
	}
}

// render draws the filter line and a window of rows that keeps the selection visible, with
// the chosen item's full value (its path) underneath.
func (list *listState) render(width int, focused bool, marks marker, fieldKey string) string {
	contentWidth := width - 4
	lines := []string{styleMuted.Render("⌕ ") + list.filter.render(contentWidth-2, focused),
		styleFaint.Render(strings.Repeat("─", contentWidth))}
	items := list.filtered()
	switch {
	case list.status != "":
		lines = append(lines, styleMuted.Render(list.status))
	case len(items) == 0:
		lines = append(lines, styleMuted.Render("Nothing matches “"+list.filter.value()+"”."))
	}
	start := max(0, min(list.selected-list.rows/2, len(items)-list.rows))
	for index := start; index < len(items) && index < start+list.rows; index++ {
		row := renderListRow(items[index], contentWidth, index == list.selected)
		lines = append(lines, marks("item:"+fieldKey+":"+strconv.Itoa(index), row))
	}
	for len(lines) < list.rows+2 {
		lines = append(lines, "")
	}
	box := renderInputBox(strings.Join(lines, "\n"), width, focused)
	if item, ok := list.selectedItem(); ok && list.status == "" {
		footnote := item.footnote
		if footnote == "" {
			footnote = tildePath(item.value)
		}
		box += "\n" + styleMuted.Render("  "+truncatePathFromLeft(footnote, width-2))
	}
	return box
}

func renderListRow(item listItem, width int, selected bool) string {
	var background lipgloss.TerminalColor
	if selected {
		background = colorSelected
	}
	paint := func(style lipgloss.Style, text string) string {
		if background != nil {
			style = style.Background(background)
		}
		return style.Render(text)
	}
	marker := paint(lipgloss.NewStyle(), "  ")
	if selected {
		marker = paint(styleAccent.Bold(true), "▌ ")
	}
	labelStyle, detail, detailStyle := styleText, item.detail, styleMuted
	if selected {
		labelStyle = labelStyle.Bold(true)
	}
	if item.disabledReason != "" {
		labelStyle, detail, detailStyle = styleMuted, item.disabledReason, lipgloss.NewStyle().Foreground(colorAttention)
	}
	detailText := paint(detailStyle, detail+" ")
	room := width - lipgloss.Width(marker) - lipgloss.Width(detailText) - 1
	label := paint(labelStyle, truncateText(item.label, room))
	gap := max(1, width-lipgloss.Width(marker)-lipgloss.Width(label)-lipgloss.Width(detailText))
	return marker + label + paint(lipgloss.NewStyle(), strings.Repeat(" ", gap)) + detailText
}
