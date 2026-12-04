package tui

import (
	"context"

	tea "github.com/charmbracelet/bubbletea"

	"taskdeck/internal/app"
	"taskdeck/internal/store"
)

const addKindLabel = "kind: [c]ode [r]eview [e]mail [o]ther (enter = other, esc = cancel)"

var kindKeys = map[string]string{
	"c": store.KindCode, "r": store.KindReview, "e": store.KindEmail, "o": store.KindOther,
	"enter": store.KindOther,
}

// isChoiceMode reports whether the prompt takes a single key rather than a line of text.
func isChoiceMode(mode inputMode) bool {
	return mode == modeAddKind
}

func (model *Model) openPrompt(mode inputMode, targetID, label string) {
	model.mode = mode
	model.targetID = targetID
	model.editor = newLineEditor(label, "")
	model.message = ""
}

func (model *Model) openChoice(mode inputMode, label string) {
	model.mode = mode
	model.choiceLabel = label
	model.message = ""
}

func (model Model) promptLine() string {
	if isChoiceMode(model.mode) {
		return model.choiceLabel
	}
	return model.editor.render()
}

func (model Model) handlePromptKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	if isChoiceMode(model.mode) {
		return model.handleChoiceKey(key)
	}
	outcome := model.editor.handleKey(key)
	if outcome == editorEditing {
		return model, nil
	}
	if outcome == editorCancelled {
		model.mode = modeList
		model.message = "cancelled"
		return model, nil
	}
	switch model.mode {
	case modePark:
		return model.submitPark()
	case modeAddTitle:
		return model.submitAddTitle()
	case modeAddTicket:
		model.draft.Ticket = model.editor.value()
		model.openPrompt(modeAddNextAction, "", "next action (optional): ")
		return model, nil
	case modeAddNextAction:
		model.draft.NextAction = model.editor.value()
		return model.submitAdd()
	}
	model.mode = modeList
	return model, nil
}

func (model Model) handleChoiceKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	pressed := key.String()
	if pressed == "esc" || pressed == "ctrl+c" {
		model.mode = modeList
		model.message = "cancelled"
		return model, nil
	}
	switch model.mode {
	case modeAddKind:
		if kind, ok := kindKeys[pressed]; ok {
			model.draft.Kind = kind
			model.openPrompt(modeAddTitle, "", "title ("+kind+"): ")
		}
	}
	return model, nil
}

func (model Model) submitPark() (tea.Model, tea.Cmd) {
	application := model.application
	request, err := app.ParseParkLine(model.editor.value(), application.Now())
	if err != nil {
		model.message = "error: " + err.Error()
		return model, nil
	}
	model.mode = modeList
	targetID := model.targetID
	return model, runOperation(func() (operationFinishedMessage, error) {
		task, err := application.Park(targetID, request)
		if err != nil {
			return operationFinishedMessage{}, err
		}
		return operationFinishedMessage{text: app.DescribePark(*task, application.Now())}, nil
	})
}

func (model Model) resume(id string) tea.Cmd {
	application := model.application
	return runOperation(func() (operationFinishedMessage, error) {
		result, err := application.Resume(context.Background(), id)
		if err != nil {
			return operationFinishedMessage{}, err
		}
		return operationFinishedMessage{text: result.Message, quit: result.AttachCommand != ""}, nil
	})
}

func (model Model) submitAddTitle() (tea.Model, tea.Cmd) {
	if model.editor.value() == "" {
		model.message = "error: a task needs a title"
		return model, nil
	}
	model.draft.Title = model.editor.value()
	model.openPrompt(modeAddTicket, "", "ticket text or link (optional): ")
	return model, nil
}

func (model Model) submitAdd() (tea.Model, tea.Cmd) {
	model.mode = modeList
	application := model.application
	request := model.draft
	model.message = "adding " + request.Title + "…"
	return model, runOperation(func() (operationFinishedMessage, error) {
		result, err := application.Add(request)
		if err != nil {
			return operationFinishedMessage{}, err
		}
		return operationFinishedMessage{text: result.Message, selectID: result.Task.ID}, nil
	})
}
