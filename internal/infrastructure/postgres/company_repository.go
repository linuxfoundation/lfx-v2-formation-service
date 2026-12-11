// Copyright The Linux Foundation and each contributor to LFX.
// SPDX-License-Identifier: MIT

package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/uptrace/bun"

	"github.com/linuxfoundation/lfx-v2-formation-service/internal/domain"
	"github.com/linuxfoundation/lfx-v2-formation-service/internal/domain/model"
	"github.com/linuxfoundation/lfx-v2-formation-service/internal/domain/port"
)

// foreignKeyViolation is the SQLSTATE for a reference to a row that is not
// there, here a quote for a company that has since been deleted.
const foreignKeyViolation = "23503"

// CompanyRepo persists the formation company set. It holds a *bun.DB, not a
// bun.IDB, because accepting a request is a two-table write that this
// repository owns end to end; nothing else needs to share its transaction.
type CompanyRepo struct {
	db *bun.DB
}

// NewCompanyRepo wires a company repository over the given database.
func NewCompanyRepo(db *bun.DB) *CompanyRepo {
	return &CompanyRepo{db: db}
}

var _ port.CompanyRepository = (*CompanyRepo)(nil)

func isForeignKeyViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == foreignKeyViolation
}

// CreateCompany inserts a company.
func (r *CompanyRepo) CreateCompany(
	ctx context.Context, c *model.FormationCompany,
) (*model.FormationCompany, error) {
	if _, err := r.db.NewInsert().Model(c).Returning("*").Exec(ctx); err != nil {
		if isUniqueViolation(err) {
			return nil, domain.ErrAlreadyExists
		}
		return nil, fmt.Errorf("insert formation company: %w", err)
	}
	return c, nil
}

// GetCompany returns one company, scoped to its project.
func (r *CompanyRepo) GetCompany(
	ctx context.Context, projectUID string, uid uuid.UUID,
) (*model.FormationCompany, error) {
	c := &model.FormationCompany{}
	err := r.db.NewSelect().Model(c).
		Where("uid = ?", uid).Where("project_uid = ?", projectUID).Scan(ctx)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrNotFound
		}
		return nil, fmt.Errorf("select formation company: %w", err)
	}
	return c, nil
}

// ListCompanies returns the project's companies by name.
func (r *CompanyRepo) ListCompanies(
	ctx context.Context, projectUID string,
) ([]*model.FormationCompany, error) {
	out := make([]*model.FormationCompany, 0)
	err := r.db.NewSelect().Model(&out).
		Where("project_uid = ?", projectUID).
		OrderExpr("lower(org_name) ASC, uid ASC").Scan(ctx)
	if err != nil {
		return nil, fmt.Errorf("list formation companies: %w", err)
	}
	return out, nil
}

// UpdateCompany replaces the editable fields when revision matches.
func (r *CompanyRepo) UpdateCompany(
	ctx context.Context, projectUID string, uid uuid.UUID, revision int64, u port.CompanyUpdate,
) (*model.FormationCompany, error) {
	c := &model.FormationCompany{}
	res, err := r.db.NewUpdate().Model(c).
		Set("account_id = ?", u.AccountID).
		Set("org_id = ?", u.OrgID).
		Set("org_name = ?", u.OrgName).
		Set("tier = ?", u.Tier).
		Set("main_contact_name = ?", u.MainContactName).
		Set("main_contact_email = ?", u.MainContactEmail).
		Set("notes = ?", u.Notes).
		Set("revision = revision + 1").
		Set("updated_at = now()").
		Where("uid = ?", uid).
		Where("project_uid = ?", projectUID).
		Where("revision = ?", revision).
		Returning("*").
		Exec(ctx)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, domain.ErrAlreadyExists
		}
		return nil, fmt.Errorf("update formation company: %w", err)
	}
	if err := r.requireRow(ctx, res, (*model.FormationCompany)(nil), "uid = ? AND project_uid = ?",
		uid, projectUID); err != nil {
		return nil, err
	}
	return c, nil
}

// DeleteCompany removes a hand-added company when revision matches.
func (r *CompanyRepo) DeleteCompany(
	ctx context.Context, projectUID string, uid uuid.UUID, revision int64,
) error {
	res, err := r.db.NewDelete().Model((*model.FormationCompany)(nil)).
		Where("uid = ?", uid).
		Where("project_uid = ?", projectUID).
		Where("revision = ?", revision).
		Where("origin = ?", model.CompanyOriginAdded).
		Exec(ctx)
	if err != nil {
		return fmt.Errorf("delete formation company: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete formation company: rows affected: %w", err)
	}
	if affected > 0 {
		return nil
	}
	current, err := r.GetCompany(ctx, projectUID, uid)
	if err != nil {
		return err
	}
	if current.Origin != model.CompanyOriginAdded {
		return domain.ErrConflict
	}
	return domain.ErrVersionMismatch
}

// requireRow turns a zero-row write into ErrNotFound or ErrVersionMismatch.
func (r *CompanyRepo) requireRow(
	ctx context.Context, res sql.Result, m any, where string, args ...any,
) error {
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if affected != 0 {
		return nil
	}
	exists, err := r.db.NewSelect().Model(m).Where(where, args...).Exists(ctx)
	if err != nil {
		return fmt.Errorf("check existence: %w", err)
	}
	if !exists {
		return domain.ErrNotFound
	}
	return domain.ErrVersionMismatch
}

// CreateRequest inserts a pending request.
func (r *CompanyRepo) CreateRequest(
	ctx context.Context, req *model.FormationCompanyRequest,
) (*model.FormationCompanyRequest, error) {
	req.Status = model.CompanyRequestPending
	if _, err := r.db.NewInsert().Model(req).Returning("*").Exec(ctx); err != nil {
		if isUniqueViolation(err) {
			return nil, domain.ErrAlreadyExists
		}
		return nil, fmt.Errorf("insert formation company request: %w", err)
	}
	return req, nil
}

// GetRequest returns one request, scoped to its project.
func (r *CompanyRepo) GetRequest(
	ctx context.Context, projectUID string, uid uuid.UUID,
) (*model.FormationCompanyRequest, error) {
	return getRequest(ctx, r.db, projectUID, uid, false)
}

func getRequest(
	ctx context.Context, db bun.IDB, projectUID string, uid uuid.UUID, lock bool,
) (*model.FormationCompanyRequest, error) {
	req := &model.FormationCompanyRequest{}
	q := db.NewSelect().Model(req).Where("uid = ?", uid).Where("project_uid = ?", projectUID)
	if lock {
		q = q.For("UPDATE")
	}
	if err := q.Scan(ctx); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrNotFound
		}
		return nil, fmt.Errorf("select formation company request: %w", err)
	}
	return req, nil
}

// ListRequests returns every request for the project, newest first.
func (r *CompanyRepo) ListRequests(
	ctx context.Context, projectUID string,
) ([]*model.FormationCompanyRequest, error) {
	return r.listRequests(ctx, projectUID, "")
}

// ListRequestsBy returns the named requester's requests, newest first.
func (r *CompanyRepo) ListRequestsBy(
	ctx context.Context, projectUID, requestedBy string,
) ([]*model.FormationCompanyRequest, error) {
	return r.listRequests(ctx, projectUID, requestedBy)
}

func (r *CompanyRepo) listRequests(
	ctx context.Context, projectUID, requestedBy string,
) ([]*model.FormationCompanyRequest, error) {
	out := make([]*model.FormationCompanyRequest, 0)
	q := r.db.NewSelect().Model(&out).Where("project_uid = ?", projectUID)
	if requestedBy != "" {
		q = q.Where("requested_by = ?", requestedBy)
	}
	if err := q.OrderExpr("created_at DESC, uid DESC").Scan(ctx); err != nil {
		return nil, fmt.Errorf("list formation company requests: %w", err)
	}
	return out, nil
}

// DecideRequest moves a pending request to declined or withdrawn.
//
// The revision and pending predicates are separate on purpose: a request that
// was already decided is a conflict ("this cannot be done in the current
// state"), while a stale revision on a still-pending request is a 412.
func (r *CompanyRepo) DecideRequest(
	ctx context.Context, projectUID string, uid uuid.UUID, revision int64,
	to model.CompanyRequestStatus, actor string,
) (*model.FormationCompanyRequest, error) {
	var out *model.FormationCompanyRequest
	err := r.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		req, err := lockPending(ctx, tx, projectUID, uid, revision)
		if err != nil {
			return err
		}
		out, err = decide(ctx, tx, req, to, actor, nil)
		return err
	})
	if err != nil {
		return nil, unwrapTx(err)
	}
	return out, nil
}

// lockPending reads a request under a row lock and applies the two
// preconditions every decision shares.
func lockPending(
	ctx context.Context, tx bun.Tx, projectUID string, uid uuid.UUID, revision int64,
) (*model.FormationCompanyRequest, error) {
	req, err := getRequest(ctx, tx, projectUID, uid, true)
	if err != nil {
		return nil, err
	}
	if req.Status != model.CompanyRequestPending {
		return nil, domain.ErrConflict
	}
	if req.Revision != revision {
		return nil, domain.ErrVersionMismatch
	}
	return req, nil
}

func decide(
	ctx context.Context, tx bun.Tx, req *model.FormationCompanyRequest,
	to model.CompanyRequestStatus, actor string, companyUID *uuid.UUID,
) (*model.FormationCompanyRequest, error) {
	now := time.Now().UTC()
	out := &model.FormationCompanyRequest{}
	_, err := tx.NewUpdate().Model(out).
		Set("status = ?", to).
		Set("decided_by = ?", actor).
		Set("decided_at = ?", now).
		Set("company_uid = ?", companyUID).
		Set("revision = revision + 1").
		Set("updated_at = ?", now).
		Where("uid = ?", req.UID).
		Returning("*").
		Exec(ctx)
	if err != nil {
		return nil, fmt.Errorf("decide formation company request: %w", err)
	}
	return out, nil
}

// AcceptRequest accepts a pending request and links it to a company.
func (r *CompanyRepo) AcceptRequest(
	ctx context.Context, projectUID string, uid uuid.UUID, revision int64, actor string,
) (*model.FormationCompanyRequest, *model.FormationCompany, error) {
	var (
		outReq *model.FormationCompanyRequest
		outCo  *model.FormationCompany
	)
	err := r.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		req, err := lockPending(ctx, tx, projectUID, uid, revision)
		if err != nil {
			return err
		}
		co, err := findMatchingCompany(ctx, tx, req)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		if co == nil {
			co, err = insertRequestedCompany(ctx, tx, req, actor)
			if err != nil {
				return err
			}
		}
		outCo = co
		outReq, err = decide(ctx, tx, req, model.CompanyRequestAccepted, actor, &co.UID)
		return err
	})
	if err != nil {
		return nil, nil, unwrapTx(err)
	}
	return outReq, outCo, nil
}

// findMatchingCompany prefers an account id match over a name match. The row is
// locked, so a concurrent delete of a hand-added company cannot slip in between
// matching it and linking the request to it, which would fail the link with a
// foreign key violation.
func findMatchingCompany(
	ctx context.Context, tx bun.Tx, req *model.FormationCompanyRequest,
) (*model.FormationCompany, error) {
	co := &model.FormationCompany{}
	err := tx.NewSelect().Model(co).
		Where("project_uid = ?", req.ProjectUID).
		Where("(account_id IS NOT NULL AND account_id = ?) OR lower(btrim(org_name)) = lower(btrim(?))",
			req.AccountID, req.OrgName).
		OrderExpr("(account_id IS NOT NULL AND account_id = ?) DESC", req.AccountID).
		Limit(1).For("UPDATE").Scan(ctx)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrNotFound
		}
		return nil, fmt.Errorf("match formation company: %w", err)
	}
	return co, nil
}

// insertRequestedCompany creates the company an accepted request names. The
// conflict is absorbed in Postgres rather than caught, because a unique
// violation would abort the surrounding transaction; a concurrent insert of the
// same company is then simply matched.
func insertRequestedCompany(
	ctx context.Context, tx bun.Tx, req *model.FormationCompanyRequest, actor string,
) (*model.FormationCompany, error) {
	co := &model.FormationCompany{
		ProjectUID: req.ProjectUID,
		AccountID:  req.AccountID,
		OrgID:      req.OrgID,
		OrgName:    req.OrgName,
		Origin:     model.CompanyOriginRequested,
		CreatedBy:  actor,
	}
	res, err := tx.NewInsert().Model(co).On("CONFLICT DO NOTHING").Returning("*").Exec(ctx)
	if err != nil {
		return nil, fmt.Errorf("insert requested company: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return findMatchingCompany(ctx, tx, req)
	}
	return co, nil
}

// unwrapTx returns the domain sentinel RunInTx passed through, leaving any
// other failure intact.
func unwrapTx(err error) error {
	for _, s := range []error{
		domain.ErrNotFound, domain.ErrConflict, domain.ErrVersionMismatch, domain.ErrAlreadyExists,
	} {
		if errors.Is(err, s) {
			return s
		}
	}
	return err
}

// GetQuote returns the quote row.
func (r *CompanyRepo) GetQuote(
	ctx context.Context, companyUID uuid.UUID,
) (*model.FormationCompanyQuote, error) {
	q := &model.FormationCompanyQuote{}
	if err := r.db.NewSelect().Model(q).Where("company_uid = ?", companyUID).Scan(ctx); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrNotFound
		}
		return nil, fmt.Errorf("select formation company quote: %w", err)
	}
	return q, nil
}

// PutQuote creates the row at revision 0 and replaces it otherwise.
func (r *CompanyRepo) PutQuote(
	ctx context.Context, q *model.FormationCompanyQuote, revision int64,
) (*model.FormationCompanyQuote, error) {
	if revision == 0 {
		q.Revision = 1
		res, err := r.db.NewInsert().Model(q).On("CONFLICT (company_uid) DO NOTHING").
			Returning("*").Exec(ctx)
		if err != nil {
			if isForeignKeyViolation(err) {
				return nil, domain.ErrNotFound
			}
			return nil, fmt.Errorf("insert formation company quote: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil, domain.ErrVersionMismatch
		}
		return q, nil
	}
	out := &model.FormationCompanyQuote{}
	res, err := r.db.NewUpdate().Model(out).
		Set("status = ?", q.Status).
		Set("quote_text = ?", q.QuoteText).
		Set("approved_by = ?", q.ApprovedBy).
		Set("approved_at = ?", q.ApprovedAt).
		Set("revision = revision + 1").
		Set("updated_at = now()").
		Where("company_uid = ?", q.CompanyUID).
		Where("revision = ?", revision).
		Returning("*").Exec(ctx)
	if err != nil {
		return nil, fmt.Errorf("update formation company quote: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, domain.ErrVersionMismatch
	}
	return out, nil
}

// GetSettings returns the settings row.
func (r *CompanyRepo) GetSettings(
	ctx context.Context, projectUID string,
) (*model.FormationCompanySettings, error) {
	s := &model.FormationCompanySettings{}
	if err := r.db.NewSelect().Model(s).Where("project_uid = ?", projectUID).Scan(ctx); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrNotFound
		}
		return nil, fmt.Errorf("select formation company settings: %w", err)
	}
	return s, nil
}

// PutSettings creates the row at revision 0 and replaces it otherwise.
func (r *CompanyRepo) PutSettings(
	ctx context.Context, s *model.FormationCompanySettings, revision int64,
) (*model.FormationCompanySettings, error) {
	if revision == 0 {
		s.Revision = 1
		res, err := r.db.NewInsert().Model(s).On("CONFLICT (project_uid) DO NOTHING").
			Returning("*").Exec(ctx)
		if err != nil {
			return nil, fmt.Errorf("insert formation company settings: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil, domain.ErrVersionMismatch
		}
		return s, nil
	}
	out := &model.FormationCompanySettings{}
	res, err := r.db.NewUpdate().Model(out).
		Set("quotes_enabled = ?", s.QuotesEnabled).
		Set("revision = revision + 1").
		Set("updated_at = now()").
		Where("project_uid = ?", s.ProjectUID).
		Where("revision = ?", revision).
		Returning("*").Exec(ctx)
	if err != nil {
		return nil, fmt.Errorf("update formation company settings: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, domain.ErrVersionMismatch
	}
	return out, nil
}
