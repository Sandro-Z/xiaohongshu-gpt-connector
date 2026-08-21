#!/bin/sh
set -eu

project_dir=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
skill_dir=$project_dir/skills/xhs-web-research
skill_file=$skill_dir/SKILL.md
agent_file=$skill_dir/agents/openai.yaml

fail() {
  printf 'ChatGPT skill validation failed: %s\n' "$*" >&2
  exit 1
}

test -f "$skill_file" || fail "missing skills/xhs-web-research/SKILL.md"
test -f "$agent_file" || fail "missing skills/xhs-web-research/agents/openai.yaml"

grep -qx -- 'name: xhs-web-research' "$skill_file" || fail "unexpected skill name"
grep -q '^description: .*check_login_status' "$skill_file" || fail "description must advertise the mandatory MCP call"
grep -qx -- '  allow_implicit_invocation: true' "$agent_file" || fail "implicit invocation must remain enabled"
grep -qx -- '      value: "XHS-mcp"' "$agent_file" || fail "XHS-mcp dependency is missing"

for tool_name in check_login_status search_feeds get_feed_detail user_profile get_login_qrcode; do
  grep -q -- "\`$tool_name\`" "$skill_file" || fail "workflow does not mention $tool_name"
done

if grep -Eq '127\.0\.0\.1|localhost|http://' "$agent_file"; then
  fail "web skill metadata must not point ChatGPT at a local MCP URL"
fi

printf 'ChatGPT skill validation passed: %s\n' "$skill_dir"
