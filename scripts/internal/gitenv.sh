# Clear inherited GIT_* variables except the config and exec-path set kept by
# internal/testgit and review/gitguard (GIT_CONFIG_NOSYSTEM, GIT_CONFIG_GLOBAL,
# GIT_CONFIG_SYSTEM, GIT_EXEC_PATH). Sourced by shell scripts before they
# export their own GIT_AUTHOR_*/GIT_COMMITTER_* or run git.
if [ -n "${BASH_VERSION:-}" ]; then
	eval 'for _kaagaz_git_k in "${!GIT_@}"; do
		case "$_kaagaz_git_k" in
		GIT_CONFIG_NOSYSTEM | GIT_CONFIG_GLOBAL | GIT_CONFIG_SYSTEM | GIT_EXEC_PATH) ;;
		*) unset "$_kaagaz_git_k" ;;
		esac
	done'
else
	for _kaagaz_git_k in $(awk 'BEGIN { for (k in ENVIRON) if (k ~ /^GIT_/) print k }'); do
		case "$_kaagaz_git_k" in
		GIT_CONFIG_NOSYSTEM | GIT_CONFIG_GLOBAL | GIT_CONFIG_SYSTEM | GIT_EXEC_PATH) ;;
		*) unset "$_kaagaz_git_k" ;;
		esac
	done
fi
unset _kaagaz_git_k
# kaagaz_public URL...: true when a line of URL is the public repository, github.com's
# somefunprojects/kaagaz, which takes nothing from this machine but the front's export (front,
# 2026-12-12; origin is the private kaagaz-dev): github.com (any host ending so, any port), then ':'
# or '/', then somefunprojects/kaagaz, then nothing, ".git" or slashes; any case (GitHub ignores it).
# Used by scripts/githooks/pre-push and scripts/land's log pusher (it runs with no hooks).
kaagaz_public() { printf '%s\n' "$@" | grep -Eiq 'github\.com\.?(:[0-9]+)?[:/]+(\./+)*somefunprojects/+(\./+)*kaagaz(\.git)?(/+\.)*/*$'; } # also "//", "/./" and a host's trailing dot (mach/push-editor round 1)
