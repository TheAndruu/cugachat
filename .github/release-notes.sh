#!/usr/bin/env bash
# Prints the notes for a GitHub Release: the commits after <from>, up to <to>.
# Usage: release-notes.sh <from> <to> <version>
set -euo pipefail
from="$1" to="$2" version="$3"
max=200 # GitHub limits how long release notes can be

range="$to"
if git rev-parse -q --verify "$from^{commit}" >/dev/null; then range="$from..$to"; fi

echo "## Changes"
echo
# Subjects are plain text: keep "@types/node" from notifying a GitHub user
# and "<tag>" from being read as HTML.
changes="$(git log --no-merges -n "$max" --format='- %s (%h)' "$range" | sed -e 's/</\&lt;/g' -e 's/@/@<!-- -->/g')"
echo "${changes:-No new commits: the images were rebuilt.}"
total="$(git rev-list --no-merges --count "$range")"
if [ "$total" -gt "$max" ]; then echo "- …and $((total - max)) earlier commits"; fi
echo
echo "The images are tagged \`${version#v}\`. To install or update, see the README."
