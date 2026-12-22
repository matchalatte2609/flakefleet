# GSoC 2026 Proposal — docs-agent (Kubeflow)

## Pipeline
Run subagents in this exact order. Each must finish before the next starts.

1. `researcher` — reads project .md files, produces brief
2. `outliner` — turns brief into structured outline → OUTLINE.md
3. `drafter` — expands outline into full draft → PROPOSAL_DRAFT.md
4. `reviewer` — critiques draft, produces final → PROPOSAL_FINAL.md

All output goes to ~/Projects/docs-agent/gsoc-proposal/

## To run
"Run the full GSoC proposal pipeline"

## Constraints
- Researcher reads ONLY: README.md, CONTRIBUTING.md, gsoc2026_study_and_proposal.md, gsoc2026_agentic_rag.md
- Do not hallucinate technical details not found in those files
- Applicant background: sophomore at Stony Brook, Python/TypeScript/PostgreSQL/AWS/RAG experience, prior anomaly detection project
- Target contribution area: let the researcher decide from the gaps list
