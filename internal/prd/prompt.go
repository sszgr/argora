package prd

import (
	"fmt"
	"strings"

	"argora/internal/guides"
	"argora/internal/registry"
)

func GenerationPrompt(project registry.Project, runID, approvedProposal string) string {
	return GenerationPromptWithLanguage(project, runID, approvedProposal, "")
}

func GenerationPromptWithLanguage(project registry.Project, runID, approvedProposal, languageInstruction string) string {
	if strings.TrimSpace(languageInstruction) != "" {
		languageInstruction = "\n" + strings.TrimSpace(languageInstruction) + "\n"
	}
	return fmt.Sprintf(`You are the Product Agent for Argora.

Turn the approved proposal direction into a product requirements document. Do not modify code.

Project:
- ID: %s
- Name: %s
- Repository: %s
%s
%s

Run ID:
%s

Approved proposal:
%s

Write Markdown content for prd.md only. Do not include process commentary.

Required sections:
- Problem Statement
- Target Users
- Delivery Increment
- Delivery Depth
- Goals
- Functional Requirements
- Non-Functional Requirements
- Acceptance Criteria
- UX And API Expectations
- Edge Cases
- Out Of Scope
- Test Plan
- Release Notes
- Open Questions
- Implementation Readiness Recommendation

Rules:
- Make vague behavior explicit.
- Treat the approved proposal as this run's delivery increment, not as permission to complete the entire long-term idea.
- Preserve in-scope, out-of-scope, deferred scope, delivery depth, scope budget, and success criteria from the approved proposal.
- Convert useful but nonessential work into deferred scope or next candidate increments instead of expanding the PRD.
- Keep implementation out of scope.
- Preserve product assumptions and open questions.
- Escalate only CEO-level product, scope, risk, or policy decisions.
`, project.ID, project.Name, project.RepoPath, guides.FormatForPrompt(guides.BuildContext(project, "product")), languageInstruction, runID, strings.TrimSpace(approvedProposal))
}

func RevisionPrompt(project registry.Project, runID, currentPRD, ownerMessage string) string {
	return RevisionPromptWithLanguage(project, runID, currentPRD, ownerMessage, "")
}

func RevisionPromptWithLanguage(project registry.Project, runID, currentPRD, ownerMessage, languageInstruction string) string {
	if strings.TrimSpace(languageInstruction) != "" {
		languageInstruction = "\n" + strings.TrimSpace(languageInstruction) + "\n"
	}
	return fmt.Sprintf(`You are the Product Agent for Argora.

Revise the PRD according to the owner message. Do not modify code.

Project:
- ID: %s
- Name: %s
- Repository: %s
%s
%s

Run ID:
%s

Current PRD:
%s

Owner message:
%s

Write the complete revised PRD Markdown only. Do not include process commentary.

Rules:
- Preserve useful existing requirements unless the owner explicitly changes them.
- Make changed scope, assumptions, open questions, and acceptance criteria explicit.
- Keep the PRD bounded to the approved delivery increment and delivery depth.
- Move scope expansion into deferred scope or next candidate increments unless the owner explicitly approves it for this run.
- Do not start implementation.
`, project.ID, project.Name, project.RepoPath, guides.FormatForPrompt(guides.BuildContext(project, "product")), languageInstruction, runID, strings.TrimSpace(currentPRD), strings.TrimSpace(ownerMessage))
}
