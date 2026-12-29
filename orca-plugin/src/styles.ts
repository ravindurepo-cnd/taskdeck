/** The panel's look, in Orca's own colours and fonts so it follows the theme. */
export const panelStyles = `
:root { color-scheme: light dark; }
body { margin: 0; background: var(--orca-background); color: var(--orca-foreground); font: 13px/1.45 var(--orca-font-sans); }
.deck { display: flex; flex-direction: column; min-height: 100vh; }
.counts { display: flex; gap: 12px; align-items: baseline; padding: 10px 12px 6px; border-bottom: 1px solid var(--orca-border); }
.counts span { color: var(--orca-muted-foreground); }
.counts .attention, .attention { color: var(--orca-destructive); font-weight: 600; }
.banner { margin: 8px 12px 0; padding: 6px 10px; border-radius: var(--orca-radius); background: var(--orca-muted); }
.banner.failed, .banner.restarting { color: var(--orca-destructive); }
.filter { padding: 6px 12px; font-family: var(--orca-font-mono); }
.filter input { width: 85%; }
.list { padding: 4px 0 8px; }
h2 { margin: 10px 12px 4px; font-size: 11px; letter-spacing: 0.04em; color: var(--orca-muted-foreground); }
h3 { margin: 12px 0 4px; font-size: 12px; color: var(--orca-muted-foreground); }
h3.title { font-size: 14px; color: var(--orca-foreground); margin-top: 0; }
.row { display: grid; grid-template-columns: 18px 44px minmax(0, 1.2fr) minmax(0, 1fr) auto; gap: 6px; align-items: baseline; padding: 3px 12px; cursor: default; white-space: nowrap; }
.row span { overflow: hidden; text-overflow: ellipsis; }
.row.selected { background: var(--orca-accent); color: var(--orca-accent-foreground); box-shadow: inset 3px 0 0 var(--orca-primary); }
.row .number { color: var(--orca-muted-foreground); font-family: var(--orca-font-mono); }
.row .kind { font-size: 10px; color: var(--orca-muted-foreground); }
.row.chat .title { padding-left: 8px; }
.row .hint { color: var(--orca-muted-foreground); }
.row .reason { color: var(--orca-destructive); font-size: 12px; }
.card { margin: 4px 12px 12px; padding: 10px 12px; border: 1px solid var(--orca-border); border-radius: var(--orca-radius); background: var(--orca-card); color: var(--orca-card-foreground); }
.card .why { margin: 0 0 6px; color: var(--orca-primary); }
.field { display: grid; grid-template-columns: 56px 1fr; gap: 6px; }
.field span:first-child, .muted, .place { color: var(--orca-muted-foreground); }
.place { font-size: 11px; margin-left: 4px; }
.working { color: var(--orca-primary); }
ul { margin: 0; padding-left: 16px; }
.chats { list-style: none; padding-left: 0; }
.buttons { display: flex; flex-wrap: wrap; gap: 6px; margin-top: 10px; }
button { font: inherit; padding: 3px 10px; border-radius: var(--orca-radius); border: 1px solid var(--orca-border); background: var(--orca-secondary); color: var(--orca-secondary-foreground); cursor: pointer; }
button.primary, button.chosen { background: var(--orca-primary); color: var(--orca-primary-foreground); border-color: var(--orca-primary); }
input, textarea { font: inherit; width: 100%; box-sizing: border-box; padding: 4px 6px; border-radius: var(--orca-radius); border: 1px solid var(--orca-input); background: var(--orca-background); color: var(--orca-foreground); }
input:focus, textarea:focus { outline: 2px solid var(--orca-ring); }
.overlay { position: fixed; inset: 0; background: rgba(0, 0, 0, 0.35); display: flex; align-items: flex-start; justify-content: center; padding-top: 48px; }
.dialog { width: min(440px, 92vw); padding: 14px; border-radius: var(--orca-radius); background: var(--orca-popover); color: var(--orca-popover-foreground); border: 1px solid var(--orca-border); }
.dialog .input { margin-top: 8px; }
.dialog label { display: block; margin-bottom: 3px; color: var(--orca-muted-foreground); }
.choices { display: flex; flex-wrap: wrap; gap: 6px; }
.error { color: var(--orca-destructive); }
footer { margin-top: auto; padding: 6px 12px; border-top: 1px solid var(--orca-border); color: var(--orca-muted-foreground); font-size: 11px; }
footer.success { color: var(--orca-primary); }
footer.error { color: var(--orca-destructive); }
`
