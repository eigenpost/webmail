# The walk's part of the dev mox (mail/compose.yaml), run inside its container by `make walk-setup` and
# `make walk-setup-down`: sh -s add|remove <walk-mox.sh.
#
# add: the site for the webmail a real install writes in domains.conf, a web handler named imapio that
# forwards every path to Eigenpost, here webmail.walk.localhost to the walk container. Setup copies it for
# each admin app host. Idempotent.
#
# remove: every web handler for a *.walk.localhost host (that site, and the admin hosts setup copied
# from it), and the mailboxes and domain a walk creates at walk.example.org, so the next walk starts
# from nothing. The dev stack's own handlers, domains and mailboxes are left as they are.
set -eu

dir=/mox/localserve
conf=$dir/domains.conf
host=webmail.walk.localhost
domain=walk.example.org
T=$(printf '\t')

# Replaces domains.conf with $1 in one step, which mox picks up on its next look at the file's time; a
# file mox wouldn't load is put back.
replace() {
	cp "$conf" "$conf.walk-old"
	mv "$1" "$conf"
	if ! mox -config "$dir/mox.conf" config test >/dev/null; then
		mv "$conf.walk-old" "$conf"
		echo "walk-mox: mox refused the changed domains.conf; it is left as it was" >&2
		exit 1
	fi
	rm "$conf.walk-old"
}

case "${1:-}" in
add)
	if grep -qxF "$T${T}Domain: $host" "$conf"; then
		exit 0
	fi
	cp "$conf" "$conf.walk"
	grep -q '^WebHandlers:$' "$conf.walk" || echo 'WebHandlers:' >>"$conf.walk"
	# First in the list, as the install puts it. Plain HTTP: the dev mox has no certificates. The handler's
	# name is a stored name kept from before the rename: installed mox configurations hold it.
	awk -v host="$host" '
		{ print }
		/^WebHandlers:$/ {
			print "\t-"
			print "\t\tLogName: imapio"
			print "\t\tDomain: " host
			print "\t\tPathRegexp: ^/"
			print "\t\tDontRedirectPlainHTTP: true"
			print "\t\tWebForward:"
			print "\t\t\tURL: http://walk:8080/"
		}
	' "$conf.walk" >"$conf.walk-new"
	rm "$conf.walk"
	replace "$conf.walk-new"
	echo "walk-mox: $host forwards to the walk"
	;;
remove)
	# Each handler is a "<tab>-" line and the more indented lines under it; the list ends at the first
	# line that isn't indented. The WebHandlers key goes too when no handler is left under it.
	awk '
		function flush() {
			if (item != "" && !drop) kept = kept item
			item = ""; drop = 0
		}
		function close_list() {
			flush()
			if (kept != "") printf "WebHandlers:\n%s", kept
			inlist = 0; kept = ""
		}
		/^WebHandlers:$/ { inlist = 1; next }
		inlist && /^\t-$/ { flush(); item = $0 "\n"; next }
		inlist && /^\t/ {
			item = item $0 "\n"
			if ($0 ~ /^\t\tDomain: ([^ ]*\.)?walk\.localhost$/) drop = 1
			next
		}
		inlist { close_list() }
		{ print }
		END { if (inlist) close_list() }
	' "$conf" >"$conf.walk-new"
	if cmp -s "$conf" "$conf.walk-new"; then
		rm "$conf.walk-new"
	else
		replace "$conf.walk-new"
		echo "walk-mox: the walk's sites are gone"
	fi
	# In the order mox allows, as the dashboard removes a domain: the mailboxes, the postmaster's address,
	# the domain, then the postmaster, which takes the domain's reports until the domain goes.
	accounts=$(mox -config "$dir/mox.conf" config account list)
	for account in $accounts; do
		case $account in
		"postmaster@$domain") ;;
		*@"$domain") mox -config "$dir/mox.conf" config account rm "$account" ;;
		esac
	done
	if grep -qxF "$T$domain:" "$conf"; then
		if grep -qF "$T$T${T}postmaster@$domain:" "$conf"; then
			mox -config "$dir/mox.conf" config address rm "postmaster@$domain"
		fi
		mox -config "$dir/mox.conf" config domain rm "$domain"
	fi
	case " $accounts " in
	*[[:space:]]"postmaster@$domain"[[:space:]]*) mox -config "$dir/mox.conf" config account rm "postmaster@$domain" ;;
	esac
	;;
*)
	echo "usage: sh -s add|remove <walk-mox.sh" >&2
	exit 2
	;;
esac
