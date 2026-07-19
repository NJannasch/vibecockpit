#!/bin/bash
# Example .vibecockpit/setup.sh — runs inside every fresh git worktree
# before the agent starts. Copy to your project root as
# .vibecockpit/setup.sh and adapt.
#
# Environment available:
#   VIBECOCKPIT_TASK_DIR  worktree path (also the cwd)
#   anything in .vibecockpit/env and the board's env: pass-through list
#
# A non-zero exit is NOT fatal: the failure output is handed to the
# agent as "fix the environment first" context, and seeds the retry
# prompt of the ralph loop.
set -euo pipefail

# --- dependencies -----------------------------------------------------
if [ -f package.json ]; then
  # npm ci is deterministic and faster in fresh worktrees
  npm ci --no-audit --no-fund
fi

if [ -f go.mod ]; then
  go mod download
fi

if [ -f requirements.txt ]; then
  python3 -m venv .venv
  .venv/bin/pip install -q -r requirements.txt
fi

# --- GitHub access for agents ----------------------------------------
# With GH_TOKEN in .vibecockpit/env (or the board env: list), agents
# can open PRs straight from the worktree:
#   gh pr create --fill
# `gh` also respects GH_TOKEN without `gh auth login`.
if [ -n "${GH_TOKEN:-}" ]; then
  echo "gh authenticated via GH_TOKEN ($(gh --version | head -1))"
fi

# --- warm caches -------------------------------------------------------
# Pre-build so the agent's first test run isn't a cold compile:
# [ -f Makefile ] && make build >/dev/null 2>&1 || true

echo "setup done: $(pwd)"
