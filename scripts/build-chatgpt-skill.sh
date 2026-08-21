#!/bin/sh
set -eu

project_dir=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
skill_dir=$project_dir/skills/xhs-web-research
dist_dir=$project_dir/dist
archive=$dist_dir/xhs-web-research.zip

"$project_dir/scripts/validate-chatgpt-skill.sh"
mkdir -p "$dist_dir"
rm -f "$archive"

(
  cd "$skill_dir"
  zip -q -r "$archive" SKILL.md agents
)

unzip -tq "$archive" >/dev/null
printf 'Built ChatGPT skill: %s\n' "$archive"
