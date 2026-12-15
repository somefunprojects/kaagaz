# Sourced by scripts/land on a red check (front 2026-12-14, run 37): ownred_lines BASE CHECKED LOG
# prints the house rule for each failed Go test whose func is in a *_test.go the branch adds, edits
# or renames into that package's directory. Only prints; always returns 0.
ownred_lines() {
	local own pkg name f
	own=$(git diff --name-only --diff-filter=AMR "$1" "$2" -- '*_test.go' 2>/dev/null) && [ -n "$own" ] || return 0
	awk '/^(ok|\?)[ \t]/ { split("", t); next } pend && !/^FAIL\t/ { split("", t) } { pend = 0 } $0 == "FAIL" { pend = 1; next }
		rt && /^\t\t[A-Za-z]/ { n = $1; sub(/\/.*/, "", n); t[n] = 1; next } { rt = 0 } /^\trunning tests:/ { rt = 1 } # a timeout names its running tests
		/^--- FAIL: / { n = $3; sub(/\/.*/, "", n); t[n] = 1 } /^FAIL\t/ { for (n in t) print $2, n; split("", t) }' "$3" 2>/dev/null | sort -u | while read -r pkg name; do
		for f in $own; do
			case "/$pkg/" in */"$(dirname "$f")"/) git grep -qE "^func $name\(" "$2" -- "$f" 2>/dev/null || continue
				echo "land: $name ($f) is in a test file this branch adds or edits: no requeue on a changed test until its cause is shown by forcing it (red N of N in a throwaway copy, -cpu 1; green after the cure; both counts in the row; notes/AGENT-HOUSE-RULES.md)"; break ;; esac
		done
	done
	return 0
}
