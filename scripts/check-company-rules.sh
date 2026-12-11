#!/usr/bin/env bash
# Copyright The Linux Foundation and each contributor to LFX.
# SPDX-License-Identifier: MIT
#
# Renders the chart and asserts the Heimdall rules for the formation company
# routes: every route resolves to the one rule it should, and that rule carries
# the guard its kind requires. Needs helm and yq (mikefarah, v4).
#
# Heimdall resolves a request to the rule whose route matches with the most
# literal segments (`:name` is a one-segment wildcard that loses to a literal).
# The same rule is applied here, so a rule that starts shadowing another, or a
# route left without a rule, fails this check rather than going unnoticed.
set -euo pipefail

cd "$(dirname "$0")/.."
chart=charts/lfx-v2-formation-service
team=formation
fail=0

rendered=$(helm template formation "$chart" --namespace lfx --set image.tag=check \
  --set "app.formationTeamName=$team")

rules=$(printf '%s' "$rendered" | yq 'select(.kind == "RuleSet") | .spec.rules[] | [
  .id,
  (.match.methods | join(",")),
  .match.routes[0].path,
  ([.execute[] | select(has("authenticator")) | .authenticator] | join(",")),
  ([.execute[] | select(has("authorizer")) | .authorizer + ":" + (.config.values.relation // "") + ":" + (.config.values.object // "")] | join(","))
] | @tsv')

if [ -z "$rules" ]; then
  echo "FAIL: no rules rendered (is heimdall.enabled true and openfga.enabled true by default?)" >&2
  exit 1
fi

# best_match METHOD PATH -> prints "id<TAB>authn<TAB>authz" or "none"; "ambiguous" on a tie.
best_match() {
  local method=$1 path=$2
  printf '%s\n' "$rules" | awk -F'\t' -v m="$method" -v p="$path" '
    BEGIN { n = split(p, req, "/"); best = -1; ties = 0 }
    {
      split($2, ms, ","); ok = 0
      for (i in ms) if (ms[i] == m) ok = 1
      if (!ok) next
      k = split($3, pat, "/")
      if (k != n) next
      score = 0; match_all = 1
      for (i = 1; i <= k; i++) {
        if (substr(pat[i], 1, 1) == ":") continue
        if (pat[i] != req[i]) { match_all = 0; break }
        score++
      }
      if (!match_all) next
      if (score > best) { best = score; line = $1 "\t" $4 "\t" $5; ties = 0 }
      else if (score == best) ties++
    }
    END { if (best < 0) print "none"; else if (ties > 0) print "ambiguous"; else print line }'
}

uuid=0b9c1a52-6f0e-4a57-8f3c-3c1d6a3f9b10
p=/formations/proj-1

# kind: team | requester | none (no rule: the gateway refuses) | <rule id> for existing routes
check() {
  local method=$1 path=$2 want=$3 kind=$4
  local got id authn authz
  got=$(best_match "$method" "$path")
  if [ "$kind" = none ]; then
    if [ "$got" != none ]; then echo "FAIL $method $path: expected no rule, got ${got%%$'\t'*}" >&2; fail=1; else echo "ok   $method $path -> no rule"; fi
    return
  fi
  if [ "$got" = none ] || [ "$got" = ambiguous ]; then echo "FAIL $method $path: $got" >&2; fail=1; return; fi
  IFS=$'\t' read -r id authn authz <<<"$got"
  if [ "$id" != "rule:lfx:lfx-v2-formation-service:$want" ]; then
    echo "FAIL $method $path: resolved to $id, want $want" >&2; fail=1; return
  fi
  case $kind in
    team)
      if [ "$authz" != "openfga_check:member:team:$team" ]; then echo "FAIL $method $path: team route guard is '$authz'" >&2; fail=1; return; fi ;;
    requester)
      if [[ ",$authn," == *",anonymous_authenticator,"* ]]; then echo "FAIL $method $path: requester route allows anonymous" >&2; fail=1; return; fi
      if [ "$authn" != oidc ]; then echo "FAIL $method $path: requester route authenticators are '$authn', want oidc" >&2; fail=1; return; fi
      if [ "$authz" != "allow_all::" ]; then echo "FAIL $method $path: requester route authorizer is '$authz', want allow_all" >&2; fail=1; return; fi ;;
    existing) ;;
  esac
  echo "ok   $method $path -> $want ($kind)"
}

# Team routes.
check GET    "$p/companies"                          companies:list team
check POST   "$p/companies"                          companies:create team
check GET    "$p/companies/$uuid"                    companies:get team
check PUT    "$p/companies/$uuid"                    companies:update team
check DELETE "$p/companies/$uuid"                    companies:delete team
check GET    "$p/companies/$uuid/quote"              companies:quote_get team
check PUT    "$p/companies/$uuid/quote"              companies:quote_put team
check GET    "$p/company-settings"                   companies:settings_get team
check PUT    "$p/company-settings"                   companies:settings_put team
check GET    "$p/company-requests"                   companies:requests_list team
check POST   "$p/company-requests/$uuid/accept"      companies:requests_accept team
check POST   "$p/company-requests/$uuid/decline"     companies:requests_decline team

# Requester routes, authenticated only. `mine` is a literal beside the `:uid`
# routes and must resolve to its own rule, not to a wildcard one.
check POST   "$p/company-requests"                   companies:requests_create requester
check GET    "$p/company-requests/mine"              companies:requests_mine requester
check POST   "$p/company-requests/$uuid/withdraw"    companies:requests_withdraw requester
check POST   "$p/company-requests/mine/withdraw"     companies:requests_withdraw requester

# Nothing else is routed: a verb or path with no rule is refused by the gateway.
check GET    "$p/company-requests/$uuid"             - none
check DELETE "$p/company-requests/$uuid"             - none
check PATCH  "$p/companies/$uuid"                    - none
check POST   "$p/companies/$uuid/quote"              - none
check POST   "$p/company-settings"                   - none

# The routes that already existed must still resolve to themselves.
check GET    "$p"                                    formations:get existing
check GET    "$p/activity"                           formations:get_activity existing
check GET    /formations/templates                   templates:list existing
check POST   "$p/items/charter/status"               formations:set_item_status existing

# No company rule beyond the expected set, and none without a guard of its kind.
count=$(printf '%s\n' "$rules" | grep -c ':companies:' || true)
if [ "$count" -ne 15 ]; then echo "FAIL: $count company rules rendered, want 15" >&2; fail=1; else echo "ok   15 company rules rendered"; fi

if [ "$fail" -ne 0 ]; then echo "company rule assertions FAILED" >&2; exit 1; fi
echo "company rule assertions passed"
