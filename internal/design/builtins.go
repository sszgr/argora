package design

var builtins = map[string]builtinProfile{
	"calm-editorial": {
		Profile: Profile{
			ID:      "calm-editorial",
			Name:    "Calm Editorial",
			Summary: "Warm editorial SaaS style with generous reading rhythm and restrained coral accents.",
			Source:  "builtin",
			Tags:    []string{"warm", "editorial", "saas", "light"},
			RecommendedFor: []string{
				"proposal-facing pages",
				"docs and onboarding",
				"AI assistant products",
			},
			RiskNotes: []string{"Inspired by editorial product surfaces; do not copy third-party logos, mascot marks, or proprietary copy."},
		},
		Design: `# DESIGN.md

## Profile

Calm Editorial is a light, text-forward design language for AI product surfaces where clarity and trust matter more than visual noise.

## Tokens

- Background: #f6f1ea
- Surface: #fffaf3
- Text: #2a211b
- Muted text: #6f6259
- Border: #d9cbbd
- Primary accent: #d9654f
- Secondary accent: #3f6f64
- Radius: 8px maximum for cards, 6px for controls

## Typography

Use a clean system sans stack. Headings should feel editorial but never oversized inside tool surfaces. Body text should be relaxed and readable, with clear paragraph rhythm.

## Layout

Prefer wide, calm sections with constrained inner content. Keep navigation quiet. Use cards only for repeated items, modals, or framed tools. Avoid decorative gradient blobs and dark, low-contrast hero treatments.

## Components

- Primary buttons use the coral accent with dark text only when contrast passes.
- Secondary buttons are quiet outlines or warm neutral fills.
- Tables and status panels should feel calm and operational.
- Empty states should be useful and brief.

## AI Agent Rules

- Preserve product workflow clarity over brand imitation.
- Do not use third-party logos or proprietary brand marks.
- Keep UI copy direct and owner-facing.
`,
		Preview: previewCalmEditorial,
	},
	"dense-devtool": {
		Profile: Profile{
			ID:             "dense-devtool",
			Name:           "Dense Devtool",
			Summary:        "Compact engineering control surface with crisp borders, high scan density, and command-oriented layout.",
			Source:         "builtin",
			Tags:           []string{"devtool", "dense", "operational", "light"},
			RecommendedFor: []string{"dashboards", "run inspection", "logs", "work queues"},
			RiskNotes:      []string{"Density must not harm accessibility or mobile text wrapping."},
		},
		Design: `# DESIGN.md

## Profile

Dense Devtool is for operational software: logs, queues, reviews, file evidence, and repeated technical actions.

## Tokens

- Background: #f4f6f8
- Surface: #ffffff
- Text: #101820
- Muted text: #5b6673
- Border: #cfd6df
- Primary accent: #2563eb
- Success: #0f8a5f
- Warning: #b7791f
- Danger: #c2412d
- Radius: 4px for controls, 6px maximum for cards

## Typography

Use compact system typography. Prefer 12-14px supporting text and 16-20px section headings in application surfaces. Monospace is appropriate for paths, commands, IDs, and logs.

## Layout

Prioritize scan speed: split panes, compact tables, sticky command bars, and predictable row heights. Avoid marketing composition, oversized heroes, and decorative imagery.

## Components

- Buttons should include icons for common actions.
- Status tags should use stable color semantics.
- Tables need clear alignment and no wrapping for IDs unless space is constrained.
- Log and diff surfaces should be readable without ornamental framing.

## AI Agent Rules

- Design for repeated expert use.
- Preserve keyboard and screen-reader affordances.
- Keep every control visibly tied to a workflow action.
`,
		Preview: previewDenseDevtool,
	},
	"polished-saas": {
		Profile: Profile{
			ID:             "polished-saas",
			Name:           "Polished SaaS",
			Summary:        "Balanced business product UI with confident hierarchy, crisp data cards, and measured color.",
			Source:         "builtin",
			Tags:           []string{"saas", "dashboard", "business", "light"},
			RecommendedFor: []string{"settings", "analytics", "admin workflows", "team tools"},
			RiskNotes:      []string{"Avoid generic landing-page decoration when building actual tools."},
		},
		Design: `# DESIGN.md

## Profile

Polished SaaS is a composed product interface style for business workflows, dashboards, settings, and collaboration tools.

## Tokens

- Background: #f7f8fb
- Surface: #ffffff
- Text: #172033
- Muted text: #667085
- Border: #d8dee8
- Primary accent: #3157d5
- Secondary accent: #19a974
- Highlight: #f2b84b
- Radius: 8px maximum

## Typography

Use clear product typography with confident headings and restrained supporting copy. Reserve large display text for first-viewport marketing surfaces only.

## Layout

Use full-width application sections with constrained inner grids. Prefer tables, tabs, segmented controls, and comparison panels. Keep spacing organized but not airy enough to slow scanning.

## Components

- Primary actions are blue, with clear verb labels.
- Secondary actions use neutral outlines.
- Cards are for repeated objects and data summaries only.
- Forms should group related fields with concise labels and validation messages.

## AI Agent Rules

- Build the working application surface first, not a marketing page.
- Keep color varied but restrained.
- Avoid nested cards and one-note palettes.
`,
		Preview: previewPolishedSaaS,
	},
	"ai-console-dark": {
		Profile: Profile{
			ID:             "ai-console-dark",
			Name:           "AI Console Dark",
			Summary:        "Dark technical console with luminous but restrained AI workflow cues.",
			Source:         "builtin",
			Tags:           []string{"dark", "console", "ai", "technical"},
			RecommendedFor: []string{"agent consoles", "trace views", "developer previews", "runtime monitors"},
			RiskNotes:      []string{"Dark UIs must maintain contrast and avoid purple-blue gradient dominance."},
		},
		Design: `# DESIGN.md

## Profile

AI Console Dark is a dark operational interface for agent runtime, traces, evaluation, and command surfaces.

## Tokens

- Background: #101312
- Surface: #171c1a
- Elevated surface: #202724
- Text: #edf5f1
- Muted text: #9aaba4
- Border: #33413b
- Primary accent: #46c2a0
- Secondary accent: #e0b44b
- Danger: #ff6b5f
- Radius: 6px maximum

## Typography

Use system sans for UI and monospace for agent logs, commands, JSON, and IDs. Keep text crisp and high contrast.

## Layout

Use full-height console layouts, split panes, sticky action rows, and clear status rails. Avoid blurred atmospheric backgrounds, decorative gradients, and oversized hero copy.

## Components

- Primary buttons use green accent on dark surfaces.
- Warnings use amber, errors use coral red.
- Log panels should have line-height that supports scanning.
- Empty states should show the next operational action.

## AI Agent Rules

- Keep AI cues functional: status, trace, confidence, validation, review.
- Do not make the page look like a crypto dashboard or generic sci-fi UI.
- Verify contrast for small text.
`,
		Preview: previewAIConsoleDark,
	},
}

const previewCalmEditorial = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Calm Editorial Preview</title>
  <style>
    body { margin: 0; font-family: Inter, ui-sans-serif, system-ui, sans-serif; color: #2a211b; background: #f6f1ea; }
    main { max-width: 1120px; margin: 0 auto; padding: 36px 20px; }
    nav, section { background: #fffaf3; border: 1px solid #d9cbbd; border-radius: 8px; padding: 18px; margin-bottom: 16px; }
    nav { display: flex; justify-content: space-between; gap: 16px; align-items: center; }
    h1 { font-size: 34px; line-height: 1.12; margin: 0 0 10px; }
    p { color: #6f6259; line-height: 1.65; }
    button { border: 0; border-radius: 6px; padding: 10px 14px; background: #d9654f; color: #fffaf3; font-weight: 700; }
    .secondary { background: transparent; color: #2a211b; border: 1px solid #d9cbbd; }
    .grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(230px, 1fr)); gap: 12px; }
    .card { background: #fffaf3; border: 1px solid #d9cbbd; border-radius: 8px; padding: 16px; }
  </style>
</head>
<body>
  <main>
    <nav><strong>Argora</strong><span>Proposal workspace</span><button>Approve Direction</button></nav>
    <section><h1>Owner decisions, written clearly.</h1><p>A warm surface for proposal review, PRD discussion, and high-trust AI collaboration.</p><button>Primary Action</button> <button class="secondary">Secondary</button></section>
    <section class="grid"><div class="card"><h3>Proposal</h3><p>Readable tradeoffs and recommendations.</p></div><div class="card"><h3>Design</h3><p>Clear experience direction before execution.</p></div><div class="card"><h3>Report</h3><p>Evidence and unresolved risks.</p></div></section>
  </main>
</body>
</html>`

const previewDenseDevtool = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Dense Devtool Preview</title>
  <style>
    body { margin: 0; font: 13px Inter, ui-sans-serif, system-ui, sans-serif; color: #101820; background: #f4f6f8; }
    main { max-width: 1180px; margin: 0 auto; padding: 24px 16px; }
    .bar, .panel { background: #fff; border: 1px solid #cfd6df; border-radius: 6px; margin-bottom: 12px; }
    .bar { display: flex; justify-content: space-between; align-items: center; padding: 10px 12px; }
    button { border: 1px solid #1d4ed8; border-radius: 4px; background: #2563eb; color: white; padding: 7px 10px; font-weight: 700; }
    table { width: 100%; border-collapse: collapse; }
    th, td { text-align: left; border-bottom: 1px solid #d8dee8; padding: 8px 10px; }
    th { color: #5b6673; font-size: 12px; }
    code { font-family: ui-monospace, SFMono-Regular, Consolas, monospace; }
    .ok { color: #0f8a5f; font-weight: 700; }
  </style>
</head>
<body>
  <main>
    <div class="bar"><strong>Run Control</strong><span><button>Run Validation</button></span></div>
    <div class="panel"><table><thead><tr><th>Task</th><th>Status</th><th>Branch</th><th>Review</th></tr></thead><tbody><tr><td>frontend-profile-picker</td><td class="ok">accepted</td><td><code>argora/42/task-a</code></td><td>pass</td></tr><tr><td>design-preview</td><td>running</td><td><code>argora/42/task-b</code></td><td>pending</td></tr></tbody></table></div>
  </main>
</body>
</html>`

const previewPolishedSaaS = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Polished SaaS Preview</title>
  <style>
    body { margin: 0; font-family: Inter, ui-sans-serif, system-ui, sans-serif; color: #172033; background: #f7f8fb; }
    main { max-width: 1120px; margin: 0 auto; padding: 32px 20px; }
    header { display: flex; justify-content: space-between; align-items: center; margin-bottom: 20px; }
    button { border: 0; border-radius: 8px; background: #3157d5; color: white; padding: 10px 14px; font-weight: 700; }
    .grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 14px; }
    .card, .panel { background: #fff; border: 1px solid #d8dee8; border-radius: 8px; padding: 16px; }
    .metric { font-size: 30px; font-weight: 800; }
    label { display: block; color: #667085; margin-bottom: 6px; }
    input { width: 100%; box-sizing: border-box; border: 1px solid #d8dee8; border-radius: 8px; padding: 10px; }
  </style>
</head>
<body>
  <main>
    <header><div><h1>Workspace Health</h1><p>Decision-ready status for owners and operators.</p></div><button>Create Run</button></header>
    <section class="grid"><div class="card"><span>Ready</span><div class="metric">12</div></div><div class="card"><span>Needs Decision</span><div class="metric">3</div></div><div class="card"><span>Accepted</span><div class="metric">84%</div></div></section>
    <section class="panel" style="margin-top:14px"><label>Proposal name</label><input value="Design profile selector"></section>
  </main>
</body>
</html>`

const previewAIConsoleDark = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>AI Console Dark Preview</title>
  <style>
    body { margin: 0; font: 14px Inter, ui-sans-serif, system-ui, sans-serif; color: #edf5f1; background: #101312; }
    main { max-width: 1180px; margin: 0 auto; padding: 28px 16px; }
    .bar, .panel { background: #171c1a; border: 1px solid #33413b; border-radius: 6px; margin-bottom: 12px; }
    .bar { display: flex; justify-content: space-between; align-items: center; padding: 12px; }
    button { border: 0; border-radius: 6px; background: #46c2a0; color: #08100d; padding: 9px 12px; font-weight: 800; }
    pre { margin: 0; padding: 16px; overflow: auto; color: #b8c8c1; font-family: ui-monospace, SFMono-Regular, Consolas, monospace; }
    .ok { color: #46c2a0; }
    .warn { color: #e0b44b; }
  </style>
</head>
<body>
  <main>
    <div class="bar"><strong>Agent Runtime</strong><button>Start Review</button></div>
    <div class="panel"><pre><span class="ok">validation.pass</span> task=design-profile
<span class="warn">review.pending</span> branch=argora/run/task-ui
trace.event design_profile_selected profile=ai-console-dark</pre></div>
  </main>
</body>
</html>`
