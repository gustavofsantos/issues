#!/bin/sh
# One run of the interface, on the data in $ISSUES_DIR, while an agent works.
set -e
cd "$ISSUES_DIR/mem1"
# The list fits on the screen. Without stderr in the terminal, i5 would not
# take this for a person.
i5 list | cut -f1 | tail -n +8 | while read -r id; do i5 "done" "$id"; done >/dev/null
AI_AGENT=codex
export AI_AGENT
printf 'Add CSV export\n\nWith the same columns as the list.\n' | i5 add >/dev/null
(
	while sleep 1 && kill -0 $$; do
		id=$(echo "Found at $(date +%T)" | i5 add)
		echo "Is this urgent?" | i5 ask "$id"
	done
) >/dev/null 2>&1 &
unset AI_AGENT
exec i5
