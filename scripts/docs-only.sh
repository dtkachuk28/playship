#!/bin/sh
# Does a change touch only documentation and version numbers?
#
#   git diff --name-only --no-renames BASE HEAD | scripts/docs-only.sh
#
# Reads the changed paths, one per line, and prints "true" or "false". CI
# skips the macOS jobs on "true", so anything not listed here, and an empty
# list, is "false": when in doubt, everything runs.
set -u

seen=false
while IFS= read -r path || [ -n "$path" ]; do
	case $path in
	internal/* | cmd/*) echo false; exit 0 ;; # test data can be Markdown
	*.md | docs/* | server.json | LICENSE | .github/ISSUE_TEMPLATE/*) seen=true ;;
	*) echo false; exit 0 ;;
	esac
done
echo "$seen"
