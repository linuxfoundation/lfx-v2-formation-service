// Copyright The Linux Foundation and each contributor to LFX.
// SPDX-License-Identifier: MIT

// Package port declares the interfaces the domain depends on. Storage and
// messaging choices stay behind these, so the service layer never imports a
// driver.
package port

import (
	"context"

	"github.com/google/uuid"

	"github.com/linuxfoundation/lfx-v2-formation-service/internal/domain/model"
)

// FormationRepository stores formations. Create is idempotent by way of the
// uniqueness constraint on project_uid rather than a read-then-write check, so
// concurrent replicas cannot both succeed.
type FormationRepository interface {
	// Create inserts a formation. It returns ErrAlreadyExists when one
	// already exists for the project, which callers treat as success.
	Create(ctx context.Context, f *model.Formation) (*model.Formation, error)

	// GetByProject returns the formation for a project, or ErrNotFound.
	GetByProject(ctx context.Context, projectUID string) (*model.Formation, error)

	// GetByProjectForUpdate is GetByProject holding the row until the
	// surrounding transaction ends. Item writes use it because the lifecycle
	// they check lives on this row and moves under its own revision: an
	// unlocked read lets a freeze commit between the check and the write, and
	// the item's own optimistic lock cannot see that it happened.
	GetByProjectForUpdate(ctx context.Context, projectUID string) (*model.Formation, error)

	// UpdateLifecycle moves the formation's lifecycle, refusing the write
	// when revision does not match the caller's copy.
	UpdateLifecycle(ctx context.Context, uid uuid.UUID, lifecycle model.Lifecycle, revision int64) (*model.Formation, error)

	// UpdateSections replaces the section snapshot, refusing the write when
	// revision does not match the caller's copy. Used only by the upgrade job,
	// to record a section a newer template introduced that this checklist has
	// not seen. A version mismatch is not fatal to the caller: the write is
	// idempotent, so a run that loses this race leaves the gap for the next
	// run to close rather than losing the items it already added.
	UpdateSections(ctx context.Context, uid uuid.UUID, sections []model.FormationSection, revision int64) (*model.Formation, error)

	// ListProjectUIDs returns the projects that already have a formation,
	// so the reconcile loop can find the ones that do not.
	ListProjectUIDs(ctx context.Context) ([]string, error)

	// MarkNotified records that a one-shot notification email was sent for
	// a formation, so the reconcile sweep does not re-send it on the next
	// pass. column must be one of the three recognised names:
	//   "notified_activating_at"
	//   "notified_reminder_3d_at"
	//   "notified_reminder_overdue_at"
	//
	// It returns acquired=true when this call set the timestamp (the caller
	// won the race) and acquired=false when the column was already non-NULL
	// (another replica got there first). Callers must only dispatch the
	// email when acquired is true.
	MarkNotified(ctx context.Context, uid uuid.UUID, column string) (acquired bool, err error)
}

// ItemRepository stores checklist items. Every mutation a caller makes carries
// the caller's revision and fails rather than overwriting a newer value;
// SetLiveRequiresWriter, an operator correction, is the exception.
type ItemRepository interface {
	// InsertMany expands a checklist. Items already present by key are left
	// untouched, which is what makes expansion and upgrade idempotent.
	//
	// It returns the keys it actually inserted, which is not always every key
	// passed in: a concurrent caller may have inserted some of them first. A
	// caller recording what it added has to use this rather than its own input,
	// or two racing upgrades both claim to have added the same items.
	InsertMany(ctx context.Context, items []*model.Item) ([]string, error)

	// ListByFormation returns every item, ordered by section then position.
	ListByFormation(ctx context.Context, formationUID uuid.UUID) ([]*model.Item, error)

	Get(ctx context.Context, uid uuid.UUID) (*model.Item, error)

	// GetByKey returns the item at item_key within a formation, or
	// ErrNotFound. Mutation routes address an item by its stable key, not
	// its UID, so this is the lookup they actually need.
	GetByKey(ctx context.Context, formationUID uuid.UUID, itemKey string) (*model.Item, error)

	// Update applies the mutable fields carried by patch. It returns
	// ErrVersionMismatch when the caller's revision is stale, which the
	// transport reports as a failed precondition rather than a conflict.
	Update(ctx context.Context, uid uuid.UUID, revision int64, patch ItemPatch) (*model.Item, error)

	// CountRequiresWriter counts the items on checklists expanded from any
	// version of the template named templateName, grouped by item key,
	// requires_writer value, and whether the checklist is live.
	CountRequiresWriter(ctx context.Context, templateName string) ([]RequiresWriterCount, error)

	// SetLiveRequiresWriter sets requires_writer to value on every item with
	// itemKey whose checklist is live, was expanded from a version of the
	// template named templateName, and holds a different value, returning how
	// many rows changed. Like the status_source correction in the schema's
	// additive tail, it writes outside the optimistic lock: it changes no other
	// column, leaves revision and updated_at alone, and so cannot invalidate an
	// editor's precondition. The lifecycle is checked in the same statement,
	// so a checklist completed before the statement runs is left alone.
	SetLiveRequiresWriter(ctx context.Context, templateName, itemKey string, value bool) (int64, error)
}

// RequiresWriterCount is one group in CountRequiresWriter's result.
type RequiresWriterCount struct {
	ItemKey        string
	RequiresWriter bool
	Live           bool
	Count          int
}

// ItemPatch carries the mutable fields of an item. A nil pointer means leave
// the field alone, which is what distinguishes "not supplied" from "cleared".
type ItemPatch struct {
	Status       *model.ItemStatus
	StatusSource *model.StatusSource
	Assignee     *string
	Note         *string
	SkipReason   *string
	EvidenceLink *string
	DueDate      *string
	ResolvedRef  *model.ResolvedRef
	SubItems     *[]model.SubItem
}

// ActivityRepository appends to the feed and reads it back. There is
// deliberately no update or delete: the feed is immutable.
type ActivityRepository interface {
	Append(ctx context.Context, e *model.ActivityEntry) error

	// List returns entries newest first. cursor is the ULID of the last
	// entry from the previous page, or empty for the first page.
	//
	// itemUID narrows the read to one item's own history. A nil pointer
	// means no filter, which is not the same request as a filter on
	// uuid.Nil — a sentinel would conflate "the whole feed" with "entries
	// belonging to nothing", and the second of those is a real row shape
	// here, since item_uid is nullable.
	//
	// The formation predicate applies whether or not this is set. It is the
	// whole of the enforcement on this query: the gateway authorized the
	// request against the project, and dropping the formation predicate once
	// an item is named would turn this into a read of any item's history in
	// any project.
	//
	// A cursor belongs to the sequence that produced it. Replaying a cursor
	// from a filtered read without the same itemUID is not rejected and does
	// not error; it returns a correct page of a different sequence.
	List(
		ctx context.Context, formationUID uuid.UUID, itemUID *uuid.UUID, cursor string, limit int,
	) ([]*model.ActivityEntry, string, error)
}

// TemplateRepository reads and seeds templates.
type TemplateRepository interface {
	// ListPublished returns published templates ordered by priority and, within
	// one priority, newest version first, so selection is a first-match walk
	// over the result. Publishing a version does not retire the one before it,
	// so the version ordering is what keeps the choice between them from
	// depending on row order.
	ListPublished(ctx context.Context) ([]*model.Template, error)

	// List returns all templates regardless of state, ordered by name then
	// version. Used by the admin API to show the full template inventory.
	List(ctx context.Context) ([]*model.Template, error)

	Get(ctx context.Context, uid uuid.UUID) (*model.Template, error)

	// Upsert seeds a template version, or re-seeds one that is not yet
	// published. Keyed on name and version, so re-running the seed job is a
	// no-op. Changing the content of an already-published version is refused
	// with domain.ErrConflict: live checklists pin the version they expanded
	// from, so editing it in place would change what those pins mean.
	Upsert(ctx context.Context, t *model.Template) (*model.Template, error)

	// Create inserts a new draft template. Name+version must be unique.
	Create(ctx context.Context, t *model.Template) (*model.Template, error)

	// Update applies mutable fields to a draft template, returning
	// domain.ErrConflict when the template is not in draft state.
	Update(ctx context.Context, uid uuid.UUID, patch TemplatePatch) (*model.Template, error)

	// Publish transitions a draft template to published, setting published_at.
	// Returns domain.ErrConflict when the template is not a draft, or
	// domain.ErrNotFound when no template has that UID.
	Publish(ctx context.Context, uid uuid.UUID) (*model.Template, error)

	// Archive transitions a template to archived regardless of its current
	// state, provided it is not already archived. Returns domain.ErrConflict
	// when already archived, or domain.ErrNotFound when missing.
	Archive(ctx context.Context, uid uuid.UUID) (*model.Template, error)
}

// TemplatePatch carries the mutable fields of a draft template. A nil pointer
// means leave the field alone.
type TemplatePatch struct {
	Priority *int
	Match    *string
	Sections *[]model.TemplateSection
	Author   *string
}

// ApplicationRepository persists project applications.
//
// ListRepairPage and ListDeletionPage are operator repair scans, not read
// endpoints. Staff and submitter reads remain in query-service, where access
// is resolved per indexed document.
type ApplicationRepository interface {
	// Create inserts an application.
	Create(ctx context.Context, a *model.Application) (*model.Application, error)

	// Get returns one application, or ErrNotFound.
	Get(ctx context.Context, uid uuid.UUID) (*model.Application, error)

	// Delete removes the application and retains a PII-free deletion marker
	// when revision matches.
	Delete(ctx context.Context, uid uuid.UUID, revision int64) (*model.ApplicationDeletion, error)

	// GetForUpdate is Get holding the row until the surrounding transaction
	// ends.
	GetForUpdate(ctx context.Context, uid uuid.UUID) (*model.Application, error)

	// UpdatePayload replaces the intake answers when revision matches.
	UpdatePayload(
		ctx context.Context, uid uuid.UUID, revision int64, payload map[string]any,
	) (*model.Application, error)

	// Transition moves the state when revision matches.
	Transition(
		ctx context.Context, uid uuid.UUID, revision int64, to model.ApplicationState,
	) (*model.Application, error)

	// ListRepairPage returns live applications after the UID cursor.
	ListRepairPage(
		ctx context.Context, after uuid.UUID, limit int,
	) ([]*model.Application, error)

	// ListDeletionPage returns retained deletion markers after the UID cursor.
	ListDeletionPage(
		ctx context.Context, after uuid.UUID, limit int,
	) ([]*model.ApplicationDeletion, error)

	// MarkApplicationNotified sets one notification timestamp to now() where it
	// is still NULL and returns acquired=true when this call was the one that set
	// it. column must be one of:
	//   "notified_submitted_at"
	//   "notified_accepted_at"
	//   "notified_denied_at"
	//
	// A false return means another caller already acquired the claim; it does
	// not prove an email was delivered, because the winning caller may have
	// failed after setting the timestamp.
	MarkApplicationNotified(ctx context.Context, uid uuid.UUID, column string) (acquired bool, err error)
}

// UnitOfWork runs a function against repositories bound to one transaction, so
// an item change and its activity entry commit together or not at all.
type UnitOfWork interface {
	Do(ctx context.Context, fn func(Tx) error) error
}

// Tx exposes the repositories that share one transaction.
type Tx interface {
	Formations() FormationRepository
	Items() ItemRepository
	Activity() ActivityRepository
	Templates() TemplateRepository
	Applications() ApplicationRepository
}

// ProjectReader reads the project facts this service needs and never stores.
// Backed by NATS request/reply to the owning service, so no token travels on
// the wire.
type ProjectReader interface {
	// GetSettings returns the announcement date, writers and auditors from
	// the project's settings.
	GetSettings(ctx context.Context, projectUID string) (*ProjectSettings, error)

	// ListFormingProjects returns the projects in a formation sub-stage, plus
	// any project named in alsoUIDs whatever stage it is at now.
	//
	// The second half is what makes the sweep able to finish what it started.
	// A checklist is completed when its project goes Active and frozen when it
	// is archived, and both of those stages are, by definition, not formation
	// stages — so a forming-only list drops exactly the projects whose
	// lifecycle still needs moving, and those two transitions could never run
	// in a deployed pod. The caller passes the projects it holds a checklist
	// for, and gets their current stage back whatever it is.
	ListFormingProjects(ctx context.Context, alsoUIDs []string) ([]ProjectRef, error)

	// Slug resolves the project's URL slug, one project per call. Used to
	// build checklist deep links in outbound emails.
	Slug(ctx context.Context, projectUID string) (string, error)

	// GetRef returns one named project's ref, whatever stage it is at.
	//
	// The same answer ListFormingProjects gives, for one project asked for by
	// name. It exists because the two have different callers with different
	// budgets: the sweep is about every forming project at once and runs on a
	// ticker, while a write path knows exactly which project changed and is
	// paying for the lookup while somebody waits for something else.
	//
	// Asking ListFormingProjects for one project is not the same request. It
	// carries the formation stages as well, which is what makes the owning
	// service walk its whole store, so a single item write would have cost a
	// full catalogue read to learn about one project.
	//
	// A project that does not exist is ErrNotFound rather than a zero ref. A
	// caller building an indexed document from a zero ref would publish a
	// document with no slug and no stage, which is worse than publishing
	// nothing: it overwrites the correct values a previous publish established.
	GetRef(ctx context.Context, projectUID string) (ProjectRef, error)

	// Name resolves the project's display name, one project per call.
	//
	// TODO: fold this into the list reply. The queue needs a name for every row
	// it renders, and the list reply carries uid, slug, is_foundation,
	// parent_uid and stage — everything but the one field the page displays. So
	// a queue of N rows costs N of these lookups on top of the one list request,
	// which is the per-row round trip that unioning the list filters existed to
	// avoid in the first place. Adding name to the list reply is a
	// project-service change, so it is a separate PR there; this is here to
	// unblock the projection without waiting on it.
	//
	// The fan-out is deliberately left serial in the meantime. This is resolved
	// at publish time on the reconcile ticker, never on a read path — the queue
	// screen is one search against the index and never reaches this service — so
	// the cost is sweep duration over the projects being formed, not latency on
	// anybody's page. Folding the name into the list reply removes the fan-out
	// outright, which is why it is that rather than concurrency here.
	Name(ctx context.Context, projectUID string) (string, error)
}

// Subscriber delivers messages published by other services to a handler.
//
// The counterpart to ProjectReader: that one asks and waits, this one is told.
// Both exist because the two answer different questions — the read is how the
// sweep finds out what is true now, and the subscription is how the service
// finds out sooner that something changed.
//
// Nothing here is required for correctness, and the interface is deliberately
// too thin to promise otherwise. There is no acknowledgement, no redelivery and
// no replay, so a handler that fails has no way to ask for the message again and
// a service that is not running receives nothing. Whatever consumes this must be
// an accelerator behind something that establishes the same outcome on its own.
type Subscriber interface {
	// Subscribe delivers messages on subject to handler, sharing the work with
	// the other members of queue so that exactly one of them handles each
	// message.
	//
	// The queue name scopes the sharing to this service. Other services
	// consuming the same subject use their own name and receive their own copy,
	// which is what lets one replica per service handle an event while every
	// interested service still sees it.
	//
	// The returned function stops delivery and waits for the handler to finish.
	// Waiting is the point: a handler is inside a database transaction, and
	// tearing it down mid-flight during shutdown would abort work that had
	// already been decided on.
	// The handler receives the message's own context, which continues the
	// publisher's trace rather than starting a new one, and derives from the
	// context given here — so a caller wanting handlers to outlive its own
	// cancellation passes one that does.
	Subscribe(
		ctx context.Context, subject, queue string, handler func(ctx context.Context, data []byte),
	) (stop func(), err error)
}

// IndexerPublisher publishes a checklist's search projection.
//
// The queue screen is one access-filtered search against this projection and
// nothing else — no per-row request, no fan-out — so what is not published here
// cannot be shown there. That is the whole reason the interface exists at this
// layer: the projection is a product decision about what staff may see, and it
// should be reviewable without reading a NATS client.
//
// Publishing is best-effort by design. Postgres is the source of truth, the
// projection is derived, and the reconcile republishes on every sweep, so a
// failed publish is repaired by the next one. A caller must therefore never
// fail a user's write because this failed.
//
// How long that repair takes is a deployment decision rather than a property of
// this interface, and it is getting longer: the sweep is moving to a daily
// cadence, so "the next sweep fixes it" means within a day rather than within
// fifteen minutes. Best-effort is still the right trade for a derived document,
// but the window is now wide enough that an operator-run repair exists
// alongside it rather than as a theoretical escape hatch.
type IndexerPublisher interface {
	// PublishFormation upserts one checklist's projection.
	PublishFormation(ctx context.Context, doc *FormationProjection) error

	// DeleteFormation removes one checklist's projection from the index.
	//
	// Keyed on the formation UID because that is the document's identity — the
	// same value PublishFormation sends as the object ID.
	//
	// Separate from PublishFormation rather than an action argument on it. The
	// upsert has no legitimate reason to ever delete, and a shared entry point
	// would put "which action?" on a path that publishes on every sweep for
	// every project.
	//
	// There is deliberately no caller in the sweep. A checklist is never
	// deleted, so the only way its row is orphaned is the project behind it
	// disappearing — which the sweep cannot observe, because it lists forming
	// projects and a project that is gone is not in any list. Removal is
	// therefore an operator-run repair, and this exists for that job to call.
	DeleteFormation(ctx context.Context, formationUID string) error

	// PublishItem upserts one checklist item's own projection, separate from
	// the checklist projection PublishFormation sends for the same sweep.
	//
	// Same best-effort contract as PublishFormation: Postgres is the source of
	// truth, the reconcile republishes every item on every sweep, and a failed
	// publish is repaired by the next one rather than retried here.
	PublishItem(ctx context.Context, doc *ItemProjection) error

	// PublishItems upserts every item on one checklist in a single round trip.
	//
	// Exists so a checklist with N items costs one NATS flush per sweep tick
	// rather than N: PublishItem flushes on every call, and the reconcile
	// sweep calls it once per item, per project, on every tick. A caller with
	// one document should still use PublishItem; this is for the sweep's own
	// loop, which already has every item in hand.
	PublishItems(ctx context.Context, docs []*ItemProjection) error

	// DeleteItem removes one item's projection from the index.
	//
	// Keyed on the item UID, mirroring DeleteFormation exactly. There is no
	// caller for this in the sweep, for the same reason DeleteFormation has
	// none: an item is never deleted independently of its checklist in the
	// current domain model, and the checklist itself has no delete operation
	// today (FormationRepository has no Delete). This exists as the same
	// operator-run repair DeleteFormation already is.
	DeleteItem(ctx context.Context, itemUID string) error

	// PublishApplication upserts one application's projection.
	//
	// The application repair lane republishes this independently of project
	// reconciliation.
	PublishApplication(ctx context.Context, doc *ApplicationProjection) error

	// DeleteApplication removes one application's projection from the index.
	DeleteApplication(ctx context.Context, applicationUID string) error
}

// ApplicationProjectionValidator checks the exact private index envelope
// without publishing it.
type ApplicationProjectionValidator interface {
	ValidateApplication(doc *ApplicationProjection) error
}

// ApplicationProjection is one application as the search index holds it.
//
// Deliberately not a variant of FormationProjection. That document is built
// from a project UID, carries the project's name, slug, stage and ancestry,
// and declares its access check against `project:<uid>`. An application has
// none of those, and the staff queue must not be narrowed by where in the
// project tree a reader navigated from — the queue is a navigation location,
// not a scoping boundary. Reusing the checklist's shape is the natural move
// and it is the one that breaks this.
type ApplicationProjection struct {
	// ApplicationUID is the document's identity, the FGA object id, and the
	// primary key of the row it came from — one value, three uses, so nothing
	// has to be correlated to delete or re-read it.
	ApplicationUID string

	State    string
	Revision int64

	// The submitter, carried so the queue can render a row without a second
	// lookup. Email is PII, which is why the relation guarding this document
	// must resolve through the subject rather than a wildcard.
	SubmitterUsername string
	SubmitterName     string
	SubmitterEmail    string

	// ProjectName is the proposed project's name, read out of the intake
	// answers and copied out for name search and queue rendering.
	ProjectName string

	// Payload and TargetParentUID are private review details. They are indexed
	// so the relation-checked query result can drive review and prefill the
	// staff project-create handoff without a second read API.
	Payload         map[string]any
	TargetParentUID *string

	CreatedAt string
	UpdatedAt string

	// AccessRelation is what a caller must hold on the application to read
	// this document. Carried rather than chosen by the publisher, for the
	// same reason the other two projections carry it, and refused when empty
	// rather than defaulted — a document indexed with no access check is
	// readable by everyone, and nothing downstream would report it.
	AccessRelation string
}

// AccessPublisher writes the access grants on objects this service owns.
//
// The service's first outbound access path: until applications, it published
// search projections and nothing else, because a checklist's grants come from
// its project and another service maintains those. An application has no
// project, so nobody else can grant anything on it.
type AccessPublisher interface {
	// PublishApplicationAccess sets the relations on one application.
	//
	// A full sync, not a patch. Any relation the message does not carry is
	// removed, so every caller sends the complete set rather than the part it
	// changed.
	PublishApplicationAccess(ctx context.Context, access ApplicationAccess) error

	// DeleteApplicationAccess removes the publisher-managed grants on one
	// application. fga-sync preserves team subjects on the non-global
	// formation_team relation, so the formation team's standing survives.
	DeleteApplicationAccess(ctx context.Context, applicationUID string) error
}

// ApplicationAccess is the complete grant set on one application.
//
// Complete is the operative word: the update is a full sync, so a field left
// empty here is a relation revoked there.
type ApplicationAccess struct {
	ApplicationUID string

	// SubmitterUsername receives the relation that lets the applicant read,
	// revise, withdraw and delete what they filed. It is the only reason they
	// can see it at all: they hold nothing on any project, and the create
	// carried no credential of theirs.
	SubmitterUsername string

	// FormationTeam is the team whose members review applications, granted as
	// a team reference rather than per member, so membership changes need no
	// republish of every application.
	FormationTeam string
}

// ItemProjection is one row's worth of the Pending Actions surface: a single
// checklist item, indexed on its own so a query can filter across every
// formation an assignee holds work in, without listing projects first.
//
// Distinct from FormationProjection, which stays the Formations queue's own
// row. Nothing here changes what that document carries or how it is built.
type ItemProjection struct {
	// ItemUID identifies the document. Distinct from FormationUID, which
	// names the checklist this item belongs to, not the item itself.
	ItemUID      string
	FormationUID string
	ProjectUID   string

	// ProjectName and ProjectSlug are the same project facts the checklist
	// projection already carries (FormationProjection.ProjectName/ProjectSlug),
	// copied onto the item so a Pending Actions row can render its project
	// badge from this document alone — the one query this feature exists to
	// make sufficient cannot also require a project lookup per row.
	ProjectName string
	ProjectSlug string

	// Lifecycle is the owning checklist's, carried per item. A non-live
	// checklist refuses every write (Lifecycle.Mutable), so an item it left
	// at a non-terminal status can never reach done or skipped — status
	// alone never narrows it away.
	Lifecycle string

	// ItemKey is stable across template versions. Not the document's
	// identity (that is ItemUID), but useful for debugging a specific
	// template row across formations.
	ItemKey string

	// Row content, copied from the Item this projection was built from.
	Title string
	// StatusSource says whether Status was set by hand or by a platform
	// check ("manual" | "platform"), mirroring the checklist read's own
	// field of the same name. A consumer needs it to tell a manual/link/
	// request row from one where the row's action is display-only.
	StatusSource string
	Status       string
	Gate         bool

	// RequiresWriter says whether the item's work creates something inside
	// LFX that its assignee could only create while holding writer on the
	// project — a mailing list, a committee, meeting registrations. It
	// drives the prompt to elevate an assignee's access at assignment. No
	// permission check reads it: what a caller may do to the item itself is
	// the same for every item and is decided by the gateway rules.
	RequiresWriter bool

	DueDate    string // ISO date; empty when unset.
	OwnerTeam  string // Empty when unset.
	ActionLink string // Empty when unset.
	SubItems   []ItemProjectionSubItem

	// Assignee is the sole attribute the Pending Actions query filters on.
	// Empty when the item is unassigned — never published as an empty-string
	// tag; see PublishItem.
	Assignee string

	// AccessRelation is the relation a caller must hold on the project to
	// read this document. Carried on the projection rather than chosen by the
	// publisher, for the same reason FormationProjection.AccessRelation is:
	// the decision belongs in the domain layer, and PublishItem refuses a
	// document that does not set it.
	AccessRelation string
}

// ItemProjectionSubItem is the nested, display-only sub-item summary an
// ItemProjection carries so a Pending Actions row can render its "N of M"
// progress line without a second read against the checklist.
type ItemProjectionSubItem struct {
	Key    string
	Title  string
	Status string
}

// FormationProjection is one row of the Formations queue.
//
// Everything here is either owned by this service or read fresh from the
// project service on the sweep that publishes it. None of the project-owned
// fields are stored in this service's database: a copy that outlives its source
// is a second truth that drifts, and the sweep that refreshes this is the same
// one that would have had to invalidate a cache.
type FormationProjection struct {
	// FormationUID identifies the document. The project UID would have done
	// equally well, since the relationship is one-to-one, but keying on the
	// checklist keeps the document's identity owned by this service.
	FormationUID string
	ProjectUID   string

	// Project facts, read fresh on each sweep and never stored here.
	ProjectName      string
	ProjectSlug      string
	IsFoundation     bool
	ParentUID        string
	SubStage         string
	AnnouncementDate string

	// AncestorUIDs is the project and every project above it, nearest first,
	// ending at the platform root. It is what lets the queue scope to a
	// foundation at any depth instead of one level: the publisher emits the
	// whole chain as parent references, so a term match on any ancestor
	// resolves the row.
	//
	// It includes the project's own UID, so scoping to a foundation returns
	// that foundation's own row alongside its descendants.
	//
	// Resolved on the sweep that publishes it and never stored, like every
	// other project fact here. A chain that outlived its source would survive
	// a reparenting and silently scope the row to a foundation it has left,
	// which is worse than not scoping it at all — the query would look like it
	// worked.
	//
	// Shorter than the true parentage when resolution ran out of road. See
	// Projector.ancestorChain for where a walk stops, and PublishPosture for
	// which of those stops is worth withholding a publish over.
	AncestorUIDs []string

	// Lifecycle is carried so the queue can tell a live checklist from one that
	// completed or froze, rather than inferring it from the stage.
	Lifecycle string

	// GatesCleared is the gates-only half of readiness: every gating item done,
	// and at least one gating item exists. It deliberately excludes the
	// announcement date, which travels beside it — see the projection builder
	// for why the two halves are published separately.
	GatesCleared bool

	// IsActivating is full readiness: GatesCleared and an announcement date set.
	IsActivating bool

	// The five progress counts, sent as fields so the search can sort on them.
	NotStarted int
	InProgress int
	Blocked    int
	Done       int
	Skipped    int

	// BlockedItemTitles is the Blocking column. Titles only — naming the person
	// on a blocked item would put an assignment in a document read by everyone
	// holding the project's audit relation.
	BlockedItemTitles []string

	// StalledCount is the number of assigned, non-terminal items that have gone
	// quiet by the service's stalled definition (see stalledCount in
	// projection.go). Nil means no items are assigned at all — distinct from a
	// pointer to zero, which means "assigned items exist but none are stalled".
	// The two are different: nil suppresses the cell entirely on the queue
	// ("nothing to chase"), while zero is a meaningful "all assigned work is on
	// track". Only non-nil when at least one assigned item is present.
	StalledCount *int

	// Assignees is what the "Mine" filter matches on.
	Assignees []string

	// AccessRelation is the relation a caller must hold on the project to read
	// this row.
	//
	// Carried on the document rather than chosen by the publisher, so the
	// decision sits in the domain layer beside the fields it protects and is
	// reviewable without reading a NATS client. The publisher refuses a document
	// that does not set it: a missing relation is not a default to fill in.
	AccessRelation string
}

// ProjectSettings is the subset of a project's settings this service reads.
type ProjectSettings struct {
	ProjectUID       string
	AnnouncementDate *string
	Writers          []string
	Auditors         []string
	// UserEmails maps each username in Writers and Auditors to the email
	// address the project service carries for them. Populated from the
	// settings reply when the field is present; absent entries mean the
	// service returned no email for that user.
	UserEmails map[string]string
	// UserNames maps each username in Writers and Auditors to the display
	// name the project service carries for them. Absent entries mean the
	// service returned no name for that user; callers must fall back to the
	// username in that case.
	UserNames map[string]string
}

// ProjectRef identifies a project and the facts template selection needs.
type ProjectRef struct {
	UID          string
	Slug         string
	IsFoundation bool
	ParentUID    string
	SubStage     string
}

// ResourceChecker answers a platform check by asking the shared read layer
// what a project has, as this service's own identity rather than as the caller
// — a sweep has no caller to borrow a token from.
type ResourceChecker interface {
	// Count reports how many resources of the given type the project has,
	// and a reference to one of them when the check resolves.
	Count(ctx context.Context, projectUID, resourceType string) (int, *model.ResolvedRef, error)
}

// Publisher emits messages for the indexer and for other services.
type Publisher interface {
	Publish(ctx context.Context, subject string, payload []byte) error
}
