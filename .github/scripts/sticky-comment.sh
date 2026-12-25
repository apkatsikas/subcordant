#!/usr/bin/env bash
# Creates or updates a single PR comment. An empty body only updates an existing comment.
# Usage: GH_TOKEN=... REPO=owner/name PR=123 sticky-comment.sh <body.md>
set -euo pipefail

marker='<!-- deprecated-dependencies -->'
id=$(gh api "repos/$REPO/issues/$PR/comments?per_page=100" --paginate \
  --jq ".[] | select(.user.login == \"github-actions[bot]\" and (.body | startswith(\"$marker\"))) | .id" | head -n 1)

body=$(cat "$1")
if [[ -z "$body" ]]; then
  [[ -n "$id" ]] || exit 0
  body='No deprecated dependencies.'
fi

if [[ -n "$id" ]]; then
  gh api -X PATCH "repos/$REPO/issues/comments/$id" -f body="$marker"$'\n'"$body" --silent
else
  gh api -X POST "repos/$REPO/issues/$PR/comments" -f body="$marker"$'\n'"$body" --silent
fi
