package tui

import (
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"taskdeck/internal/app"
	"taskdeck/internal/store"
)

// formKind says which flow a dialog submits to.
type formKind int

const (
	formNewTask formKind = iota
	formPark
	formDone
	formUpdate
	formEdit
	formImport
	formLinkChat
	formNewChat
	formHandoff
	formRetireChat
	formOrcaChecklist
	formDelete
	formRemoveWorktree
)

type fieldKind int

const (
	fieldText fieldKind = iota
	fieldChoice
	fieldList
)

type choiceOption struct {
	value string
	label string
}

// formField is one labelled input: a text box or a row of clickable chips. visible hides
// fields that do not apply, such as the repo for a non-code task.
type formField struct {
	key     string
	label   string
	kind    fieldKind
	editor  lineEditor
	options []choiceOption
	chosen  int
	list    *listState
	visible func(current *form) bool
}

// form is a centred dialog: fields, Cancel and a submit button. Enter submits from any
// field, tab and the arrows move between fields, esc cancels.
type form struct {
	kind        formKind
	title       string
	subtitle    string
	fields      []*formField
	focus       int
	submitLabel string
	danger      bool
	err         string
	targetID    string
	chatID      string
	listedRepo  string
	// orcaWorktrees are the checklist's worktrees, one choice field each, keyed by path.
	orcaWorktrees []app.OrcaWorktree
	// task is the task a follow-up question is about (it may be in history already).
	task *store.Task
}

// formAction is what a key did to a form.
type formAction int

const (
	formEditing formAction = iota
	formSubmitted
	formCancelled
)

func textField(key, label, initial, placeholder string) *formField {
	return &formField{key: key, label: label, kind: fieldText, editor: newLineEditor(initial, placeholder)}
}

func choiceField(key, label string, options []choiceOption, chosenValue string) *formField {
	field := &formField{key: key, label: label, kind: fieldChoice, options: options}
	for index, option := range options {
		if option.value == chosenValue {
			field.chosen = index
		}
	}
	return field
}

func (current *form) visibleFields() []*formField {
	var fields []*formField
	for _, field := range current.fields {
		if field.visible == nil || field.visible(current) {
			fields = append(fields, field)
		}
	}
	return fields
}

func (current *form) focusedField() *formField {
	fields := current.visibleFields()
	if len(fields) == 0 {
		return nil
	}
	current.focus = min(current.focus, len(fields)-1)
	return fields[current.focus]
}

func (current *form) field(key string) *formField {
	for _, field := range current.fields {
		if field.key == key {
			return field
		}
	}
	return nil
}

// text is a text field's trimmed value.
func (current *form) text(key string) string {
	if field := current.field(key); field != nil {
		return field.editor.value()
	}
	return ""
}

// choice is a choice field's selected value.
func (current *form) choice(key string) string {
	if field := current.field(key); field != nil && len(field.options) > 0 {
		return field.options[field.chosen].value
	}
	return ""
}

func (current *form) moveFocus(step int) {
	count := len(current.visibleFields())
	if count == 0 {
		return
	}
	current.focus = (current.focus + step + count) % count
}

func (current *form) focusField(key string) {
	for index, field := range current.visibleFields() {
		if field.key == key {
			current.focus = index
		}
	}
}

// handleKey routes a key to the form. A confirmation (no fields) also takes y and n.
func (current *form) handleKey(key tea.KeyMsg) formAction {
	switch key.String() {
	case "esc", "ctrl+c":
		return formCancelled
	case "enter":
		return formSubmitted
	case "tab":
		current.moveFocus(1)
		return formEditing
	case "shift+tab":
		current.moveFocus(-1)
		return formEditing
	}
	field := current.focusedField()
	if field != nil && field.kind == fieldList {
		field.list.handleKey(key)
		current.err = ""
		return formEditing
	}
	switch key.String() {
	case "down":
		current.moveFocus(1)
		return formEditing
	case "up":
		current.moveFocus(-1)
		return formEditing
	}
	if field == nil {
		switch key.String() {
		case "y":
			return formSubmitted
		case "n":
			return formCancelled
		}
		return formEditing
	}
	if field.kind == fieldChoice {
		field.handleChoiceKey(key)
		return formEditing
	}
	field.editor.handleKey(key)
	current.err = ""
	return formEditing
}

// handleChoiceKey moves between chips with the arrows or space, or jumps to the chip whose
// label starts with the typed letter (c, r, e, o for kinds).
func (field *formField) handleChoiceKey(key tea.KeyMsg) {
	switch key.String() {
	case "left", "h":
		field.chosen = (field.chosen - 1 + len(field.options)) % len(field.options)
		return
	case "right", "l", " ":
		field.chosen = (field.chosen + 1) % len(field.options)
		return
	}
	if key.Type != tea.KeyRunes || len(key.Runes) != 1 {
		return
	}
	typed := unicode.ToLower(key.Runes[0])
	for index, option := range field.options {
		if first := []rune(option.label); len(first) > 0 && unicode.ToLower(first[0]) == typed {
			field.chosen = index
			return
		}
	}
}

// formWidth fits the dialog to the screen without letting it sprawl.
func formWidth(screenWidth int) int {
	return max(36, min(66, screenWidth-6))
}

// render draws the dialog and marks every clickable part for the mouse.
func (current *form) render(screenWidth int, marks marker) string {
	width := formWidth(screenWidth)
	innerWidth := width - 6
	lines := []string{styleTitle.Render(current.title)}
	if current.subtitle != "" {
		lines = append(lines, styleMuted.Width(innerWidth).Render(current.subtitle))
	}
	focused := current.focusedField()
	for _, field := range current.visibleFields() {
		isFocused := field == focused
		labelStyle := styleLabel
		if isFocused {
			labelStyle = labelStyle.Foreground(colorAccent)
		}
		lines = append(lines, "", labelStyle.Render(field.label))
		if field.kind == fieldList {
			lines = append(lines, field.list.render(innerWidth, isFocused, marks, field.key))
			continue
		}
		if field.kind == fieldChoice {
			var chips []string
			for index, option := range field.options {
				chips = append(chips, marks("chip:"+field.key+":"+option.value,
					renderChip(option.label, index == field.chosen)))
			}
			lines = append(lines, marks("field:"+field.key, strings.Join(chips, " ")))
			continue
		}
		box := renderInputBox(field.editor.render(innerWidth-4, isFocused), innerWidth, isFocused)
		lines = append(lines, marks("field:"+field.key, box))
	}
	if current.err != "" {
		lines = append(lines, "", styleError.Width(innerWidth).Render("! "+current.err))
	}
	submitVariant := buttonPrimary
	if current.danger {
		submitVariant = buttonDanger
	}
	buttons := lipgloss.JoinHorizontal(lipgloss.Top,
		marks("form:cancel", renderButton("Cancel", buttonSecondary)), " ",
		marks("form:submit", renderButton(current.submitLabel+" ⏎", submitVariant)))
	lines = append(lines, "", lipgloss.PlaceHorizontal(innerWidth, lipgloss.Right, buttons))
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(colorAccent).
		Padding(1, 2).Width(width - 2).Render(lipgloss.JoinVertical(lipgloss.Left, lines...))
}

// marker wraps rendered text in a click zone.
type marker func(id, rendered string) string

var kindOptions = []choiceOption{
	{store.KindCode, "Code"}, {store.KindReview, "Review"}, {store.KindEmail, "Email"},
	{store.KindOther, "Other"},
}

func isCodeKind(current *form) bool { return current.choice("kind") == store.KindCode }

func isNotCodeKind(current *form) bool { return !isCodeKind(current) }

func newTaskForm(rememberedRepo string) *form {
	repo := textField("repo", "Repo folder", rememberedRepo, "/path/to/a/local/git/checkout")
	repo.visible = isCodeKind
	start := choiceField("start", "When it opens", []choiceOption{
		{"start", "Start investigating"}, {"wait", "Wait for my instruction"}}, "start")
	start.visible = isCodeKind
	next := textField("next", "Next action (optional)", "", "what you will do next")
	next.visible = isNotCodeKind
	return &form{
		kind:  formNewTask,
		title: "New task",
		fields: []*formField{
			choiceField("kind", "Kind", kindOptions, store.KindOther),
			textField("title", "Title", "", "e.g. Send update to Priya"),
			textField("ticket", "Ticket text or link (optional)", "", "paste here"),
			next, repo, start,
		},
		focus:       1,
		submitLabel: "Create",
	}
}

func parkForm(task store.Task) *form {
	notePlaceholder := "what's the state? (optional)"
	if task.Kind == store.KindCode {
		notePlaceholder = "leave empty to use the agent's last message"
	}
	return &form{
		kind:     formPark,
		title:    "Park",
		subtitle: task.Title,
		fields: []*formField{
			textField("note", "Note", "", notePlaceholder),
			textField("wake", "Wake me (optional)", "", "thu 09:00 · +2h · 12/10/26 09:00"),
		},
		submitLabel: "⏸ Park",
		targetID:    task.ID,
	}
}

func doneForm(task store.Task) *form {
	subtitle := "It leaves the list and moves to the archive."
	if task.Worktree != nil {
		subtitle += " Its worktree and chat history stay on disk."
	}
	return &form{
		kind:        formDone,
		title:       "Archive “" + task.Title + "”?",
		subtitle:    subtitle,
		submitLabel: "✓ Archive",
		danger:      true,
		targetID:    task.ID,
	}
}

// checklistOptions are what can happen to an Orca worktree no task holds.
var checklistOptions = []choiceOption{{"leave", "Leave"}, {"bring", "Bring in"}, {"delete", "Delete"}, {"ignore", "Ignore"}}

// checklistForm sorts Orca's worktrees that belong to no task: bring each in as a task, delete
// it from Orca, ignore it for good, or leave it for later. unsaved says what each would lose.
func checklistForm(worktrees []app.OrcaWorktree, unsaved map[string]string) *form {
	current := &form{kind: formOrcaChecklist, title: "Orca worktrees not in taskdeck",
		subtitle:    "For each one: bring it in as a task, delete it from Orca, or ignore it for good. ←→ choose · ⏎ apply · esc later",
		submitLabel: "Apply", orcaWorktrees: worktrees}
	for _, worktree := range worktrees {
		label := worktree.Name
		if lost := unsaved[worktree.Path]; lost != "" {
			label += " · " + lost
		}
		current.fields = append(current.fields, choiceField(worktree.Path, label, checklistOptions, "leave"))
	}
	return current
}

// deleteForm confirms throwing a task away, naming the unsaved work its worktree would lose.
func deleteForm(task store.Task, unsaved string) *form {
	subtitle := "It goes to history"
	if task.InOrca {
		subtitle += " and its Orca worktree is removed"
	}
	if unsaved != "" {
		subtitle += ", losing " + unsaved
	}
	return &form{kind: formDelete, title: "Delete “" + task.Title + "”?", subtitle: subtitle + ".", submitLabel: "✕ Delete",
		danger: true, targetID: task.ID}
}

// removeWorktreeForm asks, after Done, whether to remove a worktree that still has unsaved work.
func removeWorktreeForm(task store.Task, unsaved string) *form {
	return &form{kind: formRemoveWorktree, title: "Remove the worktree of “" + task.Title + "” anyway?",
		subtitle: "It has " + unsaved + ". Cancel keeps the folder and its Orca entry.", submitLabel: "Remove anyway",
		danger: true, targetID: task.ID, task: &task}
}

// quickOptions answer Update in one click; "words" means read what was typed instead.
var quickOptions = []choiceOption{
	{"words", "My words"}, {"mine", "Mine"}, {"wait15", "Wait 15m"}, {"wait60", "Wait 1h"},
	{"tomorrow", "Tomorrow"},
}

// updateForm asks what happened, in plain words, which are read into status, whose move it
// is and when to check back; the quick choices skip the typing for the common answers.
func updateForm(task store.Task) *form {
	return &form{
		kind:     formUpdate,
		title:    "Update",
		subtitle: task.Title,
		fields: []*formField{
			textField("text", "What happened?", "", "e.g. released the hold, waiting on CI, check in 15 min"),
			choiceField("quick", "Or just pick", quickOptions, "words"),
		},
		submitLabel: "Save",
		targetID:    task.ID,
	}
}

var priorityOptions = []choiceOption{{"1", "High"}, {"2", "Normal"}, {"3", "Low"}}

func editForm(task store.Task) *form {
	due := ""
	if task.Due != nil {
		due = task.Due.Format("01/02/06 15:04")
	}
	priority := "2"
	if task.Priority >= 1 && task.Priority <= 3 {
		priority = string(rune('0' + task.Priority))
	}
	return &form{
		kind:     formEdit,
		title:    "Details",
		subtitle: task.Title,
		fields: []*formField{
			textField("title", "Title", task.Title, ""),
			textField("next", "Next action", task.NextAction, "what happens next"),
			textField("due", "Due (empty for none)", due, "12/10/26 17:00 · fri · tomorrow 17:00"),
			choiceField("priority", "Priority", priorityOptions, priority),
		},
		submitLabel: "Save",
		targetID:    task.ID,
	}
}

// importForm asks which existing worktree to bring in: the repo to look in (enter looks
// again after changing it) and a searchable list of its worktrees that are not tasks yet.
func importForm(repo string, screenHeight int) *form {
	worktrees := &formField{key: "worktree", label: "Worktree", kind: fieldList,
		list: newListState(max(3, min(10, screenHeight-24)), "type to search branches and folders")}
	worktrees.list.status = "Type the repo folder above and press enter."
	focus := 0
	if repo != "" {
		focus = 1
	}
	return &form{
		kind:     formImport,
		title:    "Import a worktree",
		subtitle: "It becomes a parked code task, with its Claude chats linked and a brief written.",
		fields: []*formField{
			textField("repo", "Repo (enter to look again)", repo, "/path/to/a/local/git/checkout"),
			worktrees,
		},
		focus:       focus,
		submitLabel: "⇣ Import",
	}
}

// linkChatForm lists the task's chats and other recent ones; the chosen chat becomes the
// task's chat (linked if it was not) and opens. The list fills in once recent chats have been
// searched for mentions of the task's folder.
func linkChatForm(task store.Task, screenHeight int) *form {
	chats := &formField{key: "chat", label: "Chat", kind: fieldList,
		list: newListState(max(3, min(10, screenHeight-22)), "search titles and folders, or paste a session id")}
	chats.list.status = "Looking through your chats…"
	return &form{
		kind:        formLinkChat,
		title:       "Open a chat",
		subtitle:    "Pick the chat for " + task.Title + ". It becomes this task's chat and opens.",
		fields:      []*formField{chats},
		submitLabel: "▶ Open",
		targetID:    task.ID,
	}
}

// formatDue renders a due date the way the edit form accepts it back.
func formatDue(task store.Task) string {
	if task.Due == nil {
		return "—"
	}
	return task.Due.Format("01/02/06 15:04")
}

// newChatForm asks for a sub-chat of the task: a name, where it works, and a short brief it
// starts from (not a copy of another chat).
func newChatForm(task store.Task) *form {
	return &form{
		kind:     formNewChat,
		title:    "New chat",
		subtitle: task.Title,
		fields: []*formField{
			textField("name", "Name", "", "e.g. api fix"),
			choiceField("where", "Works in", []choiceOption{{"own", "Its own worktree"}, {"same", "This folder"}}, "own"),
			textField("brief", "Brief", "", "goal, what's done, the next action, key files"),
		},
		submitLabel: "+ Start chat",
		targetID:    task.ID,
	}
}

// handoffForm replaces a chat with a fresh one from a brief; left empty, taskdeck writes the
// brief from the chat.
func handoffForm(task store.Task, chat store.Chat) *form {
	return &form{
		kind:     formHandoff,
		title:    "Hand off “" + chat.Name + "”",
		subtitle: "A fresh chat starts from a short brief; this one is retired and its window closed.",
		fields: []*formField{
			textField("brief", "Brief", "", "leave empty and taskdeck writes it from the chat"),
		},
		submitLabel: "⇢ Hand off",
		targetID:    task.ID,
		chatID:      chat.ID,
	}
}

// retireChatForm confirms retiring a chat.
func retireChatForm(task store.Task, chat store.Chat) *form {
	return &form{
		kind:        formRetireChat,
		title:       "Retire “" + chat.Name + "”?",
		subtitle:    "It leaves the list and its window closes. Its transcript and worktree stay; restore it any time.",
		submitLabel: "Retire",
		danger:      true,
		targetID:    task.ID,
		chatID:      chat.ID,
	}
}
