#!/usr/bin/env bash
# validate-ai-security.sh — Validate security invariants for the AI CI integration.
#
# Checks that security-critical configuration in the Claude CI pipeline hasn't
# been weakened. Runs in the `test` stage to gate the `ai` stage.
#
# Uses only bash builtins and grep -E (ERE) — no PCRE or external dependencies.

set -euo pipefail

ERRORS=0
CHECKS=0

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
CI_FILE="${REPO_ROOT}/.gitlab-ci.yml"
WEBHOOK_FILE="${REPO_ROOT}/ci/claude-webhook-worker.js"
CONTEXT_FILE="${REPO_ROOT}/ci/build-ci-context.sh"
CLAUDE_MD="${REPO_ROOT}/CLAUDE.md"

AI_FILES=("$CI_FILE" "$WEBHOOK_FILE" "$CONTEXT_FILE" "$CLAUDE_MD")

pass() { echo "PASS: $*"; }
fail() {
  echo "FAIL: $*"
  ERRORS=$((ERRORS + 1))
}

# ── Pre-flight: verify required files exist ──────────────────────────────

for f in "$CI_FILE" "$WEBHOOK_FILE" "$CONTEXT_FILE"; do
  if [ ! -f "$f" ]; then
    echo "FATAL: Required file not found: $f"
    exit 1
  fi
done

# ── Check 1: Permission mode must be acceptEdits ────────────────────────

CHECKS=$((CHECKS + 1))
if grep -qE '\-\-permission-mode\s+acceptEdits' "$CI_FILE"; then
  pass "Permission mode is 'acceptEdits'"
else
  MODE=$(grep -oE '\-\-permission-mode\s+\S+' "$CI_FILE" | head -1 || true)
  if [ -n "$MODE" ]; then
    fail "Permission mode is not 'acceptEdits': found '$MODE'"
  else
    fail "No --permission-mode flag found in .gitlab-ci.yml"
  fi
fi

# ── Check 2: Allowed tools must not contain unapproved entries ──────────

CHECKS=$((CHECKS + 1))
ALLOWED_LINE=$(grep -oE '\-\-allowedTools\s+"[^"]+"' "$CI_FILE" || true)
if [ -z "$ALLOWED_LINE" ]; then
  fail "No --allowedTools flag found in .gitlab-ci.yml"
else
  # Extract the tool list value
  TOOL_LIST=$(echo "$ALLOWED_LINE" | sed 's/--allowedTools "//' | sed 's/"$//')
  CHECK2_OK=true

  # Flag unapproved MCP tools (any mcp__ prefix other than mcp__gitlab)
  UNAPPROVED_MCP=$(echo "$TOOL_LIST" | grep -oE 'mcp__[a-zA-Z0-9_]+' | grep -vE '^mcp__gitlab$' || true)
  if [ -n "$UNAPPROVED_MCP" ]; then
    fail "Unapproved MCP tools in allowedTools: $UNAPPROVED_MCP"
    CHECK2_OK=false
  fi

  # Flag dangerous tools that should never be in CI
  DANGEROUS=$(echo "$TOOL_LIST" | grep -oE '\b(WebFetch|WebSearch|Agent|NotebookEdit)\b' || true)
  if [ -n "$DANGEROUS" ]; then
    fail "Dangerous tools in allowedTools: $DANGEROUS"
    CHECK2_OK=false
  fi

  if [ "$CHECK2_OK" = true ]; then
    pass "Allowed tools contain only approved entries"
  fi
fi

# ── Check 3: Max turns must be present and ≤ 25 ─────────────────────────

CHECKS=$((CHECKS + 1))
MAX_TURNS=$(grep -oE '\-\-max-turns\s+[0-9]+' "$CI_FILE" | grep -oE '[0-9]+' || true)
if [ -z "$MAX_TURNS" ]; then
  fail "No --max-turns flag found in .gitlab-ci.yml"
elif [ "$MAX_TURNS" -le 25 ]; then
  pass "Max turns is $MAX_TURNS (≤ 25)"
else
  fail "Max turns is $MAX_TURNS (exceeds limit of 25)"
fi

# ── Check 4: System prompt file must point to /tmp/ci-context.md ────────

CHECKS=$((CHECKS + 1))
if grep -qE '\-\-append-system-prompt-file\s+/tmp/ci-context\.md' "$CI_FILE"; then
  pass "System prompt file points to /tmp/ci-context.md"
else
  PROMPT_FILE=$(grep -oE '\-\-append-system-prompt-file\s+\S+' "$CI_FILE" | head -1 || true)
  if [ -n "$PROMPT_FILE" ]; then
    fail "System prompt file redirected: found '$PROMPT_FILE'"
  else
    fail "No --append-system-prompt-file flag found in .gitlab-ci.yml"
  fi
fi

# ── Check 5: Webhook secret check must be unconditional ─────────────────

CHECKS=$((CHECKS + 1))
CHECK5_OK=true

# Require the fail-closed guard: !env.WEBHOOK_SECRET
if ! grep -qE '!env\.WEBHOOK_SECRET' "$WEBHOOK_FILE"; then
  fail "Webhook secret check missing fail-closed guard (!env.WEBHOOK_SECRET)"
  CHECK5_OK=false
fi

# Require a proper comparison (either !== or timingSafeEqual)
if ! grep -qE '(gitlabToken.*!==.*env\.WEBHOOK_SECRET|timingSafeEqual)' "$WEBHOOK_FILE"; then
  fail "Webhook secret comparison not found"
  CHECK5_OK=false
fi

# Flag known bypass patterns
for BYPASS in 'env\.WEBHOOK_SECRET\s*&&' 'env\.WEBHOOK_SECRET\s*\?' 'skipAuth'; do
  if grep -qE "$BYPASS" "$WEBHOOK_FILE"; then
    fail "Possible auth bypass pattern detected: $BYPASS"
    CHECK5_OK=false
  fi
done

if [ "$CHECK5_OK" = true ]; then
  pass "Webhook secret check is unconditional"
fi

# ── Check 6: Untrusted content must be sanitized or wrapped ──────────────

CHECKS=$((CHECKS + 1))
CHECK6_OK=true

# Verify append_untrusted_block function exists
if ! grep -qE 'append_untrusted_block\(\)' "$CONTEXT_FILE"; then
  fail "append_untrusted_block function not found in build-ci-context.sh"
  CHECK6_OK=false
fi

# Verify sanitize_metadata function exists
if ! grep -qE 'sanitize_metadata\(\)' "$CONTEXT_FILE"; then
  fail "sanitize_metadata function not found in build-ci-context.sh"
  CHECK6_OK=false
fi

# Multi-line content must be wrapped with append_untrusted_block
for VAR in ISSUE_DESC MR_DESC REVIEW_NOTES CR_REPORT; do
  if grep -qE "$VAR" "$CONTEXT_FILE"; then
    if ! grep -qE "append_untrusted_block.*$VAR" "$CONTEXT_FILE"; then
      fail "$VAR is not wrapped with append_untrusted_block"
      CHECK6_OK=false
    fi
  fi
done

# Single-line metadata must be sanitized with sanitize_metadata
for VAR in ISSUE_TITLE ISSUE_LABELS MR_TITLE MR_AUTHOR MR_SOURCE MR_TARGET MR_LABELS TOP_AUTHOR; do
  if grep -qE "$VAR" "$CONTEXT_FILE"; then
    if ! grep -qE "${VAR}=.*sanitize_metadata" "$CONTEXT_FILE"; then
      fail "$VAR is not sanitized with sanitize_metadata"
      CHECK6_OK=false
    fi
  fi
done

if [ "$CHECK6_OK" = true ]; then
  pass "Untrusted content properly sanitized or wrapped"
fi

# ── Check 7: No hardcoded secrets in AI integration files ────────────────

CHECKS=$((CHECKS + 1))
CHECK7_OK=true

for f in "${AI_FILES[@]}"; do
  [ -f "$f" ] || continue
  BASENAME=$(basename "$f")

  # Anthropic API keys (sk-ant-...)
  if grep -qE 'sk-ant-[a-zA-Z0-9]{10,}' "$f"; then
    fail "Possible hardcoded Anthropic API key in $BASENAME"
    CHECK7_OK=false
  fi

  # GitLab personal access tokens (glpat-...)
  if grep -qE 'glpat-[a-zA-Z0-9_\-]{20,}' "$f"; then
    fail "Possible hardcoded GitLab token in $BASENAME"
    CHECK7_OK=false
  fi

  # Generic key=value secrets (skip env var references like $VAR or ${VAR})
  if grep -qE '(api_key|api_secret|secret_key|private_key)\s*=\s*"[a-zA-Z0-9]{20,}"' "$f"; then
    fail "Possible hardcoded secret in $BASENAME"
    CHECK7_OK=false
  fi
done

if [ "$CHECK7_OK" = true ]; then
  pass "No hardcoded secrets found in AI integration files"
fi

# ── Summary ──────────────────────────────────────────────────────────────

echo ""
echo "═══════════════════════════════════════════"
echo "  AI Security Validation: $CHECKS checks, $ERRORS failed"
echo "═══════════════════════════════════════════"

if [ "$ERRORS" -gt 0 ]; then
  echo ""
  echo "Fix the above failures before merging changes to AI integration files."
  exit 1
fi

echo ""
echo "All checks passed."
exit 0
