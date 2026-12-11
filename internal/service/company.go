// Copyright The Linux Foundation and each contributor to LFX.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"errors"
	"log/slog"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	svc "github.com/linuxfoundation/lfx-v2-formation-service/gen/lfx_v2_formation_service"
	"github.com/linuxfoundation/lfx-v2-formation-service/internal/domain"
	"github.com/linuxfoundation/lfx-v2-formation-service/internal/domain/model"
	"github.com/linuxfoundation/lfx-v2-formation-service/internal/domain/port"
	"github.com/linuxfoundation/lfx-v2-formation-service/pkg/constants"
	"github.com/linuxfoundation/lfx-v2-formation-service/pkg/log"
)

// Reasons the company routes add to the ones shared with items and
// applications (reasonNotFound, reasonVersionMismatch).
const (
	reasonCompanyUIDBad       = "company_uid_invalid"
	reasonRequestUIDBad       = "request_uid_invalid"
	reasonOrgNameRequired     = "org_name_required"
	reasonFieldTooLong        = "field_too_long"
	reasonContactEmailBad     = "contact_email_invalid"
	reasonOriginInvalid       = "origin_invalid"
	reasonQuoteStatusInvalid  = "quote_status_invalid"
	reasonCompanyDuplicate    = "company_duplicate"
	reasonCompanyNotHandAdded = "company_not_hand_added"
	reasonRequestDuplicate    = "request_duplicate"
	reasonRequestNotPending   = "request_not_pending"
	reasonProjectNotForming   = "project_not_in_formation"
	reasonNotRequestOwner     = "not_request_owner"
	reasonPrincipalRequired   = "principal_required"
)

var companyReasonMessages = map[string]string{
	reasonNotFound:            "no such company or request on this project",
	reasonVersionMismatch:     "if-match did not match the current revision",
	reasonCompanyUIDBad:       "the company id is not a valid uuid",
	reasonRequestUIDBad:       "the request id is not a valid uuid",
	reasonOrgNameRequired:     "the company name is required",
	reasonFieldTooLong:        "a field exceeds its maximum length",
	reasonContactEmailBad:     "the contact email is not a valid email address",
	reasonOriginInvalid:       "origin must be added or annotated",
	reasonQuoteStatusInvalid:  "the quote status is not one of the known values",
	reasonCompanyDuplicate:    "this project already has that company",
	reasonCompanyNotHandAdded: "only a company added by hand can be deleted",
	reasonRequestDuplicate:    "this company already has a pending request on this project",
	reasonRequestNotPending:   "the request is no longer pending",
	reasonProjectNotForming:   "the project is not in a formation stage that accepts requests",
	reasonNotRequestOwner:     "only the requester may do this to their own request",
	reasonPrincipalRequired:   "an authenticated user is required",
}

const (
	maxOrgNameLen = 200
	maxIDLen      = 64
	maxTierLen    = 100
	maxEmailLen   = 254
	maxNotesLen   = 5000
	maxMessageLen = 2000
	maxQuoteLen   = 5000
)

// anonymousPrincipal is what the gateway's anonymous authenticator names an
// unauthenticated caller. The requester routes are authenticated-only at the
// gateway; refusing it here as well means a rule edit cannot quietly open them.
const anonymousPrincipal = "anonymous"

// WithCompanies wires the company repository. Omitting it fails every company
// route as a 500, a deployment fault rather than a refusal the caller can act
// on.
func WithCompanies(companies port.CompanyRepository) serviceOption {
	return func(s *Service) { s.companies = companies }
}

// errCompaniesUnavailable is a plain error so it surfaces as a 500.
var errCompaniesUnavailable = errors.New("company storage is not available")

func (s *Service) companyStore(ctx context.Context, op string) (port.CompanyRepository, error) {
	if s.companies == nil {
		slog.ErrorContext(ctx, "formationService."+op+": no company repository wired")
		return nil, errCompaniesUnavailable
	}
	return s.companies, nil
}

// ---------------------------------------------------------------- errors ----

// withCompanyReason gives a bare repository sentinel a reason so
// mapFormationCompanyError can place it. conflictReason names the refusal a
// conflict or duplicate means on the calling route.
//
// Anything unrecognised is left alone and stays a 500: a refusal the routes
// did not anticipate is a fault until somebody decides what it means.
func withCompanyReason(err error, conflictReason string) error {
	var re *domain.ReasonError
	if err == nil || errors.As(err, &re) {
		return err
	}
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return domain.NewReasonError(domain.ErrNotFound, reasonNotFound)
	case errors.Is(err, domain.ErrVersionMismatch):
		return domain.NewReasonError(domain.ErrVersionMismatch, reasonVersionMismatch)
	case errors.Is(err, domain.ErrAlreadyExists), errors.Is(err, domain.ErrConflict):
		return domain.NewReasonError(domain.ErrConflict, conflictReason)
	}
	return err
}

// mapFormationCompanyError turns a domain refusal into the declared
// CompanyError, so Goa's encoder picks the status. Modelled on
// mapApplicationError, adding the 403 and 409 that one never needed. Anything
// that is not a ReasonError falls through as a 500.
func mapFormationCompanyError(err error) error {
	var re *domain.ReasonError
	if !errors.As(err, &re) {
		return err
	}

	message := re.Message
	if message == "" {
		message = companyReasonMessages[re.Reason]
	}
	if message == "" {
		message = re.Err.Error()
	}

	var name, code string
	switch {
	case errors.Is(re.Err, domain.ErrNotFound):
		name, code = "NotFound", "404"
	case errors.Is(re.Err, domain.ErrInvalidRequest):
		name, code = "BadRequest", "400"
	case errors.Is(re.Err, domain.ErrForbidden):
		name, code = "Forbidden", "403"
	case errors.Is(re.Err, domain.ErrConflict), errors.Is(re.Err, domain.ErrAlreadyExists):
		name, code = "Conflict", "409"
	case errors.Is(re.Err, domain.ErrVersionMismatch):
		name, code = "VersionMismatch", "412"
	default:
		return err
	}
	return &svc.CompanyError{Name: name, Code: code, Message: message, Reason: re.Reason}
}

func companyFail(ctx context.Context, op string, err error, conflictReason string, attrs ...any) error {
	// Attributes are identifiers only. Names, contact emails and notes are
	// never logged.
	slog.ErrorContext(ctx, "formationService."+op, append(attrs, log.ErrKey, err)...)
	return mapFormationCompanyError(withCompanyReason(err, conflictReason))
}

func invalid(reason string) error {
	return mapFormationCompanyError(domain.NewReasonError(domain.ErrInvalidRequest, reason))
}

// -------------------------------------------------------------- validation ----

func parseCompanyUID(raw string) (uuid.UUID, error) {
	uid, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, invalid(reasonCompanyUIDBad)
	}
	return uid, nil
}

func parseRequestUID(raw string) (uuid.UUID, error) {
	uid, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, invalid(reasonRequestUIDBad)
	}
	return uid, nil
}

// optional trims a nullable text field and turns blank into NULL, so "" and
// absent are one state in storage.
func optional(p *string) *string {
	if p == nil {
		return nil
	}
	v := strings.TrimSpace(*p)
	if v == "" {
		return nil
	}
	return &v
}

func tooLong(p *string, limit int) bool {
	return p != nil && len([]rune(*p)) > limit
}

// validEmail accepts a bare mailbox only: it must parse as an address with no
// display name, and its domain must be dotted labels with none empty.
func validEmail(p *string) bool {
	if p == nil {
		return true
	}
	addr, err := mail.ParseAddress(*p)
	if err != nil || addr.Address != *p || addr.Name != "" {
		return false
	}
	at := strings.LastIndex(addr.Address, "@")
	domainPart := addr.Address[at+1:]
	if !strings.Contains(domainPart, ".") {
		return false
	}
	for _, label := range strings.Split(domainPart, ".") {
		if label == "" {
			return false
		}
	}
	return true
}

// companyFields is the validated, normalised form of what a team member sets.
type companyFields struct {
	update port.CompanyUpdate
}

func validateCompanyFields(
	orgName string, accountID, orgID, tier, contactName, contactEmail, notes *string,
) (*companyFields, error) {
	name := strings.TrimSpace(orgName)
	if name == "" {
		return nil, invalid(reasonOrgNameRequired)
	}
	f := port.CompanyUpdate{
		OrgName:          name,
		AccountID:        optional(accountID),
		OrgID:            optional(orgID),
		Tier:             optional(tier),
		MainContactName:  optional(contactName),
		MainContactEmail: optional(contactEmail),
		Notes:            optional(notes),
	}
	if len([]rune(name)) > maxOrgNameLen ||
		tooLong(f.AccountID, maxIDLen) || tooLong(f.OrgID, maxIDLen) ||
		tooLong(f.Tier, maxTierLen) || tooLong(f.MainContactName, maxOrgNameLen) ||
		tooLong(f.MainContactEmail, maxEmailLen) || tooLong(f.Notes, maxNotesLen) {
		return nil, invalid(reasonFieldTooLong)
	}
	if !validEmail(f.MainContactEmail) {
		return nil, invalid(reasonContactEmailBad)
	}
	return &companyFields{update: f}, nil
}

// requesterPrincipal returns the authenticated caller, refusing the anonymous
// principal with a 403.
func requesterPrincipal(ctx context.Context) (string, error) {
	principal, _ := ctx.Value(constants.PrincipalContextID).(string)
	principal = strings.TrimSpace(principal)
	if principal == "" || principal == anonymousPrincipal {
		return "", mapFormationCompanyError(domain.NewReasonError(domain.ErrForbidden, reasonPrincipalRequired))
	}
	return principal, nil
}

func actorOf(ctx context.Context) string {
	principal, _ := ctx.Value(constants.PrincipalContextID).(string)
	return principal
}

// -------------------------------------------------------------------- wire ----

func rfc3339(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func rfc3339Ptr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := rfc3339(*t)
	return &s
}

func etagOf(revision int64) *string {
	e := strconv.FormatInt(revision, 10)
	return &e
}

func companyToWire(c *model.FormationCompany) *svc.FormationCompany {
	return &svc.FormationCompany{
		UID:              c.UID.String(),
		ProjectUID:       c.ProjectUID,
		Origin:           string(c.Origin),
		Revision:         c.Revision,
		CreatedBy:        c.CreatedBy,
		CreatedAt:        rfc3339(c.CreatedAt),
		UpdatedAt:        rfc3339(c.UpdatedAt),
		OrgName:          c.OrgName,
		AccountID:        c.AccountID,
		OrgID:            c.OrgID,
		Tier:             c.Tier,
		MainContactName:  c.MainContactName,
		MainContactEmail: c.MainContactEmail,
		Notes:            c.Notes,
	}
}

func companyResult(c *model.FormationCompany) *svc.FormationCompanyResult {
	return &svc.FormationCompanyResult{Company: companyToWire(c), Etag: etagOf(c.Revision)}
}

// requestToWire projects a request. The requester's own routes (team false)
// leave out who decided, since that names a member of staff to a member
// company; a withdrawal is the requester's own act and stays.
func requestToWire(r *model.FormationCompanyRequest, team bool) *svc.FormationCompanyRequest {
	out := &svc.FormationCompanyRequest{
		UID:         r.UID.String(),
		ProjectUID:  r.ProjectUID,
		OrgName:     r.OrgName,
		AccountID:   r.AccountID,
		OrgID:       r.OrgID,
		RequestedBy: r.RequestedBy,
		Message:     r.Message,
		Status:      string(r.Status),
		DecidedAt:   rfc3339Ptr(r.DecidedAt),
		Revision:    r.Revision,
		CreatedAt:   rfc3339(r.CreatedAt),
		UpdatedAt:   rfc3339(r.UpdatedAt),
	}
	if team || r.Status == model.CompanyRequestWithdrawn {
		out.DecidedBy = r.DecidedBy
	}
	if r.CompanyUID != nil {
		s := r.CompanyUID.String()
		out.CompanyUID = &s
	}
	return out
}

func requestResult(r *model.FormationCompanyRequest, team bool) *svc.FormationCompanyRequestResult {
	return &svc.FormationCompanyRequestResult{Request: requestToWire(r, team), Etag: etagOf(r.Revision)}
}

func requestList(rs []*model.FormationCompanyRequest, team bool) *svc.FormationCompanyRequestList {
	out := &svc.FormationCompanyRequestList{Requests: make([]*svc.FormationCompanyRequest, 0, len(rs))}
	for _, r := range rs {
		out.Requests = append(out.Requests, requestToWire(r, team))
	}
	return out
}

func quoteToWire(companyUID uuid.UUID, q *model.FormationCompanyQuote) *svc.FormationCompanyQuote {
	if q == nil {
		return &svc.FormationCompanyQuote{
			CompanyUID: companyUID.String(), Status: string(model.QuoteNotRequested), Revision: 0,
		}
	}
	return &svc.FormationCompanyQuote{
		CompanyUID: q.CompanyUID.String(),
		Status:     string(q.Status),
		QuoteText:  q.QuoteText,
		ApprovedBy: q.ApprovedBy,
		ApprovedAt: rfc3339Ptr(q.ApprovedAt),
		Revision:   q.Revision,
		UpdatedAt:  func() *string { s := rfc3339(q.UpdatedAt); return &s }(),
	}
}

func settingsToWire(projectUID string, s *model.FormationCompanySettings) *svc.FormationCompanySettings {
	if s == nil {
		return &svc.FormationCompanySettings{ProjectUID: projectUID, QuotesEnabled: true, Revision: 0}
	}
	u := rfc3339(s.UpdatedAt)
	return &svc.FormationCompanySettings{
		ProjectUID: s.ProjectUID, QuotesEnabled: s.QuotesEnabled, Revision: s.Revision, UpdatedAt: &u,
	}
}

// ---------------------------------------------------------------- companies ----

// ListCompanies lists a project's companies.
func (s *Service) ListCompanies(ctx context.Context, p *svc.ListCompaniesPayload) (*svc.FormationCompanyList, error) {
	store, err := s.companyStore(ctx, "list-companies")
	if err != nil {
		return nil, err
	}
	rows, err := store.ListCompanies(ctx, p.ProjectUID)
	if err != nil {
		return nil, companyFail(ctx, "list-companies", err, reasonCompanyDuplicate, "project_uid", p.ProjectUID)
	}
	out := &svc.FormationCompanyList{Companies: make([]*svc.FormationCompany, 0, len(rows))}
	for _, c := range rows {
		out.Companies = append(out.Companies, companyToWire(c))
	}
	return out, nil
}

// CreateCompany adds a company, typically with no contact yet.
func (s *Service) CreateCompany(ctx context.Context, p *svc.CreateCompanyPayload) (*svc.FormationCompanyResult, error) {
	store, err := s.companyStore(ctx, "create-company")
	if err != nil {
		return nil, err
	}
	origin := model.CompanyOriginAdded
	if p.Origin != nil && strings.TrimSpace(*p.Origin) != "" {
		origin = model.CompanyOrigin(*p.Origin)
	}
	// A requested company exists only because a request was accepted.
	if origin != model.CompanyOriginAdded && origin != model.CompanyOriginAnnotated {
		return nil, invalid(reasonOriginInvalid)
	}
	f, err := validateCompanyFields(p.OrgName, p.AccountID, p.OrgID, p.Tier,
		p.MainContactName, p.MainContactEmail, p.Notes)
	if err != nil {
		return nil, err
	}

	created, err := store.CreateCompany(ctx, &model.FormationCompany{
		ProjectUID:       p.ProjectUID,
		AccountID:        f.update.AccountID,
		OrgID:            f.update.OrgID,
		OrgName:          f.update.OrgName,
		Origin:           origin,
		Tier:             f.update.Tier,
		MainContactName:  f.update.MainContactName,
		MainContactEmail: f.update.MainContactEmail,
		Notes:            f.update.Notes,
		CreatedBy:        actorOf(ctx),
	})
	if err != nil {
		return nil, companyFail(ctx, "create-company", err, reasonCompanyDuplicate, "project_uid", p.ProjectUID)
	}
	slog.InfoContext(ctx, "formationService.create-company",
		"project_uid", p.ProjectUID, "company_uid", created.UID, "origin", created.Origin)
	return companyResult(created), nil
}

// GetCompany reads one company.
func (s *Service) GetCompany(ctx context.Context, p *svc.GetCompanyPayload) (*svc.FormationCompanyResult, error) {
	store, err := s.companyStore(ctx, "get-company")
	if err != nil {
		return nil, err
	}
	uid, err := parseCompanyUID(p.UID)
	if err != nil {
		return nil, err
	}
	c, err := store.GetCompany(ctx, p.ProjectUID, uid)
	if err != nil {
		return nil, companyFail(ctx, "get-company", err, reasonCompanyDuplicate, "company_uid", uid)
	}
	return companyResult(c), nil
}

// UpdateCompany replaces a company's editable fields. It never changes origin:
// annotating a company found automatically is a create with origin annotated.
func (s *Service) UpdateCompany(ctx context.Context, p *svc.UpdateCompanyPayload) (*svc.FormationCompanyResult, error) {
	store, err := s.companyStore(ctx, "update-company")
	if err != nil {
		return nil, err
	}
	uid, err := parseCompanyUID(p.UID)
	if err != nil {
		return nil, err
	}
	f, err := validateCompanyFields(p.OrgName, p.AccountID, p.OrgID, p.Tier,
		p.MainContactName, p.MainContactEmail, p.Notes)
	if err != nil {
		return nil, err
	}
	updated, err := store.UpdateCompany(ctx, p.ProjectUID, uid, p.IfMatch, f.update)
	if err != nil {
		return nil, companyFail(ctx, "update-company", err, reasonCompanyDuplicate, "company_uid", uid)
	}
	slog.InfoContext(ctx, "formationService.update-company", "company_uid", uid)
	return companyResult(updated), nil
}

// DeleteCompany deletes a company the team added by hand.
func (s *Service) DeleteCompany(ctx context.Context, p *svc.DeleteCompanyPayload) error {
	store, err := s.companyStore(ctx, "delete-company")
	if err != nil {
		return err
	}
	uid, err := parseCompanyUID(p.UID)
	if err != nil {
		return err
	}
	current, err := store.GetCompany(ctx, p.ProjectUID, uid)
	if err != nil {
		return companyFail(ctx, "delete-company", err, reasonCompanyNotHandAdded, "company_uid", uid)
	}
	if current.Origin != model.CompanyOriginAdded {
		return mapFormationCompanyError(domain.NewReasonError(domain.ErrConflict, reasonCompanyNotHandAdded))
	}
	if err := store.DeleteCompany(ctx, p.ProjectUID, uid, p.IfMatch); err != nil {
		return companyFail(ctx, "delete-company", err, reasonCompanyNotHandAdded, "company_uid", uid)
	}
	slog.InfoContext(ctx, "formationService.delete-company", "company_uid", uid)
	return nil
}

// ---------------------------------------------------------------- requests ----

// CreateCompanyRequest records a member company's request to join a formation.
//
// The requester is the caller. The project must be in a formation stage, which
// is the same stage rule the checklist uses (model.FormingStage) read through
// the project reader, not reimplemented and not routed through the reconciler.
// Gold or Platinum eligibility is Self Serve's check, made before this call.
func (s *Service) CreateCompanyRequest(
	ctx context.Context, p *svc.CreateCompanyRequestPayload,
) (*svc.FormationCompanyRequestResult, error) {
	store, err := s.companyStore(ctx, "create-company-request")
	if err != nil {
		return nil, err
	}
	principal, err := requesterPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(p.OrgName)
	if name == "" {
		return nil, invalid(reasonOrgNameRequired)
	}
	accountID, orgID, message := optional(p.AccountID), optional(p.OrgID), optional(p.Message)
	if len([]rune(name)) > maxOrgNameLen || tooLong(accountID, maxIDLen) ||
		tooLong(orgID, maxIDLen) || tooLong(message, maxMessageLen) {
		return nil, invalid(reasonFieldTooLong)
	}

	if s.projects == nil {
		slog.ErrorContext(ctx, "formationService.create-company-request: no project reader wired")
		return nil, errors.New("project lookup is not available")
	}
	ref, err := s.projects.GetRef(ctx, p.ProjectUID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, mapFormationCompanyError(domain.NewReasonError(domain.ErrNotFound, reasonNotFound))
		}
		slog.ErrorContext(ctx, "formationService.create-company-request: project lookup failed",
			"project_uid", p.ProjectUID, log.ErrKey, err)
		return nil, errors.New("project lookup failed")
	}
	if !model.FormingStage(ref.SubStage) {
		return nil, mapFormationCompanyError(domain.NewReasonError(domain.ErrConflict, reasonProjectNotForming))
	}

	created, err := store.CreateRequest(ctx, &model.FormationCompanyRequest{
		ProjectUID:  p.ProjectUID,
		AccountID:   accountID,
		OrgID:       orgID,
		OrgName:     name,
		RequestedBy: principal,
		Message:     message,
	})
	if err != nil {
		return nil, companyFail(ctx, "create-company-request", err, reasonRequestDuplicate,
			"project_uid", p.ProjectUID)
	}
	slog.InfoContext(ctx, "formationService.create-company-request",
		"project_uid", p.ProjectUID, "request_uid", created.UID)
	return requestResult(created, false), nil
}

// ListCompanyRequests lists every request on a project, for the team.
func (s *Service) ListCompanyRequests(
	ctx context.Context, p *svc.ListCompanyRequestsPayload,
) (*svc.FormationCompanyRequestList, error) {
	store, err := s.companyStore(ctx, "list-company-requests")
	if err != nil {
		return nil, err
	}
	rows, err := store.ListRequests(ctx, p.ProjectUID)
	if err != nil {
		return nil, companyFail(ctx, "list-company-requests", err, reasonRequestNotPending,
			"project_uid", p.ProjectUID)
	}
	return requestList(rows, true), nil
}

// ListMyCompanyRequests lists the caller's own requests on a project. The
// filter is on the token's principal and there is no parameter to widen it.
func (s *Service) ListMyCompanyRequests(
	ctx context.Context, p *svc.ListMyCompanyRequestsPayload,
) (*svc.FormationCompanyRequestList, error) {
	store, err := s.companyStore(ctx, "list-my-company-requests")
	if err != nil {
		return nil, err
	}
	principal, err := requesterPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := store.ListRequestsBy(ctx, p.ProjectUID, principal)
	if err != nil {
		return nil, companyFail(ctx, "list-my-company-requests", err, reasonRequestNotPending,
			"project_uid", p.ProjectUID)
	}
	return requestList(rows, false), nil
}

// AcceptCompanyRequest accepts a request, linking an existing matching company
// or creating one with origin requested.
func (s *Service) AcceptCompanyRequest(
	ctx context.Context, p *svc.AcceptCompanyRequestPayload,
) (*svc.FormationCompanyRequestResult, error) {
	store, err := s.companyStore(ctx, "accept-company-request")
	if err != nil {
		return nil, err
	}
	uid, err := parseRequestUID(p.UID)
	if err != nil {
		return nil, err
	}
	req, company, err := store.AcceptRequest(ctx, p.ProjectUID, uid, p.IfMatch, actorOf(ctx))
	if err != nil {
		return nil, companyFail(ctx, "accept-company-request", err, reasonRequestNotPending,
			"request_uid", uid)
	}
	slog.InfoContext(ctx, "formationService.accept-company-request",
		"request_uid", uid, "company_uid", company.UID, "company_origin", company.Origin)
	return requestResult(req, true), nil
}

// DeclineCompanyRequest declines a request, recording who and when.
func (s *Service) DeclineCompanyRequest(
	ctx context.Context, p *svc.DeclineCompanyRequestPayload,
) (*svc.FormationCompanyRequestResult, error) {
	store, err := s.companyStore(ctx, "decline-company-request")
	if err != nil {
		return nil, err
	}
	uid, err := parseRequestUID(p.UID)
	if err != nil {
		return nil, err
	}
	req, err := store.DecideRequest(ctx, p.ProjectUID, uid, p.IfMatch,
		model.CompanyRequestDeclined, actorOf(ctx))
	if err != nil {
		return nil, companyFail(ctx, "decline-company-request", err, reasonRequestNotPending,
			"request_uid", uid)
	}
	slog.InfoContext(ctx, "formationService.decline-company-request", "request_uid", uid)
	return requestResult(req, true), nil
}

// WithdrawCompanyRequest lets a requester take back their own pending request.
//
// Ownership is the one authorization decision made here rather than at the
// gateway, because no relation names "the person who asked": the comparison is
// the request's recorded requester against the token's principal.
func (s *Service) WithdrawCompanyRequest(
	ctx context.Context, p *svc.WithdrawCompanyRequestPayload,
) (*svc.FormationCompanyRequestResult, error) {
	store, err := s.companyStore(ctx, "withdraw-company-request")
	if err != nil {
		return nil, err
	}
	principal, err := requesterPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	uid, err := parseRequestUID(p.UID)
	if err != nil {
		return nil, err
	}
	current, err := store.GetRequest(ctx, p.ProjectUID, uid)
	if err != nil {
		return nil, companyFail(ctx, "withdraw-company-request", err, reasonRequestNotPending,
			"request_uid", uid)
	}
	if current.RequestedBy != principal {
		return nil, mapFormationCompanyError(domain.NewReasonError(domain.ErrForbidden, reasonNotRequestOwner))
	}
	req, err := store.DecideRequest(ctx, p.ProjectUID, uid, p.IfMatch,
		model.CompanyRequestWithdrawn, principal)
	if err != nil {
		return nil, companyFail(ctx, "withdraw-company-request", err, reasonRequestNotPending,
			"request_uid", uid)
	}
	slog.InfoContext(ctx, "formationService.withdraw-company-request", "request_uid", uid)
	return requestResult(req, false), nil
}

// ------------------------------------------------------- quotes and settings ----

// GetCompanyQuote reads a company's quote status. No row reads as
// not_requested at revision 0.
func (s *Service) GetCompanyQuote(
	ctx context.Context, p *svc.GetCompanyQuotePayload,
) (*svc.FormationCompanyQuoteResult, error) {
	store, err := s.companyStore(ctx, "get-company-quote")
	if err != nil {
		return nil, err
	}
	uid, err := parseCompanyUID(p.UID)
	if err != nil {
		return nil, err
	}
	if _, err := store.GetCompany(ctx, p.ProjectUID, uid); err != nil {
		return nil, companyFail(ctx, "get-company-quote", err, reasonCompanyDuplicate, "company_uid", uid)
	}
	q, err := store.GetQuote(ctx, uid)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return nil, companyFail(ctx, "get-company-quote", err, reasonCompanyDuplicate, "company_uid", uid)
	}
	if err != nil {
		q = nil
	}
	return &svc.FormationCompanyQuoteResult{Quote: quoteToWire(uid, q), Etag: etagOf(quoteToWire(uid, q).Revision)}, nil
}

// PutCompanyQuote sets a company's quote. Any status may follow any status.
// Approving records who and when; any other status clears both.
func (s *Service) PutCompanyQuote(
	ctx context.Context, p *svc.PutCompanyQuotePayload,
) (*svc.FormationCompanyQuoteResult, error) {
	store, err := s.companyStore(ctx, "put-company-quote")
	if err != nil {
		return nil, err
	}
	uid, err := parseCompanyUID(p.UID)
	if err != nil {
		return nil, err
	}
	status := model.QuoteStatus(p.Status)
	if !status.Valid() {
		return nil, invalid(reasonQuoteStatusInvalid)
	}
	text := optional(p.QuoteText)
	if tooLong(text, maxQuoteLen) {
		return nil, invalid(reasonFieldTooLong)
	}
	if _, err := store.GetCompany(ctx, p.ProjectUID, uid); err != nil {
		return nil, companyFail(ctx, "put-company-quote", err, reasonCompanyDuplicate, "company_uid", uid)
	}

	next := &model.FormationCompanyQuote{CompanyUID: uid, Status: status, QuoteText: text}
	if status == model.QuoteApproved {
		by, at := actorOf(ctx), time.Now().UTC()
		next.ApprovedBy, next.ApprovedAt = &by, &at
	}
	saved, err := store.PutQuote(ctx, next, p.IfMatch)
	if err != nil {
		return nil, companyFail(ctx, "put-company-quote", err, reasonCompanyDuplicate, "company_uid", uid)
	}
	slog.InfoContext(ctx, "formationService.put-company-quote", "company_uid", uid, "status", status)
	return &svc.FormationCompanyQuoteResult{Quote: quoteToWire(uid, saved), Etag: etagOf(saved.Revision)}, nil
}

// GetCompanySettings reads a project's switch. No row reads as quotes enabled
// at revision 0.
func (s *Service) GetCompanySettings(
	ctx context.Context, p *svc.GetCompanySettingsPayload,
) (*svc.FormationCompanySettingsResult, error) {
	store, err := s.companyStore(ctx, "get-company-settings")
	if err != nil {
		return nil, err
	}
	row, err := store.GetSettings(ctx, p.ProjectUID)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return nil, companyFail(ctx, "get-company-settings", err, reasonCompanyDuplicate,
			"project_uid", p.ProjectUID)
	}
	if err != nil {
		row = nil
	}
	w := settingsToWire(p.ProjectUID, row)
	return &svc.FormationCompanySettingsResult{Settings: w, Etag: etagOf(w.Revision)}, nil
}

// PutCompanySettings switches the quote workflow on or off for a project.
func (s *Service) PutCompanySettings(
	ctx context.Context, p *svc.PutCompanySettingsPayload,
) (*svc.FormationCompanySettingsResult, error) {
	store, err := s.companyStore(ctx, "put-company-settings")
	if err != nil {
		return nil, err
	}
	saved, err := store.PutSettings(ctx,
		&model.FormationCompanySettings{ProjectUID: p.ProjectUID, QuotesEnabled: p.QuotesEnabled}, p.IfMatch)
	if err != nil {
		return nil, companyFail(ctx, "put-company-settings", err, reasonCompanyDuplicate,
			"project_uid", p.ProjectUID)
	}
	slog.InfoContext(ctx, "formationService.put-company-settings",
		"project_uid", p.ProjectUID, "quotes_enabled", saved.QuotesEnabled)
	w := settingsToWire(p.ProjectUID, saved)
	return &svc.FormationCompanySettingsResult{Settings: w, Etag: etagOf(w.Revision)}, nil
}
