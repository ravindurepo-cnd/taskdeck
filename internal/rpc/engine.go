package rpc

import (
	"context"
	"strings"
	"time"

	"taskdeck/internal/app"
	"taskdeck/internal/store"
)

// appEngine answers the protocol with the taskdeck app.
type appEngine struct {
	application *app.App
}

// NewEngine backs the protocol with application.
func NewEngine(application *app.App) Engine {
	return appEngine{application: application}
}

func (engine appEngine) Refresh(ctx context.Context) (app.Board, error) {
	return engine.application.RefreshHome(ctx)
}

func (engine appEngine) Now() time.Time { return engine.application.Now() }

func (engine appEngine) OpenChat(ctx context.Context, taskID, chatID string) (string, error) {
	result, err := engine.application.OpenChat(ctx, taskID, chatID, true)
	return result.Message, err
}

func (engine appEngine) NewChat(ctx context.Context, taskID, name string, sameWorktree bool, brief string) (string, error) {
	caller, err := engine.application.CallerFor(taskID, "")
	if err != nil {
		return "", err
	}
	_, message, err := engine.application.NewChat(ctx, app.NewChatRequest{Caller: caller, Name: name, SameWorktree: sameWorktree,
		Brief: brief, Focus: true, Here: true})
	return message, err
}

func (engine appEngine) RetireChat(ctx context.Context, taskID, chatID string) error {
	return engine.application.RetireChat(ctx, taskID, chatID, true)
}

func (engine appEngine) RestoreChat(_ context.Context, taskID, chatID string) error {
	return engine.application.RestoreChat(taskID, chatID)
}

func (engine appEngine) ToggleChatNeed(_ context.Context, taskID, chatID string) error {
	_, err := engine.application.ToggleChatNeed(taskID, chatID)
	return err
}

func (engine appEngine) NewTask(ctx context.Context, request app.AddRequest) (string, error) {
	result, err := engine.application.Add(ctx, request)
	return result.Message, err
}

func (engine appEngine) UpdateTask(ctx context.Context, taskID, words string) (string, error) {
	outcome, err := engine.application.UpdateFromWords(ctx, taskID, words)
	if err != nil {
		return "", err
	}
	return app.DescribeUpdateOutcome(outcome, engine.application.Now()), nil
}

func (engine appEngine) ParkTask(_ context.Context, taskID, note string) (string, error) {
	task, err := engine.application.Park(taskID, app.ParkRequest{Note: note})
	if err != nil {
		return "", err
	}
	return app.DescribePark(*task, engine.application.Now()), nil
}

func (engine appEngine) DoneTask(_ context.Context, taskID string) (string, error) {
	task, err := engine.application.Done(taskID)
	if err != nil {
		return "", err
	}
	return app.DescribeDone(*task), nil
}

func (engine appEngine) EditTask(_ context.Context, taskID string, request app.EditRequest) (string, error) {
	task, err := engine.application.EditTask(taskID, request)
	if err != nil {
		return "", err
	}
	return "updated " + task.Title, nil
}

func (engine appEngine) Handoff(ctx context.Context, taskID, chatID, brief string) (string, error) {
	caller, err := engine.application.CallerFor(taskID, chatID)
	if err != nil {
		return "", err
	}
	_, message, err := engine.application.Handoff(ctx, app.HandoffRequest{Caller: caller, Brief: brief, CloseOldChat: true})
	return message, err
}

// TaskCard builds the card of one task: why it is where it is, the first paragraph of its brief,
// its shown status, recent activity and every chat.
func (engine appEngine) TaskCard(_ context.Context, taskID string) (CardView, error) {
	application := engine.application
	task, err := application.Store.Load(taskID)
	if err != nil {
		return CardView{}, err
	}
	chats, _ := application.Store.LoadChats(taskID)
	now := application.Now()
	_, why, _ := store.ClassifyWithChats(*task, chats, now, application.Config.StaleAfter())
	status, next := store.ShownStatus(*task, chats, now)
	card := CardView{TaskID: task.ID, Title: task.Title, Kind: task.Kind, Ticket: task.Ticket, Why: why,
		Summary: firstParagraph(application.BriefText(taskID)), Status: status, Next: next, Priority: task.Priority}
	if task.Due != nil {
		card.Due = task.Due.Format("01/02/06 15:04")
	}
	for _, activity := range application.RecentActivity(taskID, 3) {
		card.Recent = append(card.Recent, activity.Time.Format("01/02/06 15:04")+" "+activity.Text)
	}
	for _, chat := range chats {
		card.Chats = append(card.Chats, chatViewOf(chat, now))
	}
	return card, nil
}

// firstParagraph is a brief's opening paragraph without its "About:" label.
func firstParagraph(brief string) string {
	var lines []string
	for _, line := range strings.Split(brief, "\n") {
		cleaned := strings.TrimSpace(line)
		if cleaned == "" && len(lines) > 0 {
			break
		}
		if cleaned = strings.TrimSpace(strings.TrimPrefix(cleaned, "About:")); cleaned != "" {
			lines = append(lines, cleaned)
		}
	}
	return strings.Join(lines, " ")
}

func (engine appEngine) OpenHome(ctx context.Context) (string, error) {
	return engine.application.OrcaHome(ctx)
}

func (engine appEngine) WalkHere(ctx context.Context, path string) (app.WalkOpened, error) {
	return engine.application.WalkHere(ctx, path)
}

func (engine appEngine) OpenAssistant(ctx context.Context) error {
	if engine.application.Here == store.SurfaceOrca {
		return engine.application.OpenAssistantInOrca(ctx, false)
	}
	if engine.application.AssistantOpen(ctx) {
		return nil
	}
	_, err := engine.application.ToggleAssistant(ctx)
	return err
}

func (engine appEngine) ClearAssistant(ctx context.Context) error {
	if engine.application.Here == store.SurfaceOrca {
		return engine.application.OpenAssistantInOrca(ctx, true)
	}
	return engine.application.ClearAssistant(ctx)
}

func (engine appEngine) OpenTask(ctx context.Context, taskID string) (string, error) {
	result, err := engine.application.Resume(ctx, taskID)
	return result.Message, err
}

func (engine appEngine) MoveChat(ctx context.Context, taskID, chatID string) (string, error) {
	result, err := engine.application.MoveChatHere(ctx, taskID, chatID)
	return result.Message, err
}

func (engine appEngine) OpenWalk(ctx context.Context, taskID, chatID string) (string, error) {
	return engine.application.OpenWalk(ctx, taskID, chatID)
}

func (engine appEngine) ToggleTaskNeed(_ context.Context, taskID string) (string, error) {
	task, err := engine.application.ToggleNeedsMe(taskID)
	if err != nil {
		return "", err
	}
	if task.NeedsMe {
		return task.Title + " needs you", nil
	}
	return task.Title + " no longer needs you", nil
}
