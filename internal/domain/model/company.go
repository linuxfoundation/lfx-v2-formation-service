// Copyright The Linux Foundation and each contributor to LFX.
// SPDX-License-Identifier: MIT

package model

import (
	"time"

	"github.com/google/uuid"
	"github.com/uptrace/bun"
)

// CompanyOrigin says how a company row came to exist on a project.
//
// Named FormationCompany* throughout rather than Company* or Prospect*:
// StageProspect already names a project stage.
type CompanyOrigin string

const (
	// CompanyOriginAdded is a company the formation team added by hand. It is
	// the only origin that may be deleted.
	CompanyOriginAdded CompanyOrigin = "added"
	// CompanyOriginRequested is a company whose member request was accepted.
	CompanyOriginRequested CompanyOrigin = "requested"
	// CompanyOriginAnnotated is a company found automatically that the team
	// added a tier, contact or note to.
	CompanyOriginAnnotated CompanyOrigin = "annotated"
)

// Valid reports whether o is one of the three origins.
func (o CompanyOrigin) Valid() bool {
	switch o {
	case CompanyOriginAdded, CompanyOriginRequested, CompanyOriginAnnotated:
		return true
	}
	return false
}

// FormationCompany is a company on a project in formation. It has no stage of
// its own: under model B the project is the deal.
//
// MainContactEmail is PII. Only team routes return it.
type FormationCompany struct {
	bun.BaseModel `bun:"table:formation_companies,alias:fc"`

	UID              uuid.UUID     `bun:"uid,pk,default:gen_random_uuid()"`
	ProjectUID       string        `bun:"project_uid,notnull"`
	AccountID        *string       `bun:"account_id"`
	OrgID            *string       `bun:"org_id"`
	OrgName          string        `bun:"org_name,notnull"`
	Origin           CompanyOrigin `bun:"origin,notnull"`
	Tier             *string       `bun:"tier"`
	MainContactName  *string       `bun:"main_contact_name"`
	MainContactEmail *string       `bun:"main_contact_email"`
	Notes            *string       `bun:"notes"`
	Revision         int64         `bun:"revision,notnull,default:1"`
	CreatedBy        string        `bun:"created_by,notnull"`
	CreatedAt        time.Time     `bun:"created_at,nullzero,notnull,default:now()"`
	UpdatedAt        time.Time     `bun:"updated_at,nullzero,notnull,default:now()"`
}

// CompanyRequestStatus is where a member request stands.
type CompanyRequestStatus string

const (
	// CompanyRequestPending awaits the formation team.
	CompanyRequestPending CompanyRequestStatus = "pending"
	// CompanyRequestAccepted was accepted and linked to a company row.
	CompanyRequestAccepted CompanyRequestStatus = "accepted"
	// CompanyRequestDeclined was declined by the formation team.
	CompanyRequestDeclined CompanyRequestStatus = "declined"
	// CompanyRequestWithdrawn was taken back by its requester.
	CompanyRequestWithdrawn CompanyRequestStatus = "withdrawn"
)

// Valid reports whether s is a known status.
func (s CompanyRequestStatus) Valid() bool {
	switch s {
	case CompanyRequestPending, CompanyRequestAccepted, CompanyRequestDeclined, CompanyRequestWithdrawn:
		return true
	}
	return false
}

// FormationCompanyRequest is a member company's request to join a formation.
type FormationCompanyRequest struct {
	bun.BaseModel `bun:"table:formation_company_requests,alias:fcr"`

	UID         uuid.UUID            `bun:"uid,pk,default:gen_random_uuid()"`
	ProjectUID  string               `bun:"project_uid,notnull"`
	AccountID   *string              `bun:"account_id"`
	OrgID       *string              `bun:"org_id"`
	OrgName     string               `bun:"org_name,notnull"`
	RequestedBy string               `bun:"requested_by,notnull"`
	Message     *string              `bun:"message"`
	Status      CompanyRequestStatus `bun:"status,notnull"`
	DecidedBy   *string              `bun:"decided_by"`
	DecidedAt   *time.Time           `bun:"decided_at"`
	CompanyUID  *uuid.UUID           `bun:"company_uid"`
	Revision    int64                `bun:"revision,notnull,default:1"`
	CreatedAt   time.Time            `bun:"created_at,nullzero,notnull,default:now()"`
	UpdatedAt   time.Time            `bun:"updated_at,nullzero,notnull,default:now()"`
}

// QuoteStatus is a company's press release quote status.
type QuoteStatus string

const (
	// QuoteNotRequested is the default: nothing has been asked of the company.
	QuoteNotRequested QuoteStatus = "not_requested"
	// QuoteRequested means a quote has been asked for.
	QuoteRequested QuoteStatus = "requested"
	// QuoteInReview means a quote was submitted and is being reviewed.
	QuoteInReview QuoteStatus = "in_review"
	// QuoteApproved means the quote was approved.
	QuoteApproved QuoteStatus = "approved"
)

// Valid reports whether s is a known status.
func (s QuoteStatus) Valid() bool {
	switch s {
	case QuoteNotRequested, QuoteRequested, QuoteInReview, QuoteApproved:
		return true
	}
	return false
}

// FormationCompanyQuote is one company's quote status. The row is created on
// first write; before that a company reads as not_requested at revision 0.
type FormationCompanyQuote struct {
	bun.BaseModel `bun:"table:formation_company_quotes,alias:fcq"`

	CompanyUID uuid.UUID   `bun:"company_uid,pk"`
	Status     QuoteStatus `bun:"status,notnull"`
	QuoteText  *string     `bun:"quote_text"`
	ApprovedBy *string     `bun:"approved_by"`
	ApprovedAt *time.Time  `bun:"approved_at"`
	Revision   int64       `bun:"revision,notnull,default:1"`
	CreatedAt  time.Time   `bun:"created_at,nullzero,notnull,default:now()"`
	UpdatedAt  time.Time   `bun:"updated_at,nullzero,notnull,default:now()"`
}

// FormationCompanySettings is the per-project company switch. The row is
// created on first write; before that quotes are enabled at revision 0.
type FormationCompanySettings struct {
	bun.BaseModel `bun:"table:formation_company_settings,alias:fcs"`

	ProjectUID    string    `bun:"project_uid,pk"`
	QuotesEnabled bool      `bun:"quotes_enabled,notnull"`
	Revision      int64     `bun:"revision,notnull,default:1"`
	UpdatedAt     time.Time `bun:"updated_at,nullzero,notnull,default:now()"`
}
