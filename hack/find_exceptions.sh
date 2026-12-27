#!/usr/bin/env bash
set -euo pipefail

# Discover default cluster resources that may be false positives and write
# per-resource exception JSON files ready to merge into pkg/korvus/exceptions.

KORVUS_BIN="${KORVUS_BIN:-korvus}"
OUTPUT_DIR="${1:-exceptions}"

if ! command -v "$KORVUS_BIN" >/dev/null 2>&1; then
  printf 'Error: %s not found in PATH (set KORVUS_BIN to override)\n' "$KORVUS_BIN" >&2
  exit 1
fi

if ! command -v jq >/dev/null 2>&1; then
  printf 'Error: jq is required but was not found in PATH\n' >&2
  exit 1
fi

all_json="$("$KORVUS_BIN" all --group-by=resource -o json)"

rm -rf -- "$OUTPUT_DIR"
mkdir -p -- "$OUTPUT_DIR"

while IFS= read -r resource_type; do
  [ -z "$resource_type" ] && continue

  lower_type="$(printf '%s' "$resource_type" | tr '[:upper:]' '[:lower:]')"
  output_file="${OUTPUT_DIR}/${lower_type}s.json"

  printf '%s\n' "$all_json" | jq --arg resource_type "$resource_type" '
  {
    ("exception" + $resource_type + "s"): [
      .[$resource_type] | to_entries[] |
      {
        "Namespace": .key,
        "ResourceName": .value[]
      }
    ] | sort_by(.Namespace, .ResourceName)
  }
  ' > "$output_file"

  printf 'Processing completed for %ss, output saved to %s\n' "$resource_type" "$output_file"
done < <(printf '%s\n' "$all_json" | jq -r 'keys[]')
