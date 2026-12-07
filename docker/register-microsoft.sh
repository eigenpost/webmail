#!/bin/sh
# Registers Eigenpost with Microsoft, so people sign in to Outlook.com and Microsoft 365 mail through Microsoft.
# Runs inside the Azure CLI image as `eigenpost run --rm microsoft <webmail URL>...`; see docs/hosting/providers.md.
# It writes the client secret to config/microsoft-client-secret and adds the providers entry to
# config/eigenpost.yaml when the file has none yet.
set -eu

usage() {
	cat >&2 <<'EOF'
Usage: eigenpost run --rm microsoft [--tenant common|organizations|single] <webmail URL>...

  <webmail URL>   each address people open the webmail at, such as https://mail.example.com
  --tenant        who may sign in (default common):
                    common         Outlook.com, Hotmail and any Microsoft 365 organisation
                    organizations  any Microsoft 365 organisation, no personal accounts
                    single         only your own Microsoft 365 organisation
EOF
	exit 2
}

config=/etc/eigenpost
tenant=common
urls=
while [ $# -gt 0 ]; do
	case $1 in
	--tenant) [ $# -ge 2 ] || usage; tenant=$2; shift 2 ;;
	-h | --help) usage ;;
	https://* | http://localhost* | http://127.0.0.1*)
		urls="$urls ${1%/}"
		shift
		;;
	*) echo "Not a webmail URL: $1 (it must start with https://)" >&2; usage ;;
	esac
done
[ -n "$urls" ] || usage
case $tenant in
common) audience=AzureADandPersonalMicrosoftAccount ;;
organizations) audience=AzureADMultipleOrgs ;;
single) audience=AzureADMyOrg ;;
*) echo "Unknown tenant: $tenant" >&2; usage ;;
esac
[ -d "$config" ] || { echo "No config folder mounted at $config" >&2; exit 1; }


echo "Sign in to Microsoft with an account that may register apps."
# No subscription is needed to register an app; the device code works on a server with no browser.
az login --use-device-code --allow-no-subscriptions --output none

graph=00000003-0000-0000-c000-000000000000
# Look the permission ids up rather than copying them, so a typo can't grant the wrong one.
scope() {
	id=$(az ad sp show --id "$graph" --query "oauth2PermissionScopes[?value=='$1'].id | [0]" --output tsv)
	[ -n "$id" ] || { echo "Microsoft Graph has no permission $1" >&2; exit 1; }
	printf '{"id":"%s","type":"Scope"}' "$id"
}
access=$(printf '[{"resourceAppId":"%s","resourceAccess":[%s,%s,%s,%s,%s]}]' "$graph" \
	"$(scope openid)" "$(scope email)" "$(scope offline_access)" \
	"$(scope IMAP.AccessAsUser.All)" "$(scope SMTP.Send)")
echo "$access" >/tmp/access.json

# The first address names the app in the Entra list. (The image has no awk.)
first=${urls# }
first=${first%% *}
host=${first#*://}
# Created for one organisation first: personal accounts need version 2 tokens, which can only be set
# once the app exists.
# One argument per redirect address, as az expects them.
set --
for u in $urls; do
	set -- "$@" "$u/api/v1/auth/providers/microsoft/callback"
done
app=$(az ad app create --display-name "Eigenpost ($host)" --sign-in-audience AzureADMyOrg \
	--web-redirect-uris "$@" --required-resource-accesses @/tmp/access.json \
	--query appId --output tsv)
echo "Created app $app"
if [ "$audience" != AzureADMyOrg ]; then
	az ad app update --id "$app" --set api.requestedAccessTokenVersion=2
	az ad app update --id "$app" --sign-in-audience "$audience"
fi

expires=$(date -u -d '+2 years' +%Y-%m-%d)
secret=$(az ad app credential reset --id "$app" --display-name eigenpost --end-date "$expires" \
	--query password --output tsv)
umask 077
printf '%s' "$secret" >"$config/microsoft-client-secret"
# The backend runs as 65532 and must read it.
chown 65532:65532 "$config/microsoft-client-secret"
secret=

if [ "$tenant" = single ]; then
	tenant=$(az account show --query tenantId --output tsv)
fi

block=$(printf 'providers:\n  microsoft:\n    clientId: "%s"\n    clientSecretFile: microsoft-client-secret\n    tenant: %s\n' "$app" "$tenant")
if [ -f "$config/eigenpost.yaml" ] && ! grep -q '^providers:' "$config/eigenpost.yaml"; then
	printf '\n%s\n' "$block" >>"$config/eigenpost.yaml"
	echo "Added the providers entry to config/eigenpost.yaml."
else
	echo "config/eigenpost.yaml already has providers (or doesn't exist). Put this under it:"
	echo "$block"
fi
az logout

cat <<EOF

Done. The secret is in config/microsoft-client-secret and expires on $expires; run this again before then.
Restart the backend:  eigenpost restart backend
Allow the addresses that will use the button in signin.allow, for example:
  eigenpost run --rm config domain-add outlook.com
EOF
