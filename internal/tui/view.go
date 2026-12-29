package tui

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"taskdeck/internal/store"
)

// wideLayoutWidth is the narrowest terminal that shows the card beside the list.
const wideLayoutWidth = 100

const cardLabelWidth = 9

// View renders the screen; while a dialog is open the home screen is dimmed behind it.
//
// The screen never exceeds the terminal: bubbletea would scroll a taller frame and leave
// stale lines behind. It is also laid out one column narrower than the terminal, so a symbol
// the terminal draws a column wider than expected cannot wrap a line.
func (model Model) View() string {
	width := max(20, model.width-1)
	header := model.renderHeader(width)
	footer := model.renderFooter(width)
	bodyHeight := max(1, model.height-lipgloss.Height(header)-lipgloss.Height(footer))
	body := lipgloss.NewStyle().MaxHeight(bodyHeight).Render(model.renderBody(width, bodyHeight))
	screen := lipgloss.JoinVertical(lipgloss.Left, header, body, footer)
	if model.form != nil {
		screen = overlayCentered(screen, model.form.render(width, model.zones.Mark), width)
	}
	return model.zones.Scan(fitToHeight(screen, model.height))
}

// fitToHeight keeps the first height lines of a screen.
func fitToHeight(screen string, height int) string {
	lines := strings.Split(screen, "\n")
	if height > 0 && len(lines) > height {
		lines = lines[:height]
	}
	return strings.Join(lines, "\n")
}

// renderHeader is the brand, either the group counts or the search box, and the New task
// and Search buttons on the right.
func (model Model) renderHeader(width int) string {
	brand := lipgloss.NewStyle().Foreground(colorAccent).Bold(true).Render("◆ taskdeck")
	buttons := model.renderHeaderButtons(width >= wideLayoutWidth+10)
	room := width - lipgloss.Width(brand) - lipgloss.Width(buttons) - 6
	middle := model.renderCounts(false)
	if lipgloss.Width(middle) > room {
		middle = model.renderCounts(true)
	}
	if lipgloss.Width(middle) > room {
		middle = ""
	}
	if model.searching || model.filter != "" {
		middle = renderInputBox("⌕ "+model.search.render(max(10, min(30, room-8)), model.searching),
			max(16, min(38, room)), model.searching)
	}
	left := lipgloss.JoinHorizontal(lipgloss.Center, " ", brand, "    ", middle)
	gap := max(1, width-lipgloss.Width(left)-lipgloss.Width(buttons))
	return lipgloss.JoinHorizontal(lipgloss.Center, left, strings.Repeat(" ", gap), buttons)
}

// renderHeaderButtons are New task, Import, Search and the assistant's Ask (plus Clear while
// it is open), with short labels when the screen is narrow, as it is beside the assistant.
func (model Model) renderHeaderButtons(wide bool) string {
	label := func(full, short string) string {
		if wide {
			return full
		}
		return short
	}
	askLabel, askVariant := label("✦ Ask", "✦ Ask"), buttonSecondary
	if model.assistantOpen {
		askLabel, askVariant = label("✦ Close", "✦ ×"), buttonPrimary
	}
	parts := []string{
		model.zones.Mark("btn:new", renderButton(label("+ New task", "+ New"), buttonPrimary)), " ",
		model.zones.Mark("btn:import", renderButton(label("⇣ Import", "⇣"), buttonSecondary)), " ",
		model.zones.Mark("btn:search", renderButton(label("⌕ Search", "⌕"), buttonSecondary)), " ",
		model.zones.Mark("btn:ask", renderButton(askLabel, askVariant)), " ",
	}
	if model.assistantOpen {
		parts = append(parts, model.zones.Mark("btn:clear", renderButton(label("⟲ Clear", "⟲"), buttonSecondary)), " ")
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, parts...)
}

// renderCounts is the three group counts, as words or, when compact, as bare numbers.
func (model Model) renderCounts(compact bool) string {
	counts := map[store.Group]int{}
	for _, section := range model.board.Sections {
		counts[section.Group] = len(section.Tasks)
	}
	dot := func(color lipgloss.AdaptiveColor, text string) string {
		return lipgloss.NewStyle().Foreground(color).Render("●") + " " + styleMuted.Render(text)
	}
	if compact {
		parts := []string{
			dot(colorYourMove, fmt.Sprint(counts[store.GroupNeedsYou])),
			dot(colorRunning, fmt.Sprint(counts[store.GroupInProgress])),
			dot(colorParked, fmt.Sprint(counts[store.GroupParked])),
		}
		if model.board.NotInTaskdeck > 0 {
			parts = append(parts, dot(colorFaint, formatCount(model.board.NotInTaskdeck)+" not in taskdeck"))
		}
		return strings.Join(parts, "  ")
	}
	parts := []string{
		dot(colorYourMove, fmt.Sprintf("%d need you", counts[store.GroupNeedsYou])),
		dot(colorRunning, fmt.Sprintf("%d in progress", counts[store.GroupInProgress])),
		dot(colorParked, fmt.Sprintf("%d parked", counts[store.GroupParked])),
	}
	if model.board.NotInTaskdeck > 0 {
		parts = append(parts, dot(colorFaint, formatCount(model.board.NotInTaskdeck)+" not in taskdeck (O)"))
	}
	return strings.Join(parts, "   ")
}

// renderBody puts the card beside the list on wide terminals and under it otherwise.
func (model Model) renderBody(width, height int) string {
	if width >= wideLayoutWidth {
		listWidth := max(46, width*56/100)
		cardWidth := width - listWidth - 1
		return lipgloss.JoinHorizontal(lipgloss.Top,
			model.renderList(listWidth, height), " ", model.renderCard(cardWidth, height))
	}
	listHeight := max(5, min(model.listLineCount()+1, height*55/100))
	return lipgloss.JoinVertical(lipgloss.Left,
		model.renderList(width, listHeight), model.renderCard(width, height-listHeight))
}

// listLineCount is how many lines the list needs: section headings, the gaps between them,
// rows, and the BROKEN section.
func (model Model) listLineCount() int {
	count := 0
	for _, section := range model.visibleSections() {
		if len(section.Tasks) == 0 {
			continue
		}
		count += len(section.Tasks) + 2
		for _, ranked := range section.Tasks {
			count += len(ranked.ChatRows)
		}
	}
	if len(model.rows) == 0 {
		count = 2
	}
	return count + len(model.renderBrokenLines())
}

// renderList is the grouped task list, scrolled so the selection stays in view.
func (model Model) renderList(width, height int) string {
	var lines []string
	selectedLine := 0
	rowIndex := 0
	titleWidth := model.titleColumnWidth(width)
	for _, section := range model.visibleSections() {
		if len(section.Tasks) == 0 {
			continue
		}
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		labelColor := reasonColor(store.RankedTask{Group: section.Group, Reason: "waiting on you"})
		lines = append(lines, "  "+styleLabel.Foreground(labelColor).Render(section.Group.Title())+
			styleMuted.Render(fmt.Sprintf(" · %d", len(section.Tasks))))
		for _, ranked := range section.Tasks {
			isSelected := rowIndex == model.cursor
			if isSelected {
				selectedLine = len(lines)
			}
			row := model.renderRow(ranked, rowIndex, width, titleWidth, isSelected)
			lines = append(lines, model.zones.Mark("row:"+ranked.Task.ID, row))
			rowIndex++
			for _, chatRow := range ranked.ChatRows {
				isSelected := rowIndex == model.cursor
				if isSelected {
					selectedLine = len(lines)
				}
				line := model.renderChatRow(ranked, chatRow, rowIndex, width, titleWidth, isSelected)
				lines = append(lines, model.zones.Mark("row:"+ranked.Task.ID+"/"+chatRow.Chat.ID, line))
				rowIndex++
			}
		}
	}
	if len(model.rows) == 0 {
		message := "No tasks yet. Press a or click + New task."
		if model.filter != "" {
			message = "No tasks match “" + model.filter + "”. Press esc to clear the search."
		}
		lines = append(lines, "", "  "+styleMuted.Render(message))
	}
	for _, line := range model.renderBrokenLines() {
		lines = append(lines, truncateText(line, width))
	}
	return lipgloss.NewStyle().Width(width).Height(height).
		Render(strings.Join(scrollWindow(lines, selectedLine, height), "\n"))
}

// titleColumnWidth fits the longest visible title, within limits, so the hints after the
// titles start in one column.
func (model Model) titleColumnWidth(listWidth int) int {
	longest := 0
	for _, row := range model.rows {
		title := row.Ranked.Task.Title
		if row.Chat != nil {
			title = chatRowTitle(row.Chat.Chat)
		}
		longest = max(longest, lipgloss.Width(oneLine(title)))
	}
	return max(14, min(longest, listWidth*2/5))
}

// chatRowTitle is how a chat row names its chat, under its task.
func chatRowTitle(chat store.Chat) string {
	return "  └ " + chat.Name
}

// renderChatRow is a chat that needs the person, under its task: number, its name, what it
// asks or what is next, and why it needs the person.
func (model Model) renderChatRow(ranked store.RankedTask, chatRow store.RankedChat, rowIndex, width, titleWidth int, selected bool) string {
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
	marker := paint(lipgloss.NewStyle(), " ")
	if selected {
		marker = paint(styleAccent.Bold(true), "▌")
	}
	number := " "
	if rowIndex < 9 {
		number = strconv.Itoa(rowIndex + 1)
	}
	marker += paint(styleMuted, number) + paint(lipgloss.NewStyle(), " ")
	indent := paint(lipgloss.NewStyle(), strings.Repeat(" ", lipgloss.Width(renderKindTag(ranked.Task.Kind, nil))))
	reasonText := paint(lipgloss.NewStyle().Foreground(colorYourMove), chatRow.Reason+" ")
	room := width - lipgloss.Width(marker) - lipgloss.Width(indent) - lipgloss.Width(reasonText) - 2
	title := truncateText(oneLine(chatRowTitle(chatRow.Chat)), min(titleWidth, room))
	middle := paint(styleText, title)
	hint := chatRow.Chat.NextAction
	if hint == "" {
		hint = chatRow.Chat.StatusLine
	}
	padding := max(0, min(titleWidth, room)-lipgloss.Width(title))
	if remaining := room - lipgloss.Width(title) - padding - 2; hint != "" && remaining > 6 {
		middle += paint(styleMuted, strings.Repeat(" ", padding+2)+truncateText(oneLine(hint), remaining))
	}
	gap := max(1, width-lipgloss.Width(marker)-lipgloss.Width(indent)-lipgloss.Width(middle)-lipgloss.Width(reasonText))
	return marker + indent + middle + paint(lipgloss.NewStyle(), strings.Repeat(" ", gap)) + reasonText
}

// renderChats lists a task's chats on its card, main first: a state dot, the name and one
// line of what it is doing. Retired chats are counted, and shown after v.
func (model Model) renderChats(task store.Task, innerWidth int) string {
	chats, err := model.application.Store.LoadChats(task.ID)
	if err != nil || len(chats) == 0 {
		return ""
	}
	sort.SliceStable(chats, func(first, second int) bool { return chats[first].Main && !chats[second].Main })
	now := model.application.Now()
	var lines []string
	retired := 0
	for _, chat := range chats {
		if chat.Retired && !model.showRetired {
			retired++
			continue
		}
		dot, color := "○", colorFaint
		switch {
		case chat.Retired:
			dot = "·"
		case store.ChatNeedsPerson(chat, now):
			dot, color = "●", colorYourMove
		case chat.State == store.ChatWorking:
			dot, color = "◐", colorRunning
		}
		name := chat.Name
		if chat.Retired {
			name += " (retired)"
		}
		status := chat.StatusLine
		if status == "" {
			status = chat.NextAction
		}
		line := lipgloss.NewStyle().Foreground(color).Render(dot) + " " + styleText.Render(truncateText(oneLine(name), 20))
		if remaining := innerWidth - lipgloss.Width(line) - 2; status != "" && remaining > 6 {
			line += "  " + styleMuted.Render(truncateText(oneLine(status), remaining))
		}
		lines = append(lines, line)
	}
	if retired > 0 {
		lines = append(lines, styleMuted.Render(fmt.Sprintf("+ %d retired · v to show", retired)))
	}
	if len(chats) == 1 && retired == 0 {
		return ""
	}
	return styleLabel.Render("Chats") + "\n" + strings.Join(lines, "\n")
}

// renderWalkthrough says how far the walkthrough of the selected chat (or the main chat) got.
func (model Model) renderWalkthrough(ranked store.RankedTask) string {
	if ranked.Task.Kind != store.KindCode {
		return ""
	}
	chat, isChatRow := model.selectedChat()
	if !isChatRow || model.rows[model.cursor].Ranked.Task.ID != ranked.Task.ID {
		main, found := store.MainChat(ranked.Chats)
		if !found {
			return ""
		}
		chat = main
	}
	summary := model.application.WalkSummary(ranked.Task.ID, chat.ID)
	text := "not started · w to open"
	if summary.Saved {
		parts := "parts"
		if summary.Explained == 1 {
			parts = "part"
		}
		text = fmt.Sprintf("%s %s explained · %s · w to open", formatCount(summary.Explained), parts, summary.Updated.Format("01/02/06"))
	}
	return styleLabel.Render("Walkthrough: ") + styleMuted.Render(text)
}

// renderRow is one task: selection bar, its number key (1-9), kind, title, a muted hint of
// what is next, and the coloured reason it sits in its group.
func (model Model) renderRow(ranked store.RankedTask, rowIndex, width, titleWidth int, selected bool) string {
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
	marker := paint(lipgloss.NewStyle(), " ")
	if selected {
		marker = paint(styleAccent.Bold(true), "▌")
	}
	number := " "
	if rowIndex < 9 {
		number = strconv.Itoa(rowIndex + 1)
	}
	marker += paint(styleMuted, number) + paint(lipgloss.NewStyle(), " ")
	reasonText := paint(lipgloss.NewStyle().Foreground(reasonColor(ranked)), ranked.Reason+" ")
	if note := model.board.Notes[ranked.Task.ID]; note != "" {
		reasonText = paint(lipgloss.NewStyle().Foreground(colorAttention), "⚠ ") + reasonText
	}
	kind := renderKindTag(ranked.Task.Kind, background)
	room := width - lipgloss.Width(marker) - lipgloss.Width(kind) - lipgloss.Width(reasonText) - 2
	title := truncateText(oneLine(ranked.Task.Title), min(titleWidth, room))
	middle := paint(styleText, title)
	status, next := store.ShownStatus(ranked.Task, ranked.Chats, model.application.Now())
	hint := next
	if hint == "" {
		hint = status
	}
	padding := max(0, min(titleWidth, room)-lipgloss.Width(title))
	if remaining := room - lipgloss.Width(title) - padding - 2; hint != "" && remaining > 6 {
		middle += paint(styleMuted, strings.Repeat(" ", padding+2)+truncateText(oneLine(hint), remaining))
	}
	gap := max(1, width-lipgloss.Width(marker)-lipgloss.Width(kind)-lipgloss.Width(middle)-lipgloss.Width(reasonText))
	return marker + kind + middle + paint(lipgloss.NewStyle(), strings.Repeat(" ", gap)) + reasonText
}

func (model Model) renderBrokenLines() []string {
	var problems []string
	for _, problem := range model.board.Problems {
		problems = append(problems, problem)
	}
	for _, broken := range model.board.Broken {
		problems = append(problems, broken.ID+": "+broken.Reason)
	}
	if len(problems) == 0 {
		return nil
	}
	lines := []string{"", "  " + lipgloss.NewStyle().Foreground(colorYourMove).Bold(true).Render("BROKEN") +
		styleMuted.Render(fmt.Sprintf(" · %d", len(problems)))}
	for _, problem := range problems {
		lines = append(lines, "  "+styleError.Render("! "+problem))
	}
	return lines
}

// renderCard is the selected task: why it is where it is, its details, recent activity and
// boxed buttons for everything that can be done to it.
func (model Model) renderCard(width, height int) string {
	ranked, ok := model.cardRanked()
	if !ok || height < 6 {
		return ""
	}
	innerWidth := width - 6
	var card string
	for level := cardFull; level <= cardSmallest; level++ {
		card = renderCardFrame(model.cardSections(ranked, innerWidth, level), width)
		if lipgloss.Height(card) <= height {
			return card
		}
	}
	return lipgloss.NewStyle().MaxHeight(height).Render(card)
}

func renderCardFrame(sections []string, width int) string {
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(colorFaint).
		Padding(1, 2).Width(width - 2).Render(strings.Join(sections, "\n\n"))
}

// cardSections are the card's blocks in priority order; the last is always the buttons,
// and the ones before it are dropped first when the card does not fit.
func (model Model) cardSections(ranked store.RankedTask, innerWidth int, level cardLevel) []string {
	task := ranked.Task
	fieldValue := func(value string) string {
		if level >= cardOneLineFields {
			return truncateText(oneLine(value), innerWidth-cardLabelWidth)
		}
		return value
	}
	kind := renderKindTag(task.Kind, nil)
	title := styleTitle.Render(truncateText(oneLine(task.Title), innerWidth-lipgloss.Width(kind)-1))
	headline := lipgloss.JoinHorizontal(lipgloss.Top, title,
		strings.Repeat(" ", max(1, innerWidth-lipgloss.Width(title)-lipgloss.Width(kind))), kind)
	why := lipgloss.NewStyle().Foreground(reasonColor(ranked)).Render(whyText(ranked))
	status, next := store.ShownStatus(task, ranked.Chats, model.application.Now())
	details := []string{
		cardField("Status", fieldValue(valueOrDash(status)), innerWidth),
		cardField("Next", fieldValue(valueOrDash(next)), innerWidth),
		cardField("Due", formatDue(task)+styleMuted.Render("   Priority ")+styleText.Render(priorityName(task.Priority)), innerWidth),
	}
	if task.Worktree != nil && level < cardOneLineFields {
		details = append(details, cardField("Where",
			truncatePathFromLeft(tildePath(*task.Worktree), innerWidth-cardLabelWidth), innerWidth))
	}
	if note := model.board.Notes[task.ID]; note != "" {
		details = append(details, lipgloss.NewStyle().Foreground(colorAttention).Render("⚠ "+note))
	}
	sections := []string{headline + "\n" + why, strings.Join(details, "\n")}
	if chats := model.renderChats(task, innerWidth); chats != "" && level < cardOneLineFields {
		sections = append(sections, chats)
	}
	if walkthrough := model.renderWalkthrough(ranked); walkthrough != "" && level < cardOneLineFields {
		sections = append(sections, walkthrough)
	}
	if summary := model.renderSummary(task, innerWidth); summary != "" && level < cardNoSummary {
		sections = append(sections, summary)
	}
	if recent := model.renderRecent(innerWidth); recent != "" && task.ID == model.selectedID && level < cardNoRecent {
		sections = append(sections, recent)
	}
	main, more := model.cardButtons(ranked)
	buttons := lipgloss.JoinVertical(lipgloss.Left, flowButtons(main, innerWidth), flowButtons(more, innerWidth))
	if level >= cardOneButtonRow {
		buttons = flowButtons(main, innerWidth)
	}
	return append(sections, buttons)
}

// cardLevel is how much a card gives up to fit: first Recent, then Summary, then Status and
// Next shrink to one line (and Where goes), then the second row of buttons (their keys still
// work).
type cardLevel int

const (
	cardFull cardLevel = iota
	cardNoRecent
	cardNoSummary
	cardOneLineFields
	cardOneButtonRow
	cardSmallest = cardOneButtonRow
)

// summaryLines is how much of the brief the card shows.
const summaryLines = 6

// renderSummary shows the first paragraph of the task's brief (its "About:" part, label
// removed, without markdown): what the task is about, not the handoff that follows it.
func (model Model) renderSummary(task store.Task, innerWidth int) string {
	brief := model.application.BriefText(task.ID)
	var lines []string
	for _, line := range strings.Split(brief, "\n") {
		cleaned := strings.TrimSpace(strings.NewReplacer("**", "", "__", "", "`", "").Replace(line))
		if cleaned == "" && len(lines) > 0 {
			break
		}
		cleaned = strings.TrimSpace(strings.TrimPrefix(cleaned, "About:"))
		if cleaned == "" || strings.HasPrefix(cleaned, "Goal: "+task.Title) {
			continue
		}
		wrapped := styleText.Width(innerWidth).Render(cleaned)
		lines = append(lines, strings.Split(wrapped, "\n")...)
		if len(lines) >= summaryLines {
			lines = append(lines[:summaryLines-1], styleMuted.Render(truncateText(ansi.Strip(lines[summaryLines-1]), innerWidth-1)+"…"))
			break
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return styleLabel.Render("Summary") + "\n" + strings.Join(lines, "\n")
}

func (model Model) renderRecent(innerWidth int) string {
	if len(model.activity) == 0 {
		return ""
	}
	lines := []string{styleLabel.Render("Recent")}
	for _, activity := range model.activity {
		stamp := styleMuted.Render(activity.Time.Format("01/02/06 15:04") + "  ")
		lines = append(lines, stamp+styleText.Render(truncateText(oneLine(activity.Text), innerWidth-lipgloss.Width(stamp))))
	}
	return strings.Join(lines, "\n")
}

// cardButtons lists the actions on a task in two rows: the main ones (the primary is what
// Enter does) and the housekeeping ones.
func (model Model) cardButtons(ranked store.RankedTask) ([]string, []string) {
	task := ranked.Task
	needsLabel := "⚑ Needs me"
	if task.NeedsMe {
		needsLabel = "⚑ Unflag"
	}
	type button struct {
		action  string
		label   string
		variant buttonVariant
	}
	main := []button{{"update", "✎ Update", buttonPrimary}, {"needs", needsLabel, buttonSecondary}}
	if task.Kind == store.KindCode {
		main = []button{{"open", "▶ Open chat", buttonPrimary}, {"update", "✎ Update", buttonSecondary},
			{"needs", needsLabel, buttonSecondary}, {"chat", "+ Chat", buttonSecondary}}
	}
	more := []button{{"edit", "✐ Details", buttonSecondary}, {"park", "⏸ Park", buttonSecondary},
		{"done", "✓ Done", buttonSecondary}, {"link", "☰ Chats", buttonSecondary}}
	if task.Kind == store.KindCode {
		handoffLabel := "⇢ Handoff"
		if model.handoffSuggested(ranked) {
			handoffLabel = "⇢ Handoff (suggested)"
		}
		more = append(more, button{"handoff", handoffLabel, buttonSecondary})
	}
	render := func(buttons []button) []string {
		var rendered []string
		for _, entry := range buttons {
			rendered = append(rendered, model.zones.Mark("btn:"+entry.action, renderButton(entry.label, entry.variant)))
		}
		return rendered
	}
	return render(main), render(more)
}

// handoffSuggested reports whether the chat h would hand off (the selected chat row's chat, else
// the task's main chat) has grown long or old enough to start fresh.
func (model Model) handoffSuggested(ranked store.RankedTask) bool {
	chat, isChatRow := model.selectedChat()
	if !isChatRow || model.rows[model.cursor].Ranked.Task.ID != ranked.Task.ID {
		main, found := store.MainChat(ranked.Chats)
		if !found {
			return false
		}
		chat = main
	}
	return model.application.HandoffSuggested(ranked.Task, chat)
}

func cardField(label, value string, innerWidth int) string {
	return lipgloss.JoinHorizontal(lipgloss.Top,
		styleMuted.Width(cardLabelWidth).Render(label),
		styleText.Width(innerWidth-cardLabelWidth).Render(value))
}

// whyText says in plain words why the task sits in its group.
func whyText(ranked store.RankedTask) string {
	reason := ranked.Reason
	isCode := ranked.Task.Kind == store.KindCode && ranked.Task.Worktree != nil
	waitingOn := "others"
	if ranked.Task.WaitingOn != "" {
		waitingOn = ranked.Task.WaitingOn
	}
	for _, chat := range ranked.Chats {
		if waitingOn == "others" && chat.WaitingOn != "" {
			waitingOn = chat.WaitingOn
		}
	}
	switch ranked.Group {
	case store.GroupNeedsYou:
		switch {
		case strings.Contains(reason, "chats need you") || strings.Contains(reason, "chats needs you"):
			return "Your move · " + reason
		case reason == "your move":
			return "Your move · the agent finished and it's your turn"
		case reason == "asks you":
			return "Your move · the agent is asking you something"
		case reason == "needs permission":
			return "Your move · the agent needs your permission"
		case strings.HasPrefix(reason, "waiting on you") && isCode && ranked.Task.AgentState == store.AgentIdle:
			return "Your move · the agent is waiting for you"
		case strings.HasPrefix(reason, "waiting on you"):
			return "Your move"
		case reason == "time to check back":
			return "Time to check back on " + waitingOn
		case strings.HasPrefix(reason, "untouched"):
			return "Needs a look · " + strings.Replace(reason, "untouched", "untouched for", 1)
		default:
			return "Back on your list · " + reason
		}
	case store.GroupInProgress:
		switch {
		case strings.HasPrefix(reason, "back "):
			return "Waiting on " + waitingOn + " · check back " + strings.TrimPrefix(reason, "back ")
		case reason == "agent working":
			return "Agent working on it now"
		case strings.Contains(reason, " working"):
			return "Agents working · " + reason
		case strings.HasPrefix(reason, "waiting on "):
			return "Waiting on " + waitingOn
		case isCode:
			return "Agent idle · " + reason
		}
		return "In progress · " + reason
	default:
		if strings.HasPrefix(reason, "wakes ") {
			return "Parked · back " + strings.TrimPrefix(reason, "wakes ")
		}
		return "Parked · until you resume it"
	}
}

// renderFooter shows the last outcome when there is one, and the keys otherwise.
func (model Model) renderFooter(width int) string {
	if model.message != "" {
		style, icon := styleSuccess, "✓ "
		if model.messageIsError {
			style, icon = styleError, "! "
		}
		return " " + truncateText(style.Render(icon+oneLine(model.message)), width-2)
	}
	hints := [][2]string{{"↑↓", "move"}, {"1-9", "pick"}, {"⏎", "open"}, {"u", "update"}, {"e", "details"}, {"p", "park"},
		{"d", "done"}, {"X", "delete"}, {"n", "needs me"}, {"s", "new chat"}, {"h", "handoff"}, {"w", "walk through"}, {"a", "new"}, {"i", "import"}, {"c", "ask"},
		{"/", "search"}, {"q", "leave"}}
	if _, isChatRow := model.selectedChat(); isChatRow && model.form == nil && !model.searching {
		hints = [][2]string{{"↑↓", "move"}, {"1-9", "pick"}, {"⏎", "open chat"}, {"m", "move here"}, {"w", "walk through"}, {"n", "done with it"},
			{"x", "retire"}, {"h", "handoff"}, {"s", "new chat"}, {"u", "update task"}, {"q", "leave"}}
	}
	switch {
	case model.form != nil && model.form.kind == formLinkChat:
		hints = [][2]string{{"type", "to search"}, {"↑↓", "choose"}, {"⏎", "open"}, {"esc", "cancel"}}
	case model.form != nil && model.form.kind == formImport:
		hints = [][2]string{{"type", "to search"}, {"↑↓", "choose"}, {"tab", "repo"}, {"⏎", "import"}, {"esc", "cancel"}}
	case model.form != nil:
		hints = [][2]string{{"tab", "next field"}, {"⏎", "save"}, {"esc", "cancel"}}
	case model.searching:
		hints = [][2]string{{"type", "to filter"}, {"⏎", "keep"}, {"esc", "clear"}}
	}
	var parts []string
	for _, hint := range hints {
		parts = append(parts, styleText.Bold(true).Render(hint[0])+" "+styleMuted.Render(hint[1]))
	}
	return " " + truncateText(strings.Join(parts, "  "), width-2)
}

// overlayCentered draws foreground in the middle of background, which is dimmed to plain
// faint text so the dialog stands out and nothing behind it can be clicked.
func overlayCentered(background, foreground string, width int) string {
	backgroundLines := strings.Split(background, "\n")
	for index, line := range backgroundLines {
		backgroundLines[index] = ansi.Strip(line)
	}
	foregroundLines := strings.Split(foreground, "\n")
	foregroundWidth := lipgloss.Width(foreground)
	top := max(0, (len(backgroundLines)-len(foregroundLines))/2)
	left := max(0, (width-foregroundWidth)/2)
	for index, line := range backgroundLines {
		offset := index - top
		if offset < 0 || offset >= len(foregroundLines) {
			backgroundLines[index] = styleFaint.Render(line)
			continue
		}
		before := ansi.Truncate(line, left, "")
		before += strings.Repeat(" ", left-ansi.StringWidth(before))
		after := ansi.TruncateLeft(line, left+foregroundWidth, "")
		backgroundLines[index] = styleFaint.Render(before) + foregroundLines[offset] + styleFaint.Render(after)
	}
	return strings.Join(backgroundLines, "\n")
}

func scrollWindow(lines []string, focusLine, height int) []string {
	if height <= 0 || len(lines) <= height {
		return lines
	}
	start := max(0, min(focusLine-height/3, len(lines)-height))
	return lines[start : start+height]
}

func priorityName(priority int) string {
	switch priority {
	case 1:
		return "High"
	case 0, 2:
		return "Normal"
	case 3:
		return "Low"
	}
	return fmt.Sprintf("P%d", priority)
}

// truncatePathFromLeft keeps the end of a path, which names the worktree, when it is too long.
func truncatePathFromLeft(path string, width int) string {
	if ansi.StringWidth(path) <= width || width < 2 {
		return path
	}
	return "…" + ansi.TruncateLeft(path, ansi.StringWidth(path)-width+1, "")
}

func tildePath(path string) string {
	if userHome, err := os.UserHomeDir(); err == nil && strings.HasPrefix(path, userHome) {
		return "~" + strings.TrimPrefix(path, userHome)
	}
	return path
}

func valueOrDash(value string) string {
	if value == "" {
		return "—"
	}
	return value
}

// formatCount writes a count with commas between thousands (1,234).
func formatCount(count int) string {
	digits := strconv.Itoa(count)
	if count < 0 {
		return "-" + formatCount(-count)
	}
	var grouped []string
	for len(digits) > 3 {
		grouped = append([]string{digits[len(digits)-3:]}, grouped...)
		digits = digits[:len(digits)-3]
	}
	return strings.Join(append([]string{digits}, grouped...), ",")
}
