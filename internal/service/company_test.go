// Copyright The Linux Foundation and each contributor to LFX.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	httpclient "github.com/linuxfoundation/lfx-v2-formation-service/gen/http/lfx_v2_formation_service/client"
	svc "github.com/linuxfoundation/lfx-v2-formation-service/gen/lfx_v2_formation_service"
	"github.com/linuxfoundation/lfx-v2-formation-service/internal/domain"
	"github.com/linuxfoundation/lfx-v2-formation-service/internal/domain/model"
	"github.com/linuxfoundation/lfx-v2-formation-service/internal/domain/port"
	"github.com/linuxfoundation/lfx-v2-formation-service/internal/infrastructure/mock"
)

// stageProjects answers GetRef with a fixed stage per project; everything else
// is the unused remainder of the port.
type stageProjects struct {
	stubProjects
	stages map[string]string
}

func (s stageProjects) GetRef(_ context.Context, uid string) (port.ProjectRef, error) {
	stage, ok := s.stages[uid]
	if !ok {
		return port.ProjectRef{}, domain.ErrNotFound
	}
	return port.ProjectRef{UID: uid, SubStage: stage}, nil
}

const (
	formingProject  = "proj-forming"
	activeProject   = "proj-active"
	disengagedProj  = "proj-disengaged"
	companyV        = "1"
	staffPrincipal  = "staff"
	otherPrincipal  = "bob"
	ownerPrincipal  = "alice"
	existingAccount = "001"
)

func newCompanyService(t *testing.T) *Service {
	t.Helper()
	return NewService(
		WithCompanies(mock.NewCompanyRepository()),
		WithProjects(stageProjects{stages: map[string]string{
			formingProject: model.StageFormationExploratory,
			activeProject:  model.StageActive,
			disengagedProj: model.StageFormationDisengaged,
		}}),
	)
}

func companyError(t *testing.T, err error) *svc.CompanyError {
	t.Helper()
	require.Error(t, err)
	var ce *svc.CompanyError
	require.True(t, errors.As(err, &ce), "error is %T, want *svc.CompanyError: %v", err, err)
	return ce
}

func requireReason(t *testing.T, err error, code, reason string) {
	t.Helper()
	ce := companyError(t, err)
	require.Equal(t, code, ce.Code)
	require.Equal(t, reason, ce.Reason)
}

func addCompany(t *testing.T, s *Service, name string) *svc.FormationCompany {
	t.Helper()
	res, err := s.CreateCompany(asPrincipal(staffPrincipal), &svc.CreateCompanyPayload{
		Version: companyV, ProjectUID: formingProject, OrgName: name, Origin: ptr("added"),
	})
	require.NoError(t, err)
	return res.Company
}

func request(t *testing.T, s *Service, who, name string, account *string) *svc.FormationCompanyRequest {
	t.Helper()
	res, err := s.CreateCompanyRequest(asPrincipal(who), &svc.CreateCompanyRequestPayload{
		Version: companyV, ProjectUID: formingProject, OrgName: name, AccountID: account,
	})
	require.NoError(t, err)
	return res.Request
}

func TestCompanyAddedWithNoContactThenEditedAndDeleted(t *testing.T) {
	s, ctx := newCompanyService(t), asPrincipal(staffPrincipal)
	c := addCompany(t, s, "  Acme  ")
	require.Equal(t, "Acme", c.OrgName, "the name is trimmed")
	require.Equal(t, "added", c.Origin)
	require.Nil(t, c.MainContactEmail)
	require.Equal(t, staffPrincipal, c.CreatedBy)

	res, err := s.UpdateCompany(ctx, &svc.UpdateCompanyPayload{
		Version: companyV, ProjectUID: formingProject, UID: c.UID, IfMatch: c.Revision, OrgName: "Acme",
		Tier: ptr("gold"), MainContactName: ptr("Pat"), MainContactEmail: ptr("pat@acme.example"), Notes: ptr(" "),
	})
	require.NoError(t, err)
	require.Equal(t, int64(2), res.Company.Revision)
	require.Equal(t, "2", *res.Etag)
	require.Equal(t, "pat@acme.example", *res.Company.MainContactEmail)
	require.Nil(t, res.Company.Notes, "a blank note is stored as absent")

	require.NoError(t, s.DeleteCompany(ctx, &svc.DeleteCompanyPayload{
		Version: companyV, ProjectUID: formingProject, UID: c.UID, IfMatch: 2,
	}))
	_, err = s.GetCompany(ctx, &svc.GetCompanyPayload{Version: companyV, ProjectUID: formingProject, UID: c.UID})
	requireReason(t, err, "404", "not_found")
}

func TestCompanyValidationAndDuplicates(t *testing.T) {
	s, ctx := newCompanyService(t), asPrincipal(staffPrincipal)
	create := func(p svc.CreateCompanyPayload) error {
		p.Version, p.ProjectUID = companyV, formingProject
		_, err := s.CreateCompany(ctx, &p)
		return err
	}

	requireReason(t, create(svc.CreateCompanyPayload{OrgName: "   "}), "400", "org_name_required")
	for _, bad := range []string{"not an email", "a..b@example.com", "a@.", "a@b", "Pat <pat@acme.example>", "pat@acme..example"} {
		requireReason(t, create(svc.CreateCompanyPayload{OrgName: "X", MainContactEmail: ptr(bad)}), "400", "contact_email_invalid")
	}
	requireReason(t, create(svc.CreateCompanyPayload{OrgName: "X", Notes: ptr(string(make([]rune, 5001)))}), "400", "field_too_long")
	requireReason(t, create(svc.CreateCompanyPayload{OrgName: "X", Origin: ptr("requested")}), "400", "origin_invalid")

	require.NoError(t, create(svc.CreateCompanyPayload{OrgName: "Acme", AccountID: ptr(existingAccount)}))
	requireReason(t, create(svc.CreateCompanyPayload{OrgName: " ACME "}), "409", "company_duplicate")
	requireReason(t, create(svc.CreateCompanyPayload{OrgName: "Other", AccountID: ptr(existingAccount)}), "409", "company_duplicate")
}

func TestCompanyAnnotatedOriginIsKeptAndCannotBeDeleted(t *testing.T) {
	s, ctx := newCompanyService(t), asPrincipal(staffPrincipal)
	res, err := s.CreateCompany(ctx, &svc.CreateCompanyPayload{
		Version: companyV, ProjectUID: formingProject, OrgName: "Found", Origin: ptr("annotated"), Tier: ptr("silver"),
	})
	require.NoError(t, err)
	require.Equal(t, "annotated", res.Company.Origin)

	err = s.DeleteCompany(ctx, &svc.DeleteCompanyPayload{
		Version: companyV, ProjectUID: formingProject, UID: res.Company.UID, IfMatch: 1,
	})
	requireReason(t, err, "409", "company_not_hand_added")
	_, err = s.GetCompany(ctx, &svc.GetCompanyPayload{Version: companyV, ProjectUID: formingProject, UID: res.Company.UID})
	require.NoError(t, err, "the annotated row survives")
}

func TestCompanyRevisionConflictIs412AndBadUIDIs400(t *testing.T) {
	s, ctx := newCompanyService(t), asPrincipal(staffPrincipal)
	c := addCompany(t, s, "Acme")

	_, err := s.UpdateCompany(ctx, &svc.UpdateCompanyPayload{
		Version: companyV, ProjectUID: formingProject, UID: c.UID, IfMatch: 9, OrgName: "Acme",
	})
	requireReason(t, err, "412", "version_mismatch")
	err = s.DeleteCompany(ctx, &svc.DeleteCompanyPayload{
		Version: companyV, ProjectUID: formingProject, UID: c.UID, IfMatch: 9,
	})
	requireReason(t, err, "412", "version_mismatch")
	_, err = s.GetCompany(ctx, &svc.GetCompanyPayload{Version: companyV, ProjectUID: formingProject, UID: "nope"})
	requireReason(t, err, "400", "company_uid_invalid")
	// Another project's path never reaches the row.
	_, err = s.GetCompany(ctx, &svc.GetCompanyPayload{Version: companyV, ProjectUID: "other", UID: c.UID})
	requireReason(t, err, "404", "not_found")
}

func TestRequestRecordsTheCallerNotTheWire(t *testing.T) {
	s := newCompanyService(t)
	r := request(t, s, ownerPrincipal, "Acme", nil)
	require.Equal(t, ownerPrincipal, r.RequestedBy)
	require.Equal(t, "pending", r.Status)
	require.Nil(t, r.DecidedBy)
}

func TestRequestNeedsAnAuthenticatedCaller(t *testing.T) {
	s := newCompanyService(t)
	for name, ctx := range map[string]context.Context{
		"no principal": context.Background(),
		"anonymous":    asPrincipal("anonymous"),
		"blank":        asPrincipal("  "),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := s.CreateCompanyRequest(ctx, &svc.CreateCompanyRequestPayload{
				Version: companyV, ProjectUID: formingProject, OrgName: "Acme",
			})
			requireReason(t, err, "403", "principal_required")
			_, err = s.ListMyCompanyRequests(ctx, &svc.ListMyCompanyRequestsPayload{Version: companyV, ProjectUID: formingProject})
			requireReason(t, err, "403", "principal_required")
			_, err = s.WithdrawCompanyRequest(ctx, &svc.WithdrawCompanyRequestPayload{
				Version: companyV, ProjectUID: formingProject, UID: "11111111-1111-1111-1111-111111111111", IfMatch: 1,
			})
			requireReason(t, err, "403", "principal_required")
		})
	}
}

func TestRequestRequiresAProjectInAFormationStage(t *testing.T) {
	s, ctx := newCompanyService(t), asPrincipal(ownerPrincipal)
	for _, uid := range []string{activeProject, disengagedProj} {
		_, err := s.CreateCompanyRequest(ctx, &svc.CreateCompanyRequestPayload{
			Version: companyV, ProjectUID: uid, OrgName: "Acme",
		})
		requireReason(t, err, "409", "project_not_in_formation")
	}
	_, err := s.CreateCompanyRequest(ctx, &svc.CreateCompanyRequestPayload{
		Version: companyV, ProjectUID: "no-such-project", OrgName: "Acme",
	})
	requireReason(t, err, "404", "not_found")
}

func TestRequestStageLookupFailureIsAPlainFault(t *testing.T) {
	s := NewService(WithCompanies(mock.NewCompanyRepository()), WithProjects(stubProjects{}))
	// stubProjects answers not-found, which is a 404; an outage must not be.
	_, err := s.CreateCompanyRequest(asPrincipal(ownerPrincipal), &svc.CreateCompanyRequestPayload{
		Version: companyV, ProjectUID: formingProject, OrgName: "Acme",
	})
	requireReason(t, err, "404", "not_found")

	s = NewService(WithCompanies(mock.NewCompanyRepository()))
	_, err = s.CreateCompanyRequest(asPrincipal(ownerPrincipal), &svc.CreateCompanyRequestPayload{
		Version: companyV, ProjectUID: formingProject, OrgName: "Acme",
	})
	require.Error(t, err)
	var ce *svc.CompanyError
	require.False(t, errors.As(err, &ce), "an unwired reader is a deployment fault, not a refusal")
}

func TestOnePendingRequestPerCompanyThenReRequestAfterWithdrawAndDecline(t *testing.T) {
	s := newCompanyService(t)
	first := request(t, s, ownerPrincipal, "Acme", ptr(existingAccount))

	_, err := s.CreateCompanyRequest(asPrincipal(otherPrincipal), &svc.CreateCompanyRequestPayload{
		Version: companyV, ProjectUID: formingProject, OrgName: "Acme Inc", AccountID: ptr(existingAccount),
	})
	requireReason(t, err, "409", "request_duplicate")

	_, err = s.WithdrawCompanyRequest(asPrincipal(ownerPrincipal), &svc.WithdrawCompanyRequestPayload{
		Version: companyV, ProjectUID: formingProject, UID: first.UID, IfMatch: first.Revision,
	})
	require.NoError(t, err)

	second := request(t, s, ownerPrincipal, "Acme", ptr(existingAccount))
	_, err = s.DeclineCompanyRequest(asPrincipal(staffPrincipal), &svc.DeclineCompanyRequestPayload{
		Version: companyV, ProjectUID: formingProject, UID: second.UID, IfMatch: second.Revision,
	})
	require.NoError(t, err)
	request(t, s, ownerPrincipal, "Acme", ptr(existingAccount))
}

func TestRequesterSeesOnlyTheirOwnRequestsAndCannotWithdrawAnothers(t *testing.T) {
	s := newCompanyService(t)
	mine := request(t, s, ownerPrincipal, "Acme", nil)
	theirs := request(t, s, otherPrincipal, "Beta", nil)

	list, err := s.ListMyCompanyRequests(asPrincipal(ownerPrincipal), &svc.ListMyCompanyRequestsPayload{
		Version: companyV, ProjectUID: formingProject,
	})
	require.NoError(t, err)
	require.Len(t, list.Requests, 1)
	require.Equal(t, mine.UID, list.Requests[0].UID)

	_, err = s.WithdrawCompanyRequest(asPrincipal(ownerPrincipal), &svc.WithdrawCompanyRequestPayload{
		Version: companyV, ProjectUID: formingProject, UID: theirs.UID, IfMatch: theirs.Revision,
	})
	requireReason(t, err, "403", "not_request_owner")

	// The team list is the only wide read.
	all, err := s.ListCompanyRequests(asPrincipal(staffPrincipal), &svc.ListCompanyRequestsPayload{
		Version: companyV, ProjectUID: formingProject,
	})
	require.NoError(t, err)
	require.Len(t, all.Requests, 2)
}

func TestRequesterViewHidesWhoDecidedButTeamViewShowsIt(t *testing.T) {
	s := newCompanyService(t)
	r := request(t, s, ownerPrincipal, "Acme", nil)
	_, err := s.DeclineCompanyRequest(asPrincipal(staffPrincipal), &svc.DeclineCompanyRequestPayload{
		Version: companyV, ProjectUID: formingProject, UID: r.UID, IfMatch: r.Revision,
	})
	require.NoError(t, err)

	mine, err := s.ListMyCompanyRequests(asPrincipal(ownerPrincipal), &svc.ListMyCompanyRequestsPayload{
		Version: companyV, ProjectUID: formingProject,
	})
	require.NoError(t, err)
	require.Equal(t, "declined", mine.Requests[0].Status)
	require.NotNil(t, mine.Requests[0].DecidedAt)
	require.Nil(t, mine.Requests[0].DecidedBy, "a member company is not told which staff member decided")

	team, err := s.ListCompanyRequests(asPrincipal(staffPrincipal), &svc.ListCompanyRequestsPayload{
		Version: companyV, ProjectUID: formingProject,
	})
	require.NoError(t, err)
	require.Equal(t, staffPrincipal, *team.Requests[0].DecidedBy)
}

func TestAcceptCreatesARequestedCompanyAndRecordsWhoAndWhen(t *testing.T) {
	s := newCompanyService(t)
	r := request(t, s, ownerPrincipal, "Acme", nil)
	res, err := s.AcceptCompanyRequest(asPrincipal(staffPrincipal), &svc.AcceptCompanyRequestPayload{
		Version: companyV, ProjectUID: formingProject, UID: r.UID, IfMatch: r.Revision,
	})
	require.NoError(t, err)
	require.Equal(t, "accepted", res.Request.Status)
	require.Equal(t, staffPrincipal, *res.Request.DecidedBy)
	require.NotNil(t, res.Request.DecidedAt)
	require.NotNil(t, res.Request.CompanyUID)

	got, err := s.GetCompany(asPrincipal(staffPrincipal), &svc.GetCompanyPayload{
		Version: companyV, ProjectUID: formingProject, UID: *res.Request.CompanyUID,
	})
	require.NoError(t, err)
	require.Equal(t, "requested", got.Company.Origin)
}

func TestAcceptLinksAnExistingCompanyWithoutADuplicate(t *testing.T) {
	s := newCompanyService(t)
	existing := addCompany(t, s, "Acme")
	r := request(t, s, ownerPrincipal, " acme ", nil)

	res, err := s.AcceptCompanyRequest(asPrincipal(staffPrincipal), &svc.AcceptCompanyRequestPayload{
		Version: companyV, ProjectUID: formingProject, UID: r.UID, IfMatch: r.Revision,
	})
	require.NoError(t, err)
	require.Equal(t, existing.UID, *res.Request.CompanyUID)

	list, err := s.ListCompanies(asPrincipal(staffPrincipal), &svc.ListCompaniesPayload{Version: companyV, ProjectUID: formingProject})
	require.NoError(t, err)
	require.Len(t, list.Companies, 1)
	require.Equal(t, "added", list.Companies[0].Origin, "the existing row keeps its origin")
}

func TestDecidedRequestCannotBeDecidedAgain(t *testing.T) {
	s, staff := newCompanyService(t), asPrincipal(staffPrincipal)
	r := request(t, s, ownerPrincipal, "Acme", nil)
	_, err := s.AcceptCompanyRequest(staff, &svc.AcceptCompanyRequestPayload{
		Version: companyV, ProjectUID: formingProject, UID: r.UID, IfMatch: r.Revision,
	})
	require.NoError(t, err)

	_, err = s.DeclineCompanyRequest(staff, &svc.DeclineCompanyRequestPayload{
		Version: companyV, ProjectUID: formingProject, UID: r.UID, IfMatch: r.Revision + 1,
	})
	requireReason(t, err, "409", "request_not_pending")
	_, err = s.WithdrawCompanyRequest(asPrincipal(ownerPrincipal), &svc.WithdrawCompanyRequestPayload{
		Version: companyV, ProjectUID: formingProject, UID: r.UID, IfMatch: r.Revision + 1,
	})
	requireReason(t, err, "409", "request_not_pending")

	fresh := request(t, s, ownerPrincipal, "Beta", nil)
	_, err = s.AcceptCompanyRequest(staff, &svc.AcceptCompanyRequestPayload{
		Version: companyV, ProjectUID: formingProject, UID: fresh.UID, IfMatch: 7,
	})
	requireReason(t, err, "412", "version_mismatch")
	_, err = s.AcceptCompanyRequest(staff, &svc.AcceptCompanyRequestPayload{
		Version: companyV, ProjectUID: formingProject, UID: "bad", IfMatch: 1,
	})
	requireReason(t, err, "400", "request_uid_invalid")
}

func TestQuoteDefaultsLazyCreateAndApprovalStamp(t *testing.T) {
	s, ctx := newCompanyService(t), asPrincipal(staffPrincipal)
	c := addCompany(t, s, "Acme")
	get := func() *svc.FormationCompanyQuoteResult {
		res, err := s.GetCompanyQuote(ctx, &svc.GetCompanyQuotePayload{Version: companyV, ProjectUID: formingProject, UID: c.UID})
		require.NoError(t, err)
		return res
	}
	d := get()
	require.Equal(t, "not_requested", d.Quote.Status)
	require.Equal(t, int64(0), d.Quote.Revision)
	require.Equal(t, "0", *d.Etag)

	put := func(status string, rev int64) (*svc.FormationCompanyQuoteResult, error) {
		return s.PutCompanyQuote(ctx, &svc.PutCompanyQuotePayload{
			Version: companyV, ProjectUID: formingProject, UID: c.UID, IfMatch: rev, Status: status, QuoteText: ptr("We are thrilled."),
		})
	}
	r1, err := put("requested", 0)
	require.NoError(t, err)
	require.Nil(t, r1.Quote.ApprovedBy)

	r2, err := put("approved", 1)
	require.NoError(t, err)
	require.Equal(t, staffPrincipal, *r2.Quote.ApprovedBy)
	require.NotNil(t, r2.Quote.ApprovedAt)

	// Any status to any status, and leaving approved clears the stamp.
	r3, err := put("in_review", 2)
	require.NoError(t, err)
	require.Nil(t, r3.Quote.ApprovedBy)
	require.Nil(t, r3.Quote.ApprovedAt)
	require.Equal(t, "We are thrilled.", *get().Quote.QuoteText)

	_, err = put("approved", 1)
	requireReason(t, err, "412", "version_mismatch")
	_, err = put("bogus", 3)
	requireReason(t, err, "400", "quote_status_invalid")

	_, err = s.PutCompanyQuote(ctx, &svc.PutCompanyQuotePayload{
		Version: companyV, ProjectUID: formingProject, UID: "11111111-1111-1111-1111-111111111111", IfMatch: 0, Status: "requested",
	})
	requireReason(t, err, "404", "not_found")
}

func TestSettingsDefaultsToQuotesEnabledAndSwitchesOff(t *testing.T) {
	s, ctx := newCompanyService(t), asPrincipal(staffPrincipal)
	d, err := s.GetCompanySettings(ctx, &svc.GetCompanySettingsPayload{Version: companyV, ProjectUID: formingProject})
	require.NoError(t, err)
	require.True(t, d.Settings.QuotesEnabled)
	require.Equal(t, int64(0), d.Settings.Revision)

	off, err := s.PutCompanySettings(ctx, &svc.PutCompanySettingsPayload{
		Version: companyV, ProjectUID: formingProject, IfMatch: 0, QuotesEnabled: false,
	})
	require.NoError(t, err)
	require.False(t, off.Settings.QuotesEnabled)
	require.Equal(t, "1", *off.Etag)

	got, err := s.GetCompanySettings(ctx, &svc.GetCompanySettingsPayload{Version: companyV, ProjectUID: formingProject})
	require.NoError(t, err)
	require.False(t, got.Settings.QuotesEnabled)

	_, err = s.PutCompanySettings(ctx, &svc.PutCompanySettingsPayload{
		Version: companyV, ProjectUID: formingProject, IfMatch: 0, QuotesEnabled: true,
	})
	requireReason(t, err, "412", "version_mismatch")
	on, err := s.PutCompanySettings(ctx, &svc.PutCompanySettingsPayload{
		Version: companyV, ProjectUID: formingProject, IfMatch: 1, QuotesEnabled: true,
	})
	require.NoError(t, err)
	require.True(t, on.Settings.QuotesEnabled)
}

func TestUnwiredCompanyStoreIsAFaultNotARefusal(t *testing.T) {
	s := NewService()
	_, err := s.ListCompanies(asPrincipal(staffPrincipal), &svc.ListCompaniesPayload{Version: companyV, ProjectUID: formingProject})
	require.ErrorIs(t, err, errCompaniesUnavailable)
}

func TestMapFormationCompanyErrorStatuses(t *testing.T) {
	for _, tc := range []struct {
		err        error
		name, code string
	}{
		{domain.ErrInvalidRequest, "BadRequest", "400"},
		{domain.ErrForbidden, "Forbidden", "403"},
		{domain.ErrNotFound, "NotFound", "404"},
		{domain.ErrConflict, "Conflict", "409"},
		{domain.ErrAlreadyExists, "Conflict", "409"},
		{domain.ErrVersionMismatch, "VersionMismatch", "412"},
	} {
		got := mapFormationCompanyError(domain.NewReasonError(tc.err, "r"))
		ce := companyError(t, got)
		require.Equal(t, tc.name, ce.Name)
		require.Equal(t, tc.code, ce.Code)
	}
	plain := errors.New("boom")
	require.Equal(t, plain, mapFormationCompanyError(plain), "an unrecognised error stays a 500")
}

// Every reason the service can return must be one the design declares, or the
// generated encoder refuses to send it.
func TestEveryCompanyReasonIsDeclaredInTheDesign(t *testing.T) {
	name, code, message := "conflict", "409", "m"
	for reason := range companyReasonMessages {
		r := reason
		require.NoError(t, httpclient.ValidateCreateCompanyRequestConflictResponseBody(
			&httpclient.CreateCompanyRequestConflictResponseBody{
				Name: &name, Code: &code, Message: &message, Reason: &r,
			}), reason)
	}
}
