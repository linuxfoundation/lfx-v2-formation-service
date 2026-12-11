// Copyright The Linux Foundation and each contributor to LFX.
// SPDX-License-Identifier: MIT

package port

import (
	"context"

	"github.com/google/uuid"

	"github.com/linuxfoundation/lfx-v2-formation-service/internal/domain/model"
)

// CompanyUpdate is a full replacement of a company's editable fields.
//
// Replacement rather than merge, as for application answers: a merge cannot
// tell "clear this field" from "leave it", and the team clears fields.
type CompanyUpdate struct {
	AccountID        *string
	OrgID            *string
	OrgName          string
	Tier             *string
	MainContactName  *string
	MainContactEmail *string
	Notes            *string
}

// CompanyRepository stores the formation company set: companies, requests,
// quotes and settings.
//
// Every lookup that takes a project UID is scoped by it, so a row can never be
// reached through another project's path. The repository returns domain
// sentinels only: ErrNotFound, ErrVersionMismatch (stale revision) and
// ErrAlreadyExists (a uniqueness index). Conflict and ownership decisions
// belong to the use case.
type CompanyRepository interface {
	// CreateCompany inserts a company. ErrAlreadyExists when the project already
	// has one matching by account id or normalised name.
	CreateCompany(ctx context.Context, c *model.FormationCompany) (*model.FormationCompany, error)
	GetCompany(ctx context.Context, projectUID string, uid uuid.UUID) (*model.FormationCompany, error)
	ListCompanies(ctx context.Context, projectUID string) ([]*model.FormationCompany, error)
	// UpdateCompany replaces the editable fields when revision matches.
	UpdateCompany(
		ctx context.Context, projectUID string, uid uuid.UUID, revision int64, u CompanyUpdate,
	) (*model.FormationCompany, error)
	// DeleteCompany removes a hand-added company when revision matches. The
	// origin predicate is in the statement, so an annotated or requested row is
	// never removed by a stale read.
	DeleteCompany(ctx context.Context, projectUID string, uid uuid.UUID, revision int64) error

	// CreateRequest inserts a pending request. ErrAlreadyExists when the
	// project already has a pending request for the same company.
	CreateRequest(ctx context.Context, r *model.FormationCompanyRequest) (*model.FormationCompanyRequest, error)
	GetRequest(ctx context.Context, projectUID string, uid uuid.UUID) (*model.FormationCompanyRequest, error)
	// ListRequests returns every request for the project, newest first.
	ListRequests(ctx context.Context, projectUID string) ([]*model.FormationCompanyRequest, error)
	// ListRequestsBy returns only the named requester's requests, newest first.
	ListRequestsBy(ctx context.Context, projectUID, requestedBy string) ([]*model.FormationCompanyRequest, error)
	// DecideRequest moves a pending request to declined or withdrawn when
	// revision matches. ErrConflict when the request is no longer pending.
	DecideRequest(
		ctx context.Context, projectUID string, uid uuid.UUID, revision int64,
		to model.CompanyRequestStatus, actor string,
	) (*model.FormationCompanyRequest, error)
	// AcceptRequest accepts a pending request and links it, in one transaction,
	// to the project's matching company, creating a company with origin
	// 'requested' only when none matches. ErrConflict when no longer pending.
	AcceptRequest(
		ctx context.Context, projectUID string, uid uuid.UUID, revision int64, actor string,
	) (*model.FormationCompanyRequest, *model.FormationCompany, error)

	// GetQuote returns the quote row, or ErrNotFound when none has been written.
	GetQuote(ctx context.Context, companyUID uuid.UUID) (*model.FormationCompanyQuote, error)
	// PutQuote creates the row when revision is 0 and replaces it when revision
	// matches. ErrVersionMismatch otherwise.
	PutQuote(
		ctx context.Context, q *model.FormationCompanyQuote, revision int64,
	) (*model.FormationCompanyQuote, error)

	// GetSettings returns the settings row, or ErrNotFound when none has been
	// written.
	GetSettings(ctx context.Context, projectUID string) (*model.FormationCompanySettings, error)
	// PutSettings creates the row when revision is 0 and replaces it when
	// revision matches. ErrVersionMismatch otherwise.
	PutSettings(
		ctx context.Context, s *model.FormationCompanySettings, revision int64,
	) (*model.FormationCompanySettings, error)
}
