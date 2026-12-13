#!/bin/sh
# Read-only checks against a real app on Google Play.
#
#   scripts/live-check.sh [path to playship]
#
# The app and the credentials come from the environment or the default
# profile, as for any playship command. Every command runs under the
# read-only policy, and the one command that is not a read is a dry run,
# so nothing here can change the app.
#
# Only the name of each check and its result are printed. This runs in CI,
# where logs are public, and the commands' own output names the app, its
# releases and its service account. Set LIVE_CHECK_VERBOSE=1 on your own
# machine to see what a failing command printed.
set -u

bin=${1:-./bin/playship}
export PLAYSHIP_POLICY=read-only
failed=0

run() {
	if [ "${LIVE_CHECK_VERBOSE:-}" = 1 ]; then
		"$bin" "$@" >/dev/null
	else
		"$bin" "$@" >/dev/null 2>&1
	fi
}

# check NAME WANT ARGS...: the command must exit with WANT.
check() {
	name=$1
	want=$2
	shift 2
	run "$@"
	got=$?
	if [ "$got" -eq "$want" ]; then
		echo "ok      $name"
	else
		echo "FAILED  $name (exit $got, want $want)"
		failed=1
	fi
}

check "credentials are accepted" 0 auth status --validate
check "tracks" 0 tracks list
check "app bundles" 0 bundles list
check "store listings" 0 listings list
check "contact details" 0 details get
check "reviews" 0 reviews list
check "subscriptions" 0 subscriptions list
check "one-time products" 0 products list
# An app with no one-time products answers 204 with no body.
check "one-time products, every page" 0 products list --paginate
check "crash rate" 0 vitals crashes --days 7
check "error issues" 0 vitals issues
check "memory use" 0 vitals memory --days 7
check "serving releases" 0 vitals releases
check "apps the account can see" 0 apps list

# The read-only policy has to refuse even a rehearsal of a change, before
# anything is sent: exit code 6.
check "a change is refused" 6 listings update --language en-US --title "live check" --dry-run

exit "$failed"
