package tui

import (
	"context"

	tea "github.com/charmbracelet/bubbletea"

	"taskdeck/internal/app"
	"taskdeck/internal/store"
)

const addKindLabel = "kind: [c]ode [r]eview [e]mail [o]ther (enter = other, esc = cancel)"

const addStartLabel = "[s]tart investigation or [w]ait for my instruction (esc = cancel)"

var kindKeys = map[string]string{
	"c": store.KindCode, "r": store.KindReview, "e": store.KindEmail, "o": store.KindOther,
	"enter": store.KindOther,
}

// isChoiceMode reports whether the prompt takes a single key rather than a line of text.
func isChoiceMode(mode inputMode) bool {
	return mode == modeAddKind || mode == modeAddStart || mode == modeConfirmDone
}

func (model *Model) openPrompt(mode inputMode, targetID, label string) {
	model.openPromptWithValue(mode, targetID, label, "")
}

func (model *Model) openPromptWithValue(mode inputMode, targetID, label, initial string) {
	model.mode = mode
	model.targetID = targetID
	model.editor = newLineEditor(label, initial)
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
	if model.mode == modeFilter {
		return model.updateFilter(outcome)
	}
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
		if model.draft.Kind == store.KindCode {
			model.openPromptWithValue(modeAddRepo, "", "repo: ", model.application.RememberedRepo())
			return model, nil
		}
		model.openPrompt(modeAddNextAction, "", "next action (optional): ")
		return model, nil
	case modeAddRepo:
		if model.editor.value() == "" {
			model.message = "error: a code task needs a repo"
			return model, nil
		}
		model.draft.Repo = model.editor.value()
		model.openChoice(modeAddStart, addStartLabel)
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
	case modeAddStart:
		if pressed == "s" || pressed == "w" {
			model.draft.StartInvestigation = pressed == "s"
			return model.submitAdd()
		}
	case modeConfirmDone:
		model.mode = modeList
		if pressed != "y" {
			model.message = "cancelled"
			return model, nil
		}
		return model, model.markDone(model.targetID)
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

// updateFilter narrows the list as the search is typed; enter keeps it and esc clears it.
func (model Model) updateFilter(outcome editorOutcome) (tea.Model, tea.Cmd) {
	model.filter = model.editor.value()
	switch outcome {
	case editorCancelled:
		model.filter = ""
		model.mode = modeList
	case editorSubmitted:
		model.mode = modeList
	}
	model.rebuildRows()
	return model, nil
}

func (model Model) markDone(id string) tea.Cmd {
	application := model.application
	return runOperation(func() (operationFinishedMessage, error) {
		task, err := application.Done(id)
		if err != nil {
			return operationFinishedMessage{}, err
		}
		return operationFinishedMessage{text: app.DescribeDone(*task)}, nil
	})
}

func (model Model) toggleNeedsMe(id string) tea.Cmd {
	application := model.application
	return runOperation(func() (operationFinishedMessage, error) {
		task, err := application.ToggleNeedsMe(id)
		if err != nil {
			return operationFinishedMessage{}, err
		}
		state := "no longer needs you"
		if task.NeedsMe {
			state = "marked as needing you"
		}
		return operationFinishedMessage{text: task.Title + " " + state}, nil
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
	if request.Kind == store.KindCode {
		model.message = "creating the worktree and starting claude for " + request.Title + "…"
	}
	return model, runOperation(func() (operationFinishedMessage, error) {
		result, err := application.Add(context.Background(), request)
		if err != nil {
			return operationFinishedMessage{}, err
		}
		return operationFinishedMessage{text: result.Message, selectID: result.Task.ID}, nil
	})
}
