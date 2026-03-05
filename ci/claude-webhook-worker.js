/**
 * Cloudflare Worker: GitLab @claude mention webhook handler.
 *
 * Receives GitLab Note webhook events, checks if @claude is mentioned,
 * and triggers the CI pipeline with the comment as the AI prompt.
 *
 * Environment variables (set in Cloudflare Worker settings):
 *   GITLAB_TRIGGER_TOKEN  - Pipeline trigger token
 *   WEBHOOK_SECRET        - GitLab webhook secret token for verification
 *   GITLAB_PROJECT_ID     - GitLab project numeric ID (optional, defaults to 36018613)
 *
 * Rate limiting: 60 requests/minute per IP via Workers Rate Limiting binding.
 *   Configured in wrangler.toml (RATE_LIMITER binding).
 */

const GITLAB_API = "https://gitlab.com/api/v4";
const MENTION = "@claude";
const MAX_PROMPT_LENGTH = 4000;
const BRANCH_RE = /^[a-zA-Z0-9/_.\-]{1,255}$/;

const SECURITY_HEADERS = {
  "Content-Type": "text/plain; charset=utf-8",
  "X-Content-Type-Options": "nosniff",
  "Cache-Control": "no-store",
};

function respond(body, status) {
  return new Response(body, { status, headers: SECURITY_HEADERS });
}

/**
 * Constant-time string comparison using SHA-256 digestion.
 * Prevents timing-based brute-force attacks on the webhook secret.
 */
async function timingSafeEqual(a, b) {
  if (typeof a !== "string" || typeof b !== "string") return false;
  const encoder = new TextEncoder();
  const [hashA, hashB] = await Promise.all([
    crypto.subtle.digest("SHA-256", encoder.encode(a)),
    crypto.subtle.digest("SHA-256", encoder.encode(b)),
  ]);
  const viewA = new Uint8Array(hashA);
  const viewB = new Uint8Array(hashB);
  let result = 0;
  for (let i = 0; i < viewA.length; i++) result |= viewA[i] ^ viewB[i];
  return result === 0;
}

/** Validate that value is a positive integer and return as string, or null. */
function safeIID(value) {
  const n = parseInt(value, 10);
  return Number.isInteger(n) && n > 0 && n < 1_000_000 ? String(n) : null;
}

export default {
  async fetch(request, env) {
    if (request.method !== "POST") {
      return respond("Method not allowed", 405);
    }

    // Rate limit by client IP — protects against brute-force and abuse
    if (env.RATE_LIMITER) {
      const clientIP = request.headers.get("CF-Connecting-IP") || "unknown";
      const { success } = await env.RATE_LIMITER.limit({ key: clientIP });
      if (!success) {
        return respond("Rate limit exceeded", 429);
      }
    }

    // Verify webhook secret (unconditional, timing-safe)
    const gitlabToken = request.headers.get("X-Gitlab-Token");
    if (
      !env.WEBHOOK_SECRET ||
      !(await timingSafeEqual(gitlabToken ?? "", env.WEBHOOK_SECRET))
    ) {
      return respond("Unauthorized", 401);
    }

    const event = request.headers.get("X-Gitlab-Event");
    if (event !== "Note Hook") {
      return respond("Ignored event", 200);
    }

    let payload;
    try {
      payload = await request.json();
    } catch {
      return respond("Bad Request", 400);
    }
    const note = payload.object_attributes?.note || "";

    if (!note.toLowerCase().includes(MENTION)) {
      return respond("No @claude mention", 200);
    }

    // Validate ref (branch name) — reject unsafe characters
    // Use target_branch for MR events: source_branch lives in the fork and
    // doesn't exist in the target project; target_branch is always valid here.
    const rawRef =
      payload.merge_request?.target_branch ||
      payload.object_attributes?.ref ||
      "develop";

    if (!BRANCH_RE.test(rawRef)) {
      console.error("Rejected invalid ref:", rawRef);
      return respond("Bad Request", 400);
    }

    // Build prompt from the comment, enforce length cap
    const prompt = note
      .replace(/@claude/gi, "")
      .trim()
      .slice(0, MAX_PROMPT_LENGTH);

    if (!env.GITLAB_TRIGGER_TOKEN) {
      console.error("GITLAB_TRIGGER_TOKEN is not set");
      return respond("Internal Server Error", 500);
    }

    // Trigger the pipeline
    const form = new URLSearchParams();
    form.set("token", env.GITLAB_TRIGGER_TOKEN);
    form.set("ref", rawRef);
    form.set("variables[CLAUDE_TRIGGER]", "true");
    form.set("variables[AI_FLOW_INPUT]", prompt);

    // Pass validated MR/issue context if available
    const mrIID = safeIID(payload.merge_request?.iid);
    if (mrIID) {
      form.set("variables[AI_MR_IID]", mrIID);
    }
    const issueIID = safeIID(payload.issue?.iid);
    if (issueIID) {
      form.set("variables[AI_ISSUE_IID]", issueIID);
    }

    const projectId = env.GITLAB_PROJECT_ID || "36018613";
    const triggerUrl = `${GITLAB_API}/projects/${projectId}/trigger/pipeline`;
    const res = await fetch(triggerUrl, { method: "POST", body: form });

    if (!res.ok) {
      const body = await res.text();
      console.error("GitLab trigger failed:", res.status, body);
      return respond("Pipeline trigger failed", 502);
    }

    return respond("Pipeline triggered", 200);
  },
};
