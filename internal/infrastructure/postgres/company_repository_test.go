// Copyright The Linux Foundation and each contributor to LFX.
// SPDX-License-Identifier: MIT

package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/linuxfoundation/lfx-v2-formation-service/internal/domain"
	"github.com/linuxfoundation/lfx-v2-formation-service/internal/domain/model"
	"github.com/linuxfoundation/lfx-v2-formation-service/internal/domain/port"
)

// Postgres-backed, so these skip without FORMATION_TEST_DATABASE_URL — see
// testPool in schema_test.go.

const companyProject = "p-1"

func sp(s string) *string { return &s }

func newCompany(project, name string, account *string) *model.FormationCompany {
	return &model.FormationCompany{
		ProjectUID: project, OrgName: name, AccountID: account,
		Origin: model.CompanyOriginAdded, CreatedBy: "staff",
	}
}

func newRequest(project, name string, account *string, by string) *model.FormationCompanyRequest {
	return &model.FormationCompanyRequest{
		ProjectUID: project, OrgName: name, AccountID: account, RequestedBy: by,
	}
}

func mustCompany(t *testing.T, r *CompanyRepo, c *model.FormationCompany) *model.FormationCompany {
	t.Helper()
	out, err := r.CreateCompany(context.Background(), c)
	if err != nil {
		t.Fatalf("create company: %v", err)
	}
	return out
}

func TestCompanyAddedWithNoContactThenAnnotatedAndDeleted(t *testing.T) {
	r, ctx := NewCompanyRepo(testDB(t)), context.Background()
	c := mustCompany(t, r, newCompany(companyProject, "Acme", nil))
	if c.Revision != 1 || c.MainContactEmail != nil || c.Tier != nil {
		t.Fatalf("a hand-added company starts bare at revision 1, got %+v", c)
	}

	u, err := r.UpdateCompany(ctx, companyProject, c.UID, 1, port.CompanyUpdate{
		OrgName: "Acme", Tier: sp("gold"), MainContactName: sp("Pat"),
		MainContactEmail: sp("pat@acme.example"), Notes: sp("n"),
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if u.Revision != 2 || *u.Tier != "gold" || *u.MainContactEmail != "pat@acme.example" {
		t.Fatalf("update not applied: %+v", u)
	}

	if err := r.DeleteCompany(ctx, companyProject, c.UID, 2); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := r.GetCompany(ctx, companyProject, c.UID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("deleted company must be gone, got %v", err)
	}
}

func TestCompanyUniqueByAccountIDAndByNormalisedName(t *testing.T) {
	r, ctx := NewCompanyRepo(testDB(t)), context.Background()
	mustCompany(t, r, newCompany(companyProject, "Acme", sp("001")))

	// Same account id, different name.
	if _, err := r.CreateCompany(ctx, newCompany(companyProject, "Other", sp("001"))); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatalf("duplicate account id: got %v, want ErrAlreadyExists", err)
	}
	// Same name differing only by case and surrounding whitespace.
	if _, err := r.CreateCompany(ctx, newCompany(companyProject, "  ACME ", nil)); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatalf("duplicate normalised name: got %v, want ErrAlreadyExists", err)
	}
	// The same name on another project is a different company.
	if _, err := r.CreateCompany(ctx, newCompany("p-2", "Acme", sp("001"))); err != nil {
		t.Fatalf("another project may hold the same company: %v", err)
	}
	// Two companies with no account id and different names coexist.
	if _, err := r.CreateCompany(ctx, newCompany(companyProject, "Beta", nil)); err != nil {
		t.Fatalf("distinct names must coexist: %v", err)
	}
	// Renaming onto an existing name is refused.
	b := mustCompany(t, r, newCompany(companyProject, "Gamma", nil))
	_, err := r.UpdateCompany(ctx, companyProject, b.UID, 1, port.CompanyUpdate{OrgName: "acme"})
	if !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatalf("rename onto existing name: got %v, want ErrAlreadyExists", err)
	}
}

func TestCompanyRevisionAndProjectScope(t *testing.T) {
	r, ctx := NewCompanyRepo(testDB(t)), context.Background()
	c := mustCompany(t, r, newCompany(companyProject, "Acme", nil))

	_, err := r.UpdateCompany(ctx, companyProject, c.UID, 9, port.CompanyUpdate{OrgName: "Acme"})
	if !errors.Is(err, domain.ErrVersionMismatch) {
		t.Fatalf("stale revision: got %v, want ErrVersionMismatch", err)
	}
	if err := r.DeleteCompany(ctx, companyProject, c.UID, 9); !errors.Is(err, domain.ErrVersionMismatch) {
		t.Fatalf("stale delete: got %v, want ErrVersionMismatch", err)
	}
	// A row is unreachable through another project's path.
	if _, err := r.GetCompany(ctx, "p-2", c.UID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("wrong project: got %v, want ErrNotFound", err)
	}
	_, err = r.UpdateCompany(ctx, "p-2", c.UID, 1, port.CompanyUpdate{OrgName: "Acme"})
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("update through wrong project: got %v, want ErrNotFound", err)
	}
}

func TestCompanyDeleteBlockedForNonAddedOrigins(t *testing.T) {
	r, ctx := NewCompanyRepo(testDB(t)), context.Background()
	for _, origin := range []model.CompanyOrigin{model.CompanyOriginAnnotated, model.CompanyOriginRequested} {
		c := newCompany(companyProject, string(origin), nil)
		c.Origin = origin
		c = mustCompany(t, r, c)
		if err := r.DeleteCompany(ctx, companyProject, c.UID, 1); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("%s delete: got %v, want ErrConflict", origin, err)
		}
		if _, err := r.GetCompany(ctx, companyProject, c.UID); err != nil {
			t.Fatalf("%s row must survive: %v", origin, err)
		}
	}
}

func TestRequestOnePendingPerCompanyThenReRequestAfterDecline(t *testing.T) {
	r, ctx := NewCompanyRepo(testDB(t)), context.Background()
	first, err := r.CreateRequest(ctx, newRequest(companyProject, "Acme", sp("001"), "alice"))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if first.Status != model.CompanyRequestPending || first.Revision != 1 {
		t.Fatalf("new request must be pending at revision 1, got %+v", first)
	}

	// Same account id, another requester and another spelling: still one company.
	if _, err := r.CreateRequest(ctx, newRequest(companyProject, "Acme Inc", sp("001"), "bob")); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatalf("second pending by account id: got %v", err)
	}
	// One names the company by account id only, the other by name only: the same
	// company, so still one pending request.
	if _, err := r.CreateRequest(ctx, newRequest(companyProject, "Gamma", nil, "alice")); err != nil {
		t.Fatalf("gamma: %v", err)
	}
	if _, err := r.CreateRequest(ctx, newRequest(companyProject, " GAMMA ", sp("777"), "bob")); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatalf("pending by name then by name plus account id: got %v", err)
	}
	// By name when there is no account id, normalised.
	if _, err := r.CreateRequest(ctx, newRequest(companyProject, "Beta", nil, "alice")); err != nil {
		t.Fatalf("beta: %v", err)
	}
	if _, err := r.CreateRequest(ctx, newRequest(companyProject, " beta ", nil, "bob")); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatalf("second pending by name: got %v", err)
	}

	if _, err := r.DecideRequest(ctx, companyProject, first.UID, 1, model.CompanyRequestDeclined, "staff"); err != nil {
		t.Fatalf("decline: %v", err)
	}
	if _, err := r.CreateRequest(ctx, newRequest(companyProject, "Acme", sp("001"), "alice")); err != nil {
		t.Fatalf("a declined company may ask again: %v", err)
	}
}

func TestRequestDecisionRecordsWhoAndWhenAndWithdrawThenReRequest(t *testing.T) {
	r, ctx := NewCompanyRepo(testDB(t)), context.Background()
	req, _ := r.CreateRequest(ctx, newRequest(companyProject, "Acme", nil, "alice"))

	got, err := r.DecideRequest(ctx, companyProject, req.UID, 1, model.CompanyRequestDeclined, "staff")
	if err != nil {
		t.Fatalf("decline: %v", err)
	}
	if got.Status != model.CompanyRequestDeclined || got.DecidedBy == nil || *got.DecidedBy != "staff" ||
		got.DecidedAt == nil || got.Revision != 2 {
		t.Fatalf("decline must record who and when: %+v", got)
	}
	// Already decided: a conflict, not a version mismatch.
	if _, err := r.DecideRequest(ctx, companyProject, req.UID, 2, model.CompanyRequestWithdrawn, "alice"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("decide twice: got %v, want ErrConflict", err)
	}

	again, _ := r.CreateRequest(ctx, newRequest(companyProject, "Acme", nil, "alice"))
	if _, err := r.DecideRequest(ctx, companyProject, again.UID, 7, model.CompanyRequestWithdrawn, "alice"); !errors.Is(err, domain.ErrVersionMismatch) {
		t.Fatalf("stale revision: got %v, want ErrVersionMismatch", err)
	}
	if _, err := r.DecideRequest(ctx, companyProject, again.UID, 1, model.CompanyRequestWithdrawn, "alice"); err != nil {
		t.Fatalf("withdraw: %v", err)
	}
	if _, err := r.CreateRequest(ctx, newRequest(companyProject, "Acme", nil, "alice")); err != nil {
		t.Fatalf("re-request after withdraw: %v", err)
	}
}

func TestAcceptCreatesARequestedCompanyWhenNoneMatches(t *testing.T) {
	r, ctx := NewCompanyRepo(testDB(t)), context.Background()
	req, _ := r.CreateRequest(ctx, newRequest(companyProject, "Acme", sp("001"), "alice"))

	got, co, err := r.AcceptRequest(ctx, companyProject, req.UID, 1, "staff")
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	if got.Status != model.CompanyRequestAccepted || got.CompanyUID == nil || *got.CompanyUID != co.UID {
		t.Fatalf("request must link the company: %+v", got)
	}
	if co.Origin != model.CompanyOriginRequested || co.OrgName != "Acme" || co.CreatedBy != "staff" {
		t.Fatalf("new company: %+v", co)
	}
}

func TestAcceptLinksAnExistingCompanyAndKeepsItsOrigin(t *testing.T) {
	r, ctx := NewCompanyRepo(testDB(t)), context.Background()
	for name, existing := range map[string]*model.FormationCompany{
		"by account id": {ProjectUID: companyProject, OrgName: "Acme Corp", AccountID: sp("001"), Origin: model.CompanyOriginAnnotated, CreatedBy: "s"},
		"by name":       {ProjectUID: companyProject, OrgName: "  acme corp", Origin: model.CompanyOriginAdded, CreatedBy: "s"},
	} {
		t.Run(name, func(t *testing.T) {
			r = NewCompanyRepo(testDB(t))
			co := mustCompany(t, r, existing)
			asked := newRequest(companyProject, "Acme Corp", nil, "alice")
			if name == "by account id" {
				asked = newRequest(companyProject, "Totally different spelling", sp("001"), "alice")
			}
			req, _ := r.CreateRequest(ctx, asked)

			got, linked, err := r.AcceptRequest(ctx, companyProject, req.UID, 1, "staff")
			if err != nil {
				t.Fatalf("accept: %v", err)
			}
			if linked.UID != co.UID || linked.Origin != existing.Origin || *got.CompanyUID != co.UID {
				t.Fatalf("must link the existing company and keep its origin: %+v", linked)
			}
			all, _ := r.ListCompanies(ctx, companyProject)
			if len(all) != 1 {
				t.Fatalf("accept must not create a duplicate, got %d companies", len(all))
			}
		})
	}
}

func TestAcceptRefusals(t *testing.T) {
	r, ctx := NewCompanyRepo(testDB(t)), context.Background()
	req, _ := r.CreateRequest(ctx, newRequest(companyProject, "Acme", nil, "alice"))
	if _, _, err := r.AcceptRequest(ctx, companyProject, req.UID, 5, "staff"); !errors.Is(err, domain.ErrVersionMismatch) {
		t.Fatalf("stale: got %v", err)
	}
	if _, _, err := r.AcceptRequest(ctx, "p-2", req.UID, 1, "staff"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("wrong project: got %v", err)
	}
	if _, _, err := r.AcceptRequest(ctx, companyProject, uuid.New(), 1, "staff"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown: got %v", err)
	}
	if _, _, err := r.AcceptRequest(ctx, companyProject, req.UID, 1, "staff"); err != nil {
		t.Fatalf("accept: %v", err)
	}
	if _, _, err := r.AcceptRequest(ctx, companyProject, req.UID, 2, "staff"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("accept twice: got %v, want ErrConflict", err)
	}
}

func TestListRequestsScopedToRequester(t *testing.T) {
	r, ctx := NewCompanyRepo(testDB(t)), context.Background()
	_, _ = r.CreateRequest(ctx, newRequest(companyProject, "Acme", nil, "alice"))
	_, _ = r.CreateRequest(ctx, newRequest(companyProject, "Beta", nil, "bob"))
	_, _ = r.CreateRequest(ctx, newRequest("p-2", "Gamma", nil, "alice"))

	mine, err := r.ListRequestsBy(ctx, companyProject, "alice")
	if err != nil || len(mine) != 1 || mine[0].OrgName != "Acme" {
		t.Fatalf("alice sees only her own request on this project: %v %+v", err, mine)
	}
	all, _ := r.ListRequests(ctx, companyProject)
	if len(all) != 2 {
		t.Fatalf("team list: got %d, want 2", len(all))
	}
}

func TestQuoteLazyCreateRevisionAndCascade(t *testing.T) {
	r, ctx := NewCompanyRepo(testDB(t)), context.Background()
	c := mustCompany(t, r, newCompany(companyProject, "Acme", nil))

	if _, err := r.GetQuote(ctx, c.UID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("no row yet: got %v", err)
	}
	q, err := r.PutQuote(ctx, &model.FormationCompanyQuote{CompanyUID: c.UID, Status: model.QuoteRequested}, 0)
	if err != nil || q.Revision != 1 {
		t.Fatalf("create: %v %+v", err, q)
	}
	// Creating again at revision 0 is a conflict with the row that now exists.
	if _, err := r.PutQuote(ctx, &model.FormationCompanyQuote{CompanyUID: c.UID, Status: model.QuoteRequested}, 0); !errors.Is(err, domain.ErrVersionMismatch) {
		t.Fatalf("second create: got %v", err)
	}
	// Any status to any status.
	by := "staff"
	q, err = r.PutQuote(ctx, &model.FormationCompanyQuote{
		CompanyUID: c.UID, Status: model.QuoteNotRequested, ApprovedBy: &by,
	}, 1)
	if err != nil || q.Status != model.QuoteNotRequested || q.Revision != 2 {
		t.Fatalf("any-to-any: %v %+v", err, q)
	}
	if _, err := r.PutQuote(ctx, &model.FormationCompanyQuote{CompanyUID: c.UID, Status: model.QuoteApproved}, 1); !errors.Is(err, domain.ErrVersionMismatch) {
		t.Fatalf("stale: got %v", err)
	}
	// A quote for a company that does not exist.
	if _, err := r.PutQuote(ctx, &model.FormationCompanyQuote{CompanyUID: uuid.New(), Status: model.QuoteRequested}, 0); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("orphan quote: got %v, want ErrNotFound", err)
	}

	if err := r.DeleteCompany(ctx, companyProject, c.UID, 1); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := r.GetQuote(ctx, c.UID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("quote must cascade with its company, got %v", err)
	}
}

func TestSettingsLazyCreateAndRevision(t *testing.T) {
	r, ctx := NewCompanyRepo(testDB(t)), context.Background()
	if _, err := r.GetSettings(ctx, companyProject); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("no row yet: got %v", err)
	}
	s, err := r.PutSettings(ctx, &model.FormationCompanySettings{ProjectUID: companyProject, QuotesEnabled: false}, 0)
	if err != nil || s.Revision != 1 || s.QuotesEnabled {
		t.Fatalf("create: %v %+v", err, s)
	}
	if _, err := r.PutSettings(ctx, &model.FormationCompanySettings{ProjectUID: companyProject, QuotesEnabled: true}, 0); !errors.Is(err, domain.ErrVersionMismatch) {
		t.Fatalf("second create: got %v", err)
	}
	s, err = r.PutSettings(ctx, &model.FormationCompanySettings{ProjectUID: companyProject, QuotesEnabled: true}, 1)
	if err != nil || s.Revision != 2 || !s.QuotesEnabled {
		t.Fatalf("update: %v %+v", err, s)
	}
	if _, err := r.PutSettings(ctx, &model.FormationCompanySettings{ProjectUID: companyProject}, 1); !errors.Is(err, domain.ErrVersionMismatch) {
		t.Fatalf("stale: got %v", err)
	}
}
