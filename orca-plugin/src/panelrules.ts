/** What a key press is for: an action on the list, typing, or a dialog or filter step. */
export type KeyRoute = 'action' | 'type' | 'ignore' | 'submit' | 'cancel' | 'press-button' | 'keep-filter' | 'clear-filter'

/** Where a key press lands: the key, the focused element's tag, whether a dialog is open, and whether Cmd, Ctrl or Alt is held. */
export interface KeyPress {
  key: string
  targetTag: string
  inDialog: boolean
  modified: boolean
}

/** Routes a key press: text fields keep their typing, Enter on a button presses it, and list actions only fire when nothing takes text. */
export function routeKey(press: KeyPress): KeyRoute {
  const tag = press.targetTag.toUpperCase()
  if (press.inDialog) {
    if (press.key === 'Escape') {
      return 'cancel'
    }
    if (press.key !== 'Enter') {
      return 'type'
    }
    if (tag === 'BUTTON') {
      return 'press-button'
    }
    if (tag === 'TEXTAREA') {
      return press.modified ? 'submit' : 'type'
    }
    return 'submit'
  }
  if (tag === 'INPUT' || tag === 'TEXTAREA') {
    if (press.key === 'Enter') {
      return 'keep-filter'
    }
    return press.key === 'Escape' ? 'clear-filter' : 'type'
  }
  return press.modified ? 'ignore' : 'action'
}

/** Whether to ask for the selected task's card: when another task is selected, or the card is missing and its last load did not fail; never while taskdeck is not running. */
export function shouldLoadCard(situation: { taskId: string; previousTaskId: string; hasCard: boolean; running: boolean; failedTaskId: string }): boolean {
  if (situation.taskId === '' || !situation.running) {
    return false
  }
  if (situation.taskId !== situation.previousTaskId) {
    return true
  }
  return !situation.hasCard && situation.failedTaskId !== situation.taskId
}
