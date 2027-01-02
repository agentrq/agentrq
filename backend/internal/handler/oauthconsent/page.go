// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package oauthconsent

// pageHTML follows the web app's sign-in card (LoginView.vue): the same
// colours, radii and logo, and the same theme choice — the one saved in the
// app, else the system's — applied before first paint.
const pageHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex">
<title>Allow access to AgentRQ?</title>
<script nonce="{{.Nonce}}">
(function () {
  var theme = null
  try { theme = localStorage.getItem('theme') } catch (e) {}
  var dark = theme === 'dark' || (theme !== 'light' && window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches)
  if (dark) document.documentElement.classList.add('dark')
})()
</script>
<style>
:root {
  --page: #f9fafb; --card: #ffffff; --card-border: #f3f4f6; --row: #f9fafb; --row-border: #f3f4f6;
  --text: #111827; --muted: #6b7280; --label: #9ca3af;
  --logo: #000000; --logo-ink: #ffffff;
  --primary: #111827; --primary-hover: #000000; --primary-text: #ffffff;
  --secondary: #ffffff; --secondary-hover: #f9fafb; --secondary-text: #374151; --secondary-border: #e5e7eb;
  --warn-bg: #fffbeb; --warn-border: #fde68a; --warn-text: #92400e;
  --ok-bg: #ecfdf5; --ok-border: #a7f3d0; --ok-text: #047857;
}
.dark {
  color-scheme: dark; /* or an unchosen radio is drawn filled in white */
  --page: #09090b; --card: #18181b; --card-border: #27272a; --row: rgba(39, 39, 42, 0.5); --row-border: rgba(63, 63, 70, 0.5);
  --text: #fafafa; --muted: #a1a1aa; --label: #71717a;
  --logo: #ffffff; --logo-ink: #000000;
  --primary: #fafafa; --primary-hover: #e4e4e7; --primary-text: #09090b;
  --secondary: #27272a; --secondary-hover: #3f3f46; --secondary-text: #e4e4e7; --secondary-border: #3f3f46;
  --warn-bg: rgba(120, 53, 15, 0.2); --warn-border: rgba(120, 53, 15, 0.4); --warn-text: #fcd34d;
  --ok-bg: rgba(6, 78, 59, 0.2); --ok-border: rgba(6, 78, 59, 0.5); --ok-text: #6ee7b7;
}
* { box-sizing: border-box; }
html, body { margin: 0; }
body {
  min-height: 100vh; display: flex; align-items: center; justify-content: center; padding: 16px;
  background: var(--page); color: var(--text);
  font-family: "Inter Variable", "Inter", ui-sans-serif, system-ui, -apple-system, "Segoe UI", sans-serif;
  -webkit-font-smoothing: antialiased;
}
.card {
  width: 100%; max-width: 28rem; padding: 32px; background: var(--card);
  border: 1px solid var(--card-border); border-radius: 24px;
  box-shadow: 0 25px 50px -12px rgba(0, 0, 0, 0.25);
}
.logo {
  width: 64px; height: 64px; margin: 0 auto 24px; border-radius: 16px; background: var(--logo); color: var(--logo-ink);
  display: flex; align-items: center; justify-content: center; transform: rotate(3deg);
  box-shadow: 0 20px 25px -5px rgba(0, 0, 0, 0.1), 0 8px 10px -6px rgba(0, 0, 0, 0.1);
}
.logo svg { width: 40px; height: 40px; }
h1 { margin: 0 0 8px; font-size: 24px; line-height: 1.25; font-weight: 900; letter-spacing: -0.025em; text-align: center; overflow-wrap: anywhere; }
.lead { margin: 0 0 20px; font-size: 14px; line-height: 1.6; color: var(--muted); text-align: center; }
.badge {
  display: block; margin: 0 0 20px; padding: 12px 16px; border-radius: 16px; border: 1px solid;
  font-size: 13px; line-height: 1.5; font-weight: 500; overflow-wrap: anywhere;
}
.badge.warn { background: var(--warn-bg); border-color: var(--warn-border); color: var(--warn-text); }
.badge.ok { background: var(--ok-bg); border-color: var(--ok-border); color: var(--ok-text); }
.rows { margin: 0 0 20px; border: 1px solid var(--row-border); border-radius: 16px; background: var(--row); }
.row { padding: 12px 16px; }
.row + .row { border-top: 1px solid var(--row-border); }
.row dt { margin: 0 0 2px; font-size: 11px; font-weight: 700; letter-spacing: 0.05em; text-transform: uppercase; color: var(--label); }
.row dd { margin: 0; font-size: 14px; line-height: 1.5; overflow-wrap: anywhere; }
.hint { margin: 0 0 24px; font-size: 13px; line-height: 1.6; color: var(--muted); text-align: center; }
.levels { margin: 0 0 20px; padding: 0; border: 0; display: grid; gap: 8px; }
.levels legend { margin: 0 0 8px; padding: 0; font-size: 11px; font-weight: 700; letter-spacing: 0.05em; text-transform: uppercase; color: var(--label); }
.level {
  display: flex; gap: 12px; align-items: flex-start; padding: 12px 16px; cursor: pointer;
  border: 1px solid var(--row-border); border-radius: 16px; background: var(--row);
}
.level:has(input:checked) { border-color: var(--text); }
.level input { margin: 3px 0 0; accent-color: var(--primary); flex: none; }
.level strong { display: block; font-size: 14px; font-weight: 700; color: var(--text); }
.level small { display: block; font-size: 13px; line-height: 1.5; color: var(--muted); overflow-wrap: anywhere; }
.picker { margin: 0 0 20px; padding: 0; border: 0; min-width: 0; }
.picker legend { margin: 0 0 8px; padding: 0; font-size: 11px; font-weight: 700; letter-spacing: 0.05em; text-transform: uppercase; color: var(--label); }
.picker .box { border: 1px solid var(--row-border); border-radius: 16px; background: var(--row); overflow: hidden; }
.find { display: block; padding: 8px 8px 0; }
.find[hidden] { display: none; }
.find input {
  display: block; width: 100%; height: 44px; padding: 0 12px; font: inherit; font-size: 16px; color: var(--text);
  background: var(--card); border: 1px solid var(--secondary-border); border-radius: 10px;
}
.find input::-webkit-search-cancel-button { filter: grayscale(1); }
.find input::placeholder { color: var(--muted); opacity: 1; }
.find input:focus-visible { outline: 2px solid var(--muted); outline-offset: 1px; }
.list { position: relative; max-height: 252px; overflow-y: auto; padding: 8px; }
.list.filtered { height: 252px; }
.ws { display: flex; gap: 12px; align-items: center; min-height: 44px; padding: 10px 8px; border-radius: 10px; cursor: pointer; }
.ws:hover { background: var(--card); }
.ws:has([type=radio]:checked) { background: var(--card); box-shadow: inset 0 0 0 1px var(--text); }
.ws:has(input:focus-visible) { box-shadow: inset 0 0 0 2px var(--muted); }
.ws [type=checkbox] { width: 16px; height: 16px; }
.ws input { margin: 0; accent-color: var(--primary); flex: none; outline: none; }
.ws small { overflow-x: clip; text-overflow: ellipsis; white-space: nowrap; text-box: trim-both cap alphabetic; }
/* Wrapped, not cut: two names may differ only at the end. */
.ws strong { flex: 1 1 auto; min-width: 0; font-size: 14px; line-height: 1.35; font-weight: 600; color: var(--text); overflow-wrap: anywhere; text-box: trim-both cap alphabetic; }
.ws small { flex: 0 1 auto; min-width: 0; max-width: 45%; font-size: 12px; color: var(--muted); text-align: right; }
.ws[hidden] { display: none; }
.none { margin: 0; padding: 12px 8px; font-size: 13px; line-height: 1.5; color: var(--muted); }
.box > .none { padding: 12px 16px; }
.none a { color: var(--text); font-weight: 600; }
.group + .group { border-top: 1px solid var(--row-border); }
.group { padding: 8px; }
.group h2, .group summary { display: flex; align-items: center; gap: 12px; margin: 0; padding: 0 8px; font-size: 14px; line-height: 1.35; font-weight: 700; color: var(--text); }
.group h2 { padding-top: 6px; padding-bottom: 4px; }
.group summary { min-height: 44px; border-radius: 10px; cursor: pointer; list-style: none; }
.group summary::-webkit-details-marker { display: none; }
.group summary:hover { background: var(--card); }
.group summary:focus-visible { outline: 2px solid var(--muted); outline-offset: -2px; }
.group summary svg { width: 16px; height: 16px; flex: none; color: var(--muted); transition: transform 0.15s; }
.group[open] summary svg { transform: rotate(90deg); }
.group summary small { margin-left: auto; font-size: 12px; font-weight: 500; color: var(--muted); font-variant-numeric: tabular-nums; }
.act { display: flex; gap: 12px; align-items: flex-start; min-height: 44px; padding: 12px 8px; border-radius: 10px; cursor: pointer; }
.act:hover { background: var(--card); }
.act:has(input:focus-visible) { box-shadow: inset 0 0 0 2px var(--muted); }
.act input { width: 16px; height: 16px; margin: 2px 0 0; accent-color: var(--primary); flex: none; outline: none; }
.note { margin: 0; padding: 0 8px 4px; font-size: 12px; line-height: 1.5; color: var(--muted); }
.act span { font-size: 14px; line-height: 20px; color: var(--text); overflow-wrap: anywhere; }
.act small { display: block; font-size: 12px; line-height: 1.5; color: var(--muted); }
.allow:disabled { opacity: 0.4; cursor: not-allowed; }
@media (prefers-reduced-motion: reduce) { .group summary svg, button { transition: none; } }
.actions { display: flex; gap: 12px; }
button {
  flex: 1; padding: 16px 24px; border-radius: 16px; font: inherit; font-size: 15px; font-weight: 700; cursor: pointer;
  transition: background-color 0.15s, transform 0.15s;
}
button:active { transform: scale(0.98); }
button:focus-visible { outline: 3px solid var(--muted); outline-offset: 2px; }
.deny { background: var(--secondary); color: var(--secondary-text); border: 1px solid var(--secondary-border); }
.deny:hover { background: var(--secondary-hover); }
.allow { background: var(--primary); color: var(--primary-text); border: 1px solid var(--primary); }
.allow:hover { background: var(--primary-hover); }
</style>
</head>
<body>
<main class="card">
  <div class="logo" aria-hidden="true">
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
      <path d="M21 16V8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16z" />
      <path d="M12 7l-3.5 8" /><path d="M12 7l3.5 8" /><path d="M9.5 12h5" />
    </svg>
  </div>

  <h1 data-test="consent-client">{{if .Named}}{{.ClientName}}{{else}}An unnamed app{{end}}</h1>
  <p class="lead">wants to connect to your AgentRQ account.</p>

  {{if metadataDocument .Kind}}
  <p class="badge ok" data-test="consent-identity">Identity checked: this app is published by <strong>{{.ClientHost}}</strong>.</p>
  {{else if registered .Kind}}
  <p class="badge warn" data-test="consent-identity">Unverified name. Any app can call itself anything, so check where it sends you back.</p>
  {{else}}
  <p class="badge warn" data-test="consent-identity">Unknown app. AgentRQ has no record of who made it, so check where it sends you back.</p>
  {{end}}

  <dl class="rows">
    {{if .OrganizationName}}<div class="row"><dt>Organization</dt><dd data-test="consent-organization">{{.OrganizationName}}</dd></div>{{end}}
    {{if not (or .Levels .Actions)}}<div class="row"><dt>It will be able to</dt><dd data-test="consent-access">{{.Access}}</dd></div>{{end}}
    <div class="row"><dt>Sends you back to</dt><dd data-test="consent-destination">{{.Destination}}</dd></div>
    {{if .Email}}<div class="row"><dt>Signed in as</dt><dd data-test="consent-account">{{.Email}}</dd></div>{{end}}
  </dl>

  <form method="post">
    {{if .Levels}}
    <fieldset class="levels" data-test="consent-levels">
      <legend>It will be able to</legend>
      {{range .Levels}}
      <label class="level"><input type="radio" name="access" value="{{.Value}}"{{if .Checked}} checked{{end}} data-test="consent-level-{{.Value}}"><span><strong>{{.Label}}</strong><small>{{.Access}}</small></span></label>
      {{end}}
    </fieldset>
    {{end}}
    {{if .Actions}}
    <fieldset class="picker" data-test="consent-actions">
      <legend>Choose what it can do</legend>
      <div class="box">
      {{range .Actions}}
        {{if $.Folded}}<details class="group"{{if .Account}} data-account{{end}} data-test="consent-group"><summary><svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M6 4l4 4-4 4" /></svg>{{.Name}}<small>{{.Checked}} of {{len .Actions}}</small></summary>
        {{else}}<div class="group"{{if .Account}} data-account{{end}} data-test="consent-group"><h2>{{.Name}}</h2>{{end}}
        {{if .Account}}<p class="note">In your whole account, whichever workspaces you choose.</p>{{end}}
        {{range .Actions}}
        <label class="act" data-test="consent-action"><input type="checkbox" name="action" value="{{.Value}}"{{if .Checked}} checked{{end}}><span>{{.Label}}{{if .Warning}}<small>{{.Warning}}</small>{{end}}</span></label>
        {{end}}
        {{if $.Folded}}</details>{{else}}</div>{{end}}
      {{end}}
      </div>
    </fieldset>
    {{end}}
    {{if .Pick}}
    <fieldset class="picker" data-test="consent-workspaces">
      <legend>{{if .Several}}Choose the workspaces it can use{{else}}Choose the workspace{{end}}</legend>
      <div class="box">
      {{if .Workspaces}}
        {{if .Filter}}<label class="find" hidden><input type="search" placeholder="{{.FindText}}" aria-label="{{.FindText}}" autocomplete="off" data-test="consent-find"></label>{{end}}
        <div class="list">
        {{range .Workspaces}}
        <label class="ws" title="{{.Name}}{{if .ShowID}} · {{.ID}}{{end}}{{if .Labels}} · {{.Labels}}{{end}}" data-test="consent-workspace">{{if $.Several}}<input type="checkbox" name="workspace" value="{{.ID}}"{{if .Checked}} checked{{end}}>{{else}}<input type="radio" name="workspace" value="{{.ID}}" required{{if .Checked}} checked{{end}}>{{end}}<strong>{{.Name}}</strong>{{if or .Labels .ShowID}}<small>{{if .ShowID}}{{.ID}}{{if .Labels}} · {{end}}{{end}}{{.Labels}}</small>{{end}}</label>
        {{end}}
        <p class="none" role="status" hidden data-test="consent-no-match">No workspace matches.</p>
        </div>
      {{else}}
        <p class="none" data-test="consent-no-workspace">You have no workspace for this app to work in. <a href="{{.AppURL}}" target="_blank" rel="noopener">Create one in AgentRQ</a>, then reload this page.</p>
      {{end}}
      </div>
    </fieldset>
    {{end}}
    <p class="hint">Only allow an app you just asked to connect. If you didn’t, deny.</p>
    <input type="hidden" name="consent" value="{{.Token}}">
    <div class="actions">
      <button type="submit" name="decision" value="deny" class="deny" formnovalidate data-test="consent-deny">Deny</button>
      {{if or .Workspaces (not .Pick) .Several}}<button type="submit" name="decision" value="allow" class="allow" data-test="consent-allow">Allow</button>{{end}}
    </div>
  </form>
</main>
{{if .Actions}}
<script nonce="{{.Nonce}}">
(function () {
  var form = document.querySelector('form')
  var where = form.querySelector('[data-test="consent-workspaces"]')
  // Nothing ticked is nothing to allow. The server refuses it too.
  function count() {
    form.querySelectorAll('.group').forEach(function (group) {
      var said = group.querySelector('summary small')
      if (said) said.textContent = group.querySelectorAll('input:checked').length + ' of ' + group.querySelectorAll('input').length
    })
    var inWorkspace = form.querySelector('.group:not([data-account]) input:checked')
    form.querySelector('.allow').disabled = !form.querySelector('.group input:checked') ||
      Boolean(inWorkspace && !where.querySelector('input[name="workspace"]:checked'))
  }
  form.addEventListener('change', count)
  // Enter in a form presses its first button, which is Deny.
  form.querySelector('[data-test="consent-actions"]').addEventListener('keydown', function (e) {
    if (e.key !== 'Enter' || e.target.tagName !== 'INPUT') return
    e.preventDefault()
    form.querySelector('.allow').focus()
  })
  window.addEventListener('pageshow', count)
  count()
})()
</script>
{{end}}
{{if .Workspaces}}
<script nonce="{{.Nonce}}">
(function () {
  var list = document.querySelector('.list')
  var find = document.querySelector('.find input')
  // Enter in a form presses its first button, which is Deny.
  function onEnter(el, act) {
    el.addEventListener('keydown', function (e) {
      if (e.key !== 'Enter') return
      e.preventDefault()
      act()
    })
  }
  onEnter(list, function () { document.querySelector('.allow').focus() })
  if (!find) return

  var rows = Array.prototype.slice.call(list.querySelectorAll('.ws'))
  var first = rows[0]
  find.parentNode.hidden = false
  find.addEventListener('input', function () {
    var words = find.value.toLowerCase().split(/\s+/).filter(Boolean)
    first = null
    rows.forEach(function (row) {
      var text = row.textContent.toLowerCase()
      var match = words.every(function (word) { return text.indexOf(word) >= 0 })
      if (match && !first) first = row
      // The chosen one stays in sight: Allow is for it.
      row.hidden = !match && !row.querySelector('input').checked
    })
    list.querySelector('.none').hidden = first !== null
    list.classList.toggle('filtered', words.length > 0)
    list.scrollTop = 0
  })
  function toFirst() { if (first) first.querySelector('input').focus() }
  onEnter(find, toFirst)
  find.addEventListener('keydown', function (e) {
    if (e.key !== 'ArrowDown') return
    e.preventDefault()
    toFirst()
  })
})()
</script>
{{end}}
</body>
</html>
`
