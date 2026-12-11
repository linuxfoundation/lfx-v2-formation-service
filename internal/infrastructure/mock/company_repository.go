// Copyright The Linux Foundation and each contributor to LFX.
// SPDX-License-Identifier: MIT

package mock

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/linuxfoundation/lfx-v2-formation-service/internal/domain"
	"github.com/linuxfoundation/lfx-v2-formation-service/internal/domain/model"
	"github.com/linuxfoundation/lfx-v2-formation-service/internal/domain/port"
)

// CompanyRepository is an in-memory port.CompanyRepository double. It mirrors
// the Postgres repository's rules (uniqueness by account id and normalised
// name, one pending request per company, revision predicates) so use-case tests
// exercise the same refusals; the real indexes are covered by the Postgres
// tests.
type CompanyRepository struct {
	Recorder
	mu        sync.Mutex
	companies map[uuid.UUID]*model.FormationCompany
	requests  map[uuid.UUID]*model.FormationCompanyRequest
	quotes    map[uuid.UUID]*model.FormationCompanyQuote
	settings  map[string]*model.FormationCompanySettings
}

var _ port.CompanyRepository = (*CompanyRepository)(nil)

// NewCompanyRepository constructs an empty double.
func NewCompanyRepository() *CompanyRepository {
	return &CompanyRepository{
		companies: map[uuid.UUID]*model.FormationCompany{},
		requests:  map[uuid.UUID]*model.FormationCompanyRequest{},
		quotes:    map[uuid.UUID]*model.FormationCompanyQuote{},
		settings:  map[string]*model.FormationCompanySettings{},
	}
}

func norm(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func sameStr(a, b *string) bool { return a != nil && b != nil && *a == *b }

// matchCompany finds the project's company a name or account id points at,
// preferring the account id.
func (r *CompanyRepository) matchCompany(project string, account *string, name string, except uuid.UUID) *model.FormationCompany {
	var byName *model.FormationCompany
	for _, c := range r.companies {
		if c.ProjectUID != project || c.UID == except {
			continue
		}
		if sameStr(c.AccountID, account) {
			return c
		}
		if norm(c.OrgName) == norm(name) {
			byName = c
		}
	}
	return byName
}

func (r *CompanyRepository) hasPending(project string, account *string, name string) bool {
	for _, q := range r.requests {
		if q.ProjectUID != project || q.Status != model.CompanyRequestPending {
			continue
		}
		qKey, key := norm(q.OrgName), norm(name)
		if q.AccountID != nil {
			qKey = *q.AccountID
		}
		if account != nil {
			key = *account
		}
		if qKey == key {
			return true
		}
	}
	return false
}

// CreateCompany stores a company.
func (r *CompanyRepository) CreateCompany(_ context.Context, c *model.FormationCompany) (*model.FormationCompany, error) {
	r.record("companies.CreateCompany")
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.matchCompany(c.ProjectUID, c.AccountID, c.OrgName, uuid.Nil) != nil {
		return nil, domain.ErrAlreadyExists
	}
	clone := *c
	if clone.UID == uuid.Nil {
		clone.UID = uuid.New()
	}
	clone.Revision = 1
	now := time.Now().UTC()
	clone.CreatedAt, clone.UpdatedAt = now, now
	r.companies[clone.UID] = &clone
	out := clone
	return &out, nil
}

// GetCompany returns a project's company.
func (r *CompanyRepository) GetCompany(_ context.Context, project string, uid uuid.UUID) (*model.FormationCompany, error) {
	r.record("companies.GetCompany")
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.companies[uid]
	if !ok || c.ProjectUID != project {
		return nil, domain.ErrNotFound
	}
	out := *c
	return &out, nil
}

// ListCompanies lists a project's companies by name.
func (r *CompanyRepository) ListCompanies(_ context.Context, project string) ([]*model.FormationCompany, error) {
	r.record("companies.ListCompanies")
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []*model.FormationCompany{}
	for _, c := range r.companies {
		if c.ProjectUID == project {
			cp := *c
			out = append(out, &cp)
		}
	}
	sort.Slice(out, func(i, j int) bool { return norm(out[i].OrgName) < norm(out[j].OrgName) })
	return out, nil
}

// UpdateCompany replaces editable fields.
func (r *CompanyRepository) UpdateCompany(
	_ context.Context, project string, uid uuid.UUID, revision int64, u port.CompanyUpdate,
) (*model.FormationCompany, error) {
	r.record("companies.UpdateCompany")
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.companies[uid]
	if !ok || c.ProjectUID != project {
		return nil, domain.ErrNotFound
	}
	if c.Revision != revision {
		return nil, domain.ErrVersionMismatch
	}
	if r.matchCompany(project, u.AccountID, u.OrgName, uid) != nil {
		return nil, domain.ErrAlreadyExists
	}
	c.AccountID, c.OrgID, c.OrgName = u.AccountID, u.OrgID, u.OrgName
	c.Tier, c.MainContactName, c.MainContactEmail, c.Notes = u.Tier, u.MainContactName, u.MainContactEmail, u.Notes
	c.Revision++
	c.UpdatedAt = time.Now().UTC()
	out := *c
	return &out, nil
}

// DeleteCompany removes a hand-added company and its quote.
func (r *CompanyRepository) DeleteCompany(_ context.Context, project string, uid uuid.UUID, revision int64) error {
	r.record("companies.DeleteCompany")
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.companies[uid]
	if !ok || c.ProjectUID != project {
		return domain.ErrNotFound
	}
	if c.Origin != model.CompanyOriginAdded {
		return domain.ErrConflict
	}
	if c.Revision != revision {
		return domain.ErrVersionMismatch
	}
	delete(r.companies, uid)
	delete(r.quotes, uid)
	for _, q := range r.requests {
		if q.CompanyUID != nil && *q.CompanyUID == uid {
			q.CompanyUID = nil
		}
	}
	return nil
}

// CreateRequest stores a pending request.
func (r *CompanyRepository) CreateRequest(
	_ context.Context, q *model.FormationCompanyRequest,
) (*model.FormationCompanyRequest, error) {
	r.record("companies.CreateRequest")
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.hasPending(q.ProjectUID, q.AccountID, q.OrgName) {
		return nil, domain.ErrAlreadyExists
	}
	clone := *q
	if clone.UID == uuid.Nil {
		clone.UID = uuid.New()
	}
	clone.Status, clone.Revision = model.CompanyRequestPending, 1
	now := time.Now().UTC()
	clone.CreatedAt, clone.UpdatedAt = now, now
	r.requests[clone.UID] = &clone
	out := clone
	return &out, nil
}

func (r *CompanyRepository) request(project string, uid uuid.UUID) (*model.FormationCompanyRequest, error) {
	q, ok := r.requests[uid]
	if !ok || q.ProjectUID != project {
		return nil, domain.ErrNotFound
	}
	return q, nil
}

// GetRequest returns a project's request.
func (r *CompanyRepository) GetRequest(_ context.Context, project string, uid uuid.UUID) (*model.FormationCompanyRequest, error) {
	r.record("companies.GetRequest")
	r.mu.Lock()
	defer r.mu.Unlock()
	q, err := r.request(project, uid)
	if err != nil {
		return nil, err
	}
	out := *q
	return &out, nil
}

func (r *CompanyRepository) listRequests(project, by string) []*model.FormationCompanyRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []*model.FormationCompanyRequest{}
	for _, q := range r.requests {
		if q.ProjectUID == project && (by == "" || q.RequestedBy == by) {
			cp := *q
			out = append(out, &cp)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}

// ListRequests lists a project's requests.
func (r *CompanyRepository) ListRequests(_ context.Context, project string) ([]*model.FormationCompanyRequest, error) {
	r.record("companies.ListRequests")
	return r.listRequests(project, ""), nil
}

// ListRequestsBy lists one requester's requests.
func (r *CompanyRepository) ListRequestsBy(_ context.Context, project, by string) ([]*model.FormationCompanyRequest, error) {
	r.record("companies.ListRequestsBy")
	return r.listRequests(project, by), nil
}

func (r *CompanyRepository) pending(project string, uid uuid.UUID, revision int64) (*model.FormationCompanyRequest, error) {
	q, err := r.request(project, uid)
	if err != nil {
		return nil, err
	}
	if q.Status != model.CompanyRequestPending {
		return nil, domain.ErrConflict
	}
	if q.Revision != revision {
		return nil, domain.ErrVersionMismatch
	}
	return q, nil
}

func (r *CompanyRepository) decide(q *model.FormationCompanyRequest, to model.CompanyRequestStatus, actor string, company *uuid.UUID) {
	now := time.Now().UTC()
	q.Status, q.DecidedBy, q.DecidedAt, q.CompanyUID = to, &actor, &now, company
	q.Revision++
	q.UpdatedAt = now
}

// DecideRequest declines or withdraws a pending request.
func (r *CompanyRepository) DecideRequest(
	_ context.Context, project string, uid uuid.UUID, revision int64,
	to model.CompanyRequestStatus, actor string,
) (*model.FormationCompanyRequest, error) {
	r.record("companies.DecideRequest")
	r.mu.Lock()
	defer r.mu.Unlock()
	q, err := r.pending(project, uid, revision)
	if err != nil {
		return nil, err
	}
	r.decide(q, to, actor, nil)
	out := *q
	return &out, nil
}

// AcceptRequest accepts a request and links or creates its company.
func (r *CompanyRepository) AcceptRequest(
	_ context.Context, project string, uid uuid.UUID, revision int64, actor string,
) (*model.FormationCompanyRequest, *model.FormationCompany, error) {
	r.record("companies.AcceptRequest")
	r.mu.Lock()
	defer r.mu.Unlock()
	q, err := r.pending(project, uid, revision)
	if err != nil {
		return nil, nil, err
	}
	c := r.matchCompany(project, q.AccountID, q.OrgName, uuid.Nil)
	if c == nil {
		now := time.Now().UTC()
		c = &model.FormationCompany{
			UID: uuid.New(), ProjectUID: project, AccountID: q.AccountID, OrgID: q.OrgID,
			OrgName: q.OrgName, Origin: model.CompanyOriginRequested, Revision: 1,
			CreatedBy: actor, CreatedAt: now, UpdatedAt: now,
		}
		r.companies[c.UID] = c
	}
	r.decide(q, model.CompanyRequestAccepted, actor, &c.UID)
	outQ, outC := *q, *c
	return &outQ, &outC, nil
}

// GetQuote returns a quote row.
func (r *CompanyRepository) GetQuote(_ context.Context, uid uuid.UUID) (*model.FormationCompanyQuote, error) {
	r.record("companies.GetQuote")
	r.mu.Lock()
	defer r.mu.Unlock()
	q, ok := r.quotes[uid]
	if !ok {
		return nil, domain.ErrNotFound
	}
	out := *q
	return &out, nil
}

// PutQuote creates at revision 0 and replaces otherwise.
func (r *CompanyRepository) PutQuote(
	_ context.Context, q *model.FormationCompanyQuote, revision int64,
) (*model.FormationCompanyQuote, error) {
	r.record("companies.PutQuote")
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.companies[q.CompanyUID]; !ok {
		return nil, domain.ErrNotFound
	}
	cur, exists := r.quotes[q.CompanyUID]
	now := time.Now().UTC()
	if revision == 0 {
		if exists {
			return nil, domain.ErrVersionMismatch
		}
		clone := *q
		clone.Revision, clone.CreatedAt, clone.UpdatedAt = 1, now, now
		r.quotes[q.CompanyUID] = &clone
		out := clone
		return &out, nil
	}
	if !exists || cur.Revision != revision {
		return nil, domain.ErrVersionMismatch
	}
	cur.Status, cur.QuoteText, cur.ApprovedBy, cur.ApprovedAt = q.Status, q.QuoteText, q.ApprovedBy, q.ApprovedAt
	cur.Revision++
	cur.UpdatedAt = now
	out := *cur
	return &out, nil
}

// GetSettings returns a settings row.
func (r *CompanyRepository) GetSettings(_ context.Context, project string) (*model.FormationCompanySettings, error) {
	r.record("companies.GetSettings")
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.settings[project]
	if !ok {
		return nil, domain.ErrNotFound
	}
	out := *s
	return &out, nil
}

// PutSettings creates at revision 0 and replaces otherwise.
func (r *CompanyRepository) PutSettings(
	_ context.Context, s *model.FormationCompanySettings, revision int64,
) (*model.FormationCompanySettings, error) {
	r.record("companies.PutSettings")
	r.mu.Lock()
	defer r.mu.Unlock()
	cur, exists := r.settings[s.ProjectUID]
	now := time.Now().UTC()
	if revision == 0 {
		if exists {
			return nil, domain.ErrVersionMismatch
		}
		clone := *s
		clone.Revision, clone.UpdatedAt = 1, now
		r.settings[s.ProjectUID] = &clone
		out := clone
		return &out, nil
	}
	if !exists || cur.Revision != revision {
		return nil, domain.ErrVersionMismatch
	}
	cur.QuotesEnabled = s.QuotesEnabled
	cur.Revision++
	cur.UpdatedAt = now
	out := *cur
	return &out, nil
}
