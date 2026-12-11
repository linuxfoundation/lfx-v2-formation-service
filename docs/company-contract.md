# Company Contract — Formation Service

Routes, storage and access rules for formation companies: the companies on a project in
formation, member requests to join, press release quote status, and the per-project quote switch.

Part of linuxfoundation/lfx-self-serve#5473; contract in #5476.

**Update this document in the same PR as any change to these routes, their errors or their access.**

---

## Model

The project is the deal and a company is a prospect on it. A company has **no stage of its own**.
Most of what the formation team sees per company (committee, meetings, mailing list, membership)
is derived by Self Serve from data other services hold, so this service stores only what nothing
else does:

1. Companies added by hand, often with no contact yet.
2. The team's tier, main contact and notes on any company, including ones found automatically.
3. Member requests to join a formation, for the team to accept or decline.
4. Quote status per company, and a per-project switch for quotes.

A company with no contact cannot be a committee member (members are email-keyed), hence the
separate object.

This service never changes a CDP organization or a project stage, sends an email or invite, or
calls Salesforce.

## Storage

Four tables, all keyed by an opaque `project_uid` (no foreign key to projects), created by
`schema.sql` (re-runnable, applied at startup).

| Table | Holds | Uniqueness |
| --- | --- | --- |
| `formation_companies` | A company on a project: `account_id` and `org_id` (nullable), `org_name`, `origin`, `tier`, `main_contact_name`, `main_contact_email`, `notes`, `revision`, `created_by` | `(project_uid, account_id)` where present; `(project_uid, lower(btrim(org_name)))` |
| `formation_company_requests` | A member request: requester, message, `status`, `decided_by`, `decided_at`, `company_uid` | One pending request per company per project, on two independent partial indexes where `status = 'pending'`: `(project_uid, account_id)` where present, and `(project_uid, lower(btrim(org_name)))`. Either key colliding is a 409, so the same name under a different account id is also refused |
| `formation_company_quotes` | Quote `status`, `quote_text`, `approved_by`, `approved_at`; one row per company, cascades with it | `company_uid` |
| `formation_company_settings` | `quotes_enabled` per project | `project_uid` |

`origin` says how a company row came to exist:

| Origin | Meaning | Deletable |
| --- | --- | --- |
| `added` | The team added it by hand | yes |
| `requested` | A member request was accepted and no matching company existed | no |
| `annotated` | A company found automatically that the team added a note, tier or contact to | no |

Request `status` is `pending`, `accepted`, `declined` or `withdrawn`. Decided and withdrawn
requests do not count towards the one-pending rule, so a company may ask again.

Quote `status` is `not_requested`, `requested`, `in_review` or `approved`. Any status may follow
any status. Approving records the approver and time; any other status clears them.

Quote and settings rows are created on first write. Until then a read returns `not_requested` /
`quotes_enabled: true` at revision 0, and a write with `If-Match: 0` creates the row.

`main_contact_email` is PII. It is returned and accepted only on team routes, and is never logged.
Requester routes return no contact email, and omit `decided_by` on a decided request so a member
company is not told which staff member decided.

## Routes

All routes sit under `/formations/{project_uid}` and take `?v=1`. Every mutation of an existing
row takes `If-Match: <revision>`; a stale revision is a 412. Single-resource responses carry the
new revision as `ETag` (bare digits).

### Team routes

The caller must be a member of the formation team.

| Method and path | Purpose |
| --- | --- |
| `GET /companies` | List the project's companies |
| `POST /companies` | Add a company (`origin` `added` or `annotated`; default `added`) |
| `GET /companies/{uid}` | Read one |
| `PUT /companies/{uid}` | Replace the editable fields (omitting a field clears it) |
| `DELETE /companies/{uid}` | Delete; only `origin = added`, otherwise 409 `company_not_hand_added` |
| `GET /companies/{uid}/quote` | Read quote status |
| `PUT /companies/{uid}/quote` | Set quote status and text |
| `GET /company-settings` | Read the quote switch |
| `PUT /company-settings` | Set the quote switch. Turning quotes off does not block `PUT .../quote`; the switch tells readers whether to show the workflow |
| `GET /company-requests` | List every request |
| `POST /company-requests/{uid}/accept` | Accept: link the project's matching company (account id first, else normalised name) and keep its origin, or create one with origin `requested`; records who and when |
| `POST /company-requests/{uid}/decline` | Decline; records who and when |

### Requester routes

The caller must be authenticated; nothing else is asked of the gateway.

| Method and path | Purpose |
| --- | --- |
| `POST /company-requests` | Ask to join. The requester is the caller's principal, never the payload. The project must be in a formation stage (`model.FormingStage`, read through the project reader). One pending request per company per project |
| `GET /company-requests/mine` | The caller's own requests on this project |
| `POST /company-requests/{uid}/withdraw` | Withdraw the caller's own pending request; anyone else's is a 403 `not_request_owner` |

Whether the requesting company is a Gold or Platinum member is checked by Self Serve before it
calls this service.

## Errors

A `CompanyError` with a machine-readable `reason`; switch on `reason`, not the status. Every payload check (email shape, lengths, ids, origin and quote status values) is made in the service rather than by Goa's generated decoders, so a refusal is always this shape. The one exception is the `v` query parameter, which is validated by the generated decoder as on every route.
`mapFormationCompanyError` (`internal/service/company.go`) builds it from the domain sentinels.

| Status | Reasons |
| --- | --- |
| 400 | `org_name_required`, `field_too_long`, `contact_email_invalid`, `origin_invalid`, `quote_status_invalid`, `company_uid_invalid`, `request_uid_invalid` |
| 403 | `not_request_owner`, `principal_required` (service-side; the gateway's own 403 has no body of this shape) |
| 404 | `not_found` (also an id on another project's path, and an unknown project on request create) |
| 409 | `company_duplicate`, `company_not_hand_added`, `request_duplicate`, `request_not_pending`, `project_not_in_formation` |
| 412 | `version_mismatch` |

## Access

There is no OpenFGA type behind these routes in v1, and the service publishes no tuples and no
index documents for them. Reads are served from Postgres.

- **Team routes**: the gateway checks `member` on `team:{app.formationTeamName}`
  (`charts/lfx-v2-formation-service/templates/ruleset.yaml`, rules
  `rule:lfx:lfx-v2-formation-service:companies:*`). The same value is passed to the service as
  `APPLICATION_FORMATION_TEAM`, so the two cannot diverge.
- **Requester routes**: the rules authenticate with `oidc` only (no `anonymous_authenticator`) and
  use `allow_all`. Ownership is enforced in the service from the token's principal, and the
  anonymous principal is refused with 403 as a second line.
- Nothing is readable through the project's own grants or publicly.

`scripts/check-company-rules.sh` (`make check-company-rules`, run in CI) renders the chart and
asserts that every route above resolves to its own rule with the right guard, that
`company-requests/mine` is not shadowed by a `:uid` route, and that undeclared verbs and paths
have no rule.

A project whose uid is the literal `templates` collides with the template admin routes
(`/formations/templates/...`); project uids are UUIDs, so this does not arise.

## Deferred

- A viewer relation for companies taking part in a formation, and the OpenFGA type it needs
  (lfx-self-serve#7000). A type would also need `delete_access` handling for its team tuples: the
  non-`global_` team tuple survives a delete (see `fga-contract.md`).
- Index documents, if a cross-project company list needs them.
- Salesforce or HubSpot leads for non-members; bulk import.
