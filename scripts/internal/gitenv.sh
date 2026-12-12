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
