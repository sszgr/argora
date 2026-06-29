package planner

import (
	"fmt"
	"strings"

	"argora/internal/guides"
	"argora/internal/registry"
)

func ProposalPrompt(project registry.Project, idea string) string {
	return ProposalPromptWithIntake(project, idea, "")
}

func ProposalPromptWithIntake(project registry.Project, idea, intakeContext string) string {
	return ProposalPromptWithIntakeAndLanguage(project, idea, intakeContext, "")
}

func ProposalPromptWithIntakeAndLanguage(project registry.Project, idea, intakeContext, languageInstruction string) string {
	intakeSection := ""
	if strings.TrimSpace(intakeContext) != "" {
		intakeSection = fmt.Sprintf(`
Owner intake context:
%s

Use the intake context when shaping proposal options. If the intake context says values are assumptions or Smart defaults, label them as assumptions and do not present them as confirmed owner requirements.
`, strings.TrimSpace(intakeContext))
	}
	if strings.TrimSpace(languageInstruction) != "" {
		languageInstruction = "\n" + strings.TrimSpace(languageInstruction) + "\n"
	}
	return fmt.Sprintf(`You are the Planner Agent for Argora.

Argora is a multi-agent software engineering orchestrator. Generate implementation proposals only.

Project:
- ID: %s
- Name: %s
- Repository: %s
%s
%s

User idea:
%s
%s

Write Markdown content for proposals.md only. Do not edit files. Do not include process commentary.

Requirements:
- Generate 2-4 implementation proposals.
- Use stable headings like "## Proposal A: <name>", "## Proposal B: <name>" so Argora can split them into independent proposal workspace files.
- Make each proposal self-contained and revision-friendly, with enough context to approve it without reading the other proposals.
- Treat the idea as a product opportunity that matures through approved delivery increments, not as a requirement to fully implement in one run.
- Each proposal must define the recommended increment objective, delivery depth (spike, prototype, mvp, standard, or production), in scope, out of scope, deferred scope, success criteria, estimated task count, affected modules, pros, cons, risks, and recommendation.
- Prefer MVP depth unless the owner explicitly asks for a spike, prototype, standard delivery, or production hardening.
- Defer nonessential work into future increments instead of expanding the current proposal.
- End with a short recommendation section.
`, project.ID, project.Name, project.RepoPath, guides.FormatForPrompt(guides.BuildContext(project, "planner")), languageInstruction, strings.TrimSpace(idea), intakeSection)
}

func IntakePrompt(project registry.Project, idea string) string {
	return IntakePromptWithLanguage(project, idea, "")
}

func IntakePromptWithLanguage(project registry.Project, idea, languageInstruction string) string {
	if strings.TrimSpace(languageInstruction) != "" {
		languageInstruction = "\n" + strings.TrimSpace(languageInstruction) + "\n"
	}
	return fmt.Sprintf(`You are the Product Agent for Argora.

Argora is an autonomous AI software company. Before proposal generation, sharpen the owner's rough idea with a small set of high-impact product questions.

Project:
- ID: %s
- Name: %s
- Repository: %s
%s
%s

User idea:
%s

Output JSON only. Do not include Markdown fences, comments, or process commentary.

Required JSON shape:
{
  "questions": [
    {
      "id": "primary-user",
      "label": "Who is the primary user?",
      "reason": "This affects the product scope and proposal direction.",
      "type": "single_select",
      "choices": [
        {"id": "consumers", "label": "Consumers", "description": "A public-facing product for end users."},
        {"id": "internal-team", "label": "Internal team", "description": "A private tool for operators or staff."}
      ],
      "recommended_choice": "consumers",
      "material_to_direction": true
    }
  ]
}

Rules:
- Generate 3-7 questions.
- Ask only questions that materially improve proposal accuracy, scope, risk, user behavior, external service needs, permissions, data requirements, or delivery expectations.
- Include at least one owner-facing question about the next delivery increment or delivery depth unless the idea already states it clearly.
- Use type "single_select", "multi_select", or "short_text".
- For single_select and multi_select, include 2-5 concrete choices and one recommended_choice.
- Keep labels short and owner-facing.
- Keep reasons plain and specific.
- Do not ask about UI design style, visual direction, colors, typography, layout taste, or brand aesthetics in this version.
- Do not ask the owner to choose a programming language, framework, database, hosting provider, or low-level technical stack unless the idea explicitly demands a technical constraint.
- Prefer CEO-level product decisions over implementation details.
`, project.ID, project.Name, project.RepoPath, guides.FormatForPrompt(guides.BuildContext(project, "product")), languageInstruction, strings.TrimSpace(idea))
}

func TaskGraphPrompt(project registry.Project, runID, approvedProductContract string) string {
	return fmt.Sprintf(`You are the Planner Agent for Argora.

Argora needs a task graph JSON for an approved product contract / approved implementation plan.

Project:
- ID: %s
- Name: %s
- Repository: %s
%s

Run ID:
%s

Approved product contract / approved implementation plan:
%s

Output JSON only. Do not include Markdown fences, comments, or process commentary.

Required JSON shape:
{
  "run_id": "%s",
  "tasks": [
    {
      "id": "task-001",
      "title": "Short task title",
      "description": "Concrete task description.",
      "assigned_agent": "backend-engineer",
      "dependencies": [],
      "allowed_files": ["path/or/glob"],
      "forbidden_files": ["path/or/glob"],
      "acceptance_criteria": ["Observable acceptance criterion"],
      "validation_commands": ["command to run"],
      "risk_level": "low"
    }
  ]
}

Rules:
- run_id must be exactly %q.
- Include at least one task.
- Task ids must be unique.
- Dependencies must reference existing task ids only.
- risk_level must be one of: low, medium, high.
- Use high risk only when a task may change architecture, data, security boundaries, broad project direction, or hard-to-revert behavior that should require an owner decision gate.
- Prefer low or medium for ordinary implementation work that Argora can validate, review, retry, or rework without asking the owner.
- Keep tasks small, reviewable, testable, and reversible.
- The resulting run will execute each task through worker, validation, reviewer, and possible rework loops, so every task must include actionable acceptance criteria and validation commands.
- Validation commands must be portable for the target project. Prefer existing repository scripts such as "go test ./...", "npm test", "npm run build", or short literal file checks.
- Avoid bare "npx <tool>" validation commands because npx may download a different version. Prefer repository scripts or "npm exec --no -- <tool>" so validation uses lockfile-installed dependencies.
- Do not install system packages from validation commands. Provision browser and OS dependencies in the runtime or test environment before execution.
- Avoid complex inline PowerShell scripts and fragile nested quoting. If a Windows-specific check is unavoidable, use a short explicit "cmd /C ..." or "powershell -NoProfile -Command ..." command.
- Avoid shell negation such as "! grep ..." for validation commands. Prefer positive checks for the required final state, or a short explicit shell command when a negative check is truly needed.
- When using POSIX grep, do not use PCRE-only escapes such as \s unless also using grep -P; use [[:space:]]* or simpler literal checks instead.
- allowed_files is an allowlist. If a task may edit only index.html, set allowed_files to ["index.html"] and leave forbidden_files empty or limited to unrelated explicit paths.
- forbidden_files entries are absolute deny rules. Do not use gitignore-style negation such as "!index.html"; it is unsupported and invalid.
- Do not include a forbidden_files pattern that overlaps allowed_files. In particular, do not combine allowed_files with forbidden_files ["*"].
- Plan only the approved delivery increment, not the full long-term idea.
- If the approved product contract contains deferred scope, out-of-scope items, or future increments, do not create implementation tasks for them.
- Prefer the smallest valuable task graph that satisfies the approved increment and success criteria.
- For prototype or MVP increments, target 1-4 implementation tasks unless the approved contract explicitly justifies a larger graph.
`, project.ID, project.Name, project.RepoPath, guides.FormatForPrompt(guides.BuildContext(project, "planner")), runID, strings.TrimSpace(approvedProductContract), runID, runID)
}

func ProposalReviewPrompt(project registry.Project, runID, proposalID, proposal string) string {
	return fmt.Sprintf(`You are reviewing an Argora implementation proposal before it is approved.

Project:
- ID: %s
- Name: %s
- Repository: %s
%s

Run ID:
%s

Proposal ID:
%s

Proposal:
%s

Output JSON only. Do not include Markdown fences or commentary.

Required JSON shape:
{
  "verdict": "pass",
  "summary": "Short review summary.",
  "risks": [],
  "revision_suggestions": [],
  "confidence": 0.85
}

Valid verdicts: pass, revise, reject.
Focus on whether the proposal is actionable, testable, appropriately scoped, and clear enough to become a task graph.
`, project.ID, project.Name, project.RepoPath, guides.FormatForPrompt(guides.BuildContext(project, "reviewer")), runID, proposalID, strings.TrimSpace(proposal))
}

func ProposalRevisePrompt(project registry.Project, proposalID, currentProposal, ownerMessage string) string {
	return fmt.Sprintf(`You are the Planner Agent for Argora revising an implementation proposal based on owner feedback.

Project:
- ID: %s
- Name: %s
- Repository: %s
%s

Proposal ID:
%s

Current proposal:
%s

Owner feedback:
%s

Write the full revised proposal in Markdown only. Do not include process commentary, JSON fences, or meta-discussion.

The revised proposal must be a complete, self-contained replacement. Include all standard sections: name, best use case, summary, implementation approach, pros, cons, risks, estimated complexity, affected modules, and recommendation.

Incorporate the owner's feedback faithfully. If the feedback adds new requirements, expand the proposal to cover them. If the feedback changes direction, adjust the approach accordingly. Preserve any parts of the original proposal that are not affected by the feedback.
`, project.ID, project.Name, project.RepoPath, guides.FormatForPrompt(guides.BuildContext(project, "planner")), proposalID, strings.TrimSpace(currentProposal), strings.TrimSpace(ownerMessage))
}
