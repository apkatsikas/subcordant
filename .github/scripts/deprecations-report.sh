#!/usr/bin/env bash
# Writes a Markdown report of deprecated or retracted Go modules, comparing HEAD to BASE_REF.
# Usage: BASE_REF=HEAD^1 deprecations-report.sh <output.md>
# The output file is left empty when nothing is deprecated.
set -euo pipefail

out=$1
base_ref=${BASE_REF:-HEAD^1}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# audit <ref> <result.json>
audit() {
  local dir="$tmp/$1" file modules
  mkdir -p "$dir"
  for file in go.mod go.sum; do
    git show "$1:$file" >"$dir/$file" 2>/dev/null || rm -f "$dir/$file"
  done
  if [[ ! -f "$dir/go.mod" ]]; then
    echo '[]' >"$2"
    return
  fi
  # Only modules listed in go.mod, not the whole module graph.
  modules=$(cd "$dir" && go mod edit -json | jq -r '.Require // [] | .[].Path')
  if [[ -z "$modules" ]]; then
    echo '[]' >"$2"
    return
  fi
  # shellcheck disable=SC2086
  (cd "$dir" && GOWORK=off go list -m -u -json $modules) >"$dir/modules.json"
  jq -s 'map(select(.Deprecated or .Retracted) | {
    name: .Path,
    version: .Version,
    via: (if .Indirect then "indirect" else "direct" end),
    message: (.Deprecated // "Retracted: \(.Retracted | join("; "))")
  })' "$dir/modules.json" >"$2"
}

audit "$base_ref" "$tmp/base.json"
audit HEAD "$tmp/head.json"

jq -rn --slurpfile base "$tmp/base.json" --slurpfile head "$tmp/head.json" '
  # Module text is untrusted: code spans stop it from pinging people or adding markup.
  def code: tostring | gsub("[`\\s]+"; " ") | gsub("\\|"; "/") | "`\(.)`";
  def id: "\(.name)@\(.version)";
  def row: "| \(id | code) | \(.via) | \(.message | code) |";
  def table: "| Module | Required | Message |\n| --- | --- | --- |\n" + (map(row) | join("\n"));
  ($base[0] | map(id)) as $known
  | $head[0]
  | map(select(id | IN($known[]) | not)) as $new
  | map(select(id | IN($known[]))) as $old
  | if length == 0 then empty else
      "### Deprecated Go modules\n",
      (if ($new | length) > 0
        then "**\($new | length) added by this PR**\n\n\($new | table)\n"
        else "None added by this PR.\n" end),
      (if ($old | length) > 0
        then "<details><summary>\($old | length) already on the base branch</summary>\n\n\($old | table)\n\n</details>"
        else empty end)
    end
' >"$out"
