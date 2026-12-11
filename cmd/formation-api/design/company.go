// Copyright The Linux Foundation and each contributor to LFX.
// SPDX-License-Identifier: MIT

package design

import "goa.design/goa/v3/dsl"

// Formation companies: the project is the deal, and a company is a prospect on
// it. These routes store only what no other service holds (hand-added
// companies, the team's tier/contact/notes, member requests, quote status and
// the per-project quote switch). Everything else a reader shows per company is
// derived elsewhere.
//
// Access is decided in two places and nowhere else. The gateway admits team
// routes on membership of the formation team and requester routes on being
// authenticated at all. Which requests a requester may touch is decided in the
// service from the caller's token. There is no OpenFGA type behind any of this
// in v1; see docs/company-contract.md.

// CompanyError is the error shape for the company routes. The reason is what a
// client switches on.
var CompanyError = dsl.Type("CompanyError", func() {
	dsl.ErrorName("name", dsl.String, "Which declared error this is — matches the Error() name. Transport dispatch only; switch on reason, not this.")
	dsl.Attribute("code", dsl.String, "HTTP status code", func() { dsl.Example("409") })
	dsl.Attribute("message", dsl.String, "Human-readable message")
	dsl.Attribute("reason", dsl.String, "Machine-readable; switch on this, not on status.", func() {
		dsl.Enum(
			"not_found",
			"version_mismatch",
			"company_uid_invalid",
			"request_uid_invalid",
			"org_name_required",
			"field_too_long",
			"contact_email_invalid",
			"origin_invalid",
			"quote_status_invalid",
			"company_duplicate",
			"company_not_hand_added",
			"request_duplicate",
			"request_not_pending",
			"project_not_in_formation",
			"not_request_owner",
			"principal_required",
		)
	})
	dsl.Required("name", "code", "message", "reason")
})

func companyErrors() {
	dsl.Error("BadRequest", CompanyError, "The payload or a path value is invalid")
	dsl.Error("Forbidden", CompanyError, "The caller may not act on this resource")
	dsl.Error("NotFound", CompanyError, "No such company or request on this project")
	dsl.Error("Conflict", CompanyError, "A duplicate, or a state that forbids the change")
	dsl.Error("VersionMismatch", CompanyError, "If-Match did not match the current revision")
	dsl.Error("Unauthorized", UnauthorizedError, "Missing, expired, or malformed bearer token")
}

func companyErrorResponses() {
	dsl.Response("BadRequest", dsl.StatusBadRequest)
	dsl.Response("Forbidden", dsl.StatusForbidden)
	dsl.Response("NotFound", dsl.StatusNotFound)
	dsl.Response("Conflict", dsl.StatusConflict)
	dsl.Response("VersionMismatch", dsl.StatusPreconditionFailed)
	dsl.Response("Unauthorized", dsl.StatusUnauthorized)
}

func projectUIDAttribute() {
	dsl.Attribute("project_uid", dsl.String, "The project the company is on.")
}

// uidAttribute carries no format or enum validation, here or on any payload
// field below. Goa's generated decoders would answer a violation with their own
// generic 400 body, which lacks the code and reason a client of CompanyError
// expects. Every such check lives in the service instead, so a refusal is always
// a declared CompanyError with a reason.
func uidAttribute(what string) {
	dsl.Attribute("uid", dsl.String, "The "+what+"'s unique identifier (a UUID).")
}

func ifMatchAttribute() {
	dsl.Attribute("if_match", dsl.Int64, "Must equal the current revision.")
}

func companyETagAttribute() {
	dsl.Attribute("etag", dsl.String, "The new revision. Send as If-Match on the next write.", func() {
		dsl.Example("2")
	})
}

// companyEditableFields are the fields a team member may set on a company.
// The contact email is PII and is accepted and returned on team routes only.
func companyEditableFields() {
	dsl.Attribute("org_name", dsl.String, "The company's name. Required, at most 200 characters.")
	dsl.Attribute("account_id", dsl.String, "Salesforce account id, when known. At most 64 characters.")
	dsl.Attribute("org_id", dsl.String, "CDP organization id, when known. At most 64 characters.")
	dsl.Attribute("tier", dsl.String, "Planned tier, at most 100 characters. Free text until the formation team settles the vocabulary.")
	dsl.Attribute("main_contact_name", dsl.String, "The main contact's name, at most 200 characters.")
	dsl.Attribute("main_contact_email", dsl.String, "The main contact's email address, at most 254 characters. PII.")
	dsl.Attribute("notes", dsl.String, "Free-text notes, at most 5000 characters.")
}

// FormationCompany is one company on a project, as the formation team sees it.
var FormationCompany = dsl.ResultType("application/vnd.formation.company+json", "FormationCompany", func() {
	dsl.Attribute("uid", dsl.String)
	dsl.Attribute("project_uid", dsl.String)
	dsl.Attribute("origin", dsl.String, "How the row came to exist. Only added companies can be deleted.", func() {
		dsl.Enum("added", "requested", "annotated")
	})
	dsl.Attribute("revision", dsl.Int64, "Echo as If-Match on every mutation.")
	dsl.Attribute("created_by", dsl.String)
	dsl.Attribute("created_at", dsl.String, func() { dsl.Format(dsl.FormatDateTime) })
	dsl.Attribute("updated_at", dsl.String, func() { dsl.Format(dsl.FormatDateTime) })
	companyEditableFields()
	dsl.Required("uid", "project_uid", "org_name", "origin", "revision", "created_by", "created_at", "updated_at")
})

// FormationCompanyList is every company on a project.
var FormationCompanyList = dsl.ResultType("application/vnd.formation.company.list+json", "FormationCompanyList", func() {
	dsl.Attribute("companies", dsl.ArrayOf(FormationCompany))
	dsl.Required("companies")
})

// FormationCompanyResult carries a company and its revision as an ETag.
var FormationCompanyResult = dsl.ResultType("application/vnd.formation.company.result+json", "FormationCompanyResult", func() {
	dsl.Attribute("company", FormationCompany)
	companyETagAttribute()
	dsl.Required("company")
})

// FormationCompanyRequest is a member company's request to join a formation.
// It carries no contact email, so the requester's own routes can return it.
var FormationCompanyRequest = dsl.ResultType("application/vnd.formation.company.request+json", "FormationCompanyRequest", func() {
	dsl.Attribute("uid", dsl.String)
	dsl.Attribute("project_uid", dsl.String)
	dsl.Attribute("org_name", dsl.String)
	dsl.Attribute("account_id", dsl.String)
	dsl.Attribute("org_id", dsl.String)
	dsl.Attribute("requested_by", dsl.String, "Username from the requester's token.")
	dsl.Attribute("message", dsl.String)
	dsl.Attribute("status", dsl.String, func() {
		dsl.Enum("pending", "accepted", "declined", "withdrawn")
	})
	dsl.Attribute("decided_by", dsl.String, "Who accepted or declined. Present on team routes only; a withdrawal records the requester.")
	dsl.Attribute("decided_at", dsl.String, func() { dsl.Format(dsl.FormatDateTime) })
	dsl.Attribute("company_uid", dsl.String, "The company this request was linked to on accept.")
	dsl.Attribute("revision", dsl.Int64, "Echo as If-Match on every mutation.")
	dsl.Attribute("created_at", dsl.String, func() { dsl.Format(dsl.FormatDateTime) })
	dsl.Attribute("updated_at", dsl.String, func() { dsl.Format(dsl.FormatDateTime) })
	dsl.Required("uid", "project_uid", "org_name", "requested_by", "status", "revision", "created_at", "updated_at")
})

// FormationCompanyRequestList is a list of requests.
var FormationCompanyRequestList = dsl.ResultType("application/vnd.formation.company.request.list+json", "FormationCompanyRequestList", func() {
	dsl.Attribute("requests", dsl.ArrayOf(FormationCompanyRequest))
	dsl.Required("requests")
})

// FormationCompanyRequestResult carries a request and its revision as an ETag.
var FormationCompanyRequestResult = dsl.ResultType("application/vnd.formation.company.request.result+json", "FormationCompanyRequestResult", func() {
	dsl.Attribute("request", FormationCompanyRequest)
	companyETagAttribute()
	dsl.Required("request")
})

// FormationCompanyQuote is a company's quote status.
var FormationCompanyQuote = dsl.ResultType("application/vnd.formation.company.quote+json", "FormationCompanyQuote", func() {
	dsl.Attribute("company_uid", dsl.String)
	dsl.Attribute("status", dsl.String, func() {
		dsl.Enum("not_requested", "requested", "in_review", "approved")
	})
	dsl.Attribute("quote_text", dsl.String)
	dsl.Attribute("approved_by", dsl.String)
	dsl.Attribute("approved_at", dsl.String, func() { dsl.Format(dsl.FormatDateTime) })
	dsl.Attribute("revision", dsl.Int64, "0 until the first write. Send as If-Match; 0 creates.")
	dsl.Attribute("updated_at", dsl.String, func() { dsl.Format(dsl.FormatDateTime) })
	dsl.Required("company_uid", "status", "revision")
})

// FormationCompanyQuoteResult carries a quote and its revision as an ETag.
var FormationCompanyQuoteResult = dsl.ResultType("application/vnd.formation.company.quote.result+json", "FormationCompanyQuoteResult", func() {
	dsl.Attribute("quote", FormationCompanyQuote)
	companyETagAttribute()
	dsl.Required("quote")
})

// FormationCompanySettings is the per-project company switch.
var FormationCompanySettings = dsl.ResultType("application/vnd.formation.company.settings+json", "FormationCompanySettings", func() {
	dsl.Attribute("project_uid", dsl.String)
	dsl.Attribute("quotes_enabled", dsl.Boolean, "Whether the quote workflow is on for this project. Defaults to true.")
	dsl.Attribute("revision", dsl.Int64, "0 until the first write. Send as If-Match; 0 creates.")
	dsl.Attribute("updated_at", dsl.String, func() { dsl.Format(dsl.FormatDateTime) })
	dsl.Required("project_uid", "quotes_enabled", "revision")
})

// FormationCompanySettingsResult carries settings and their revision as an ETag.
var FormationCompanySettingsResult = dsl.ResultType("application/vnd.formation.company.settings.result+json", "FormationCompanySettingsResult", func() {
	dsl.Attribute("settings", FormationCompanySettings)
	companyETagAttribute()
	dsl.Required("settings")
})

var _ = dsl.Service("lfx_v2_formation_service", func() {
	// Team routes: guarded at the gateway on the formation team's membership.

	dsl.Method("list_companies", func() {
		dsl.Description("List the companies on a project. Formation team only.")
		dsl.Security(JWTAuth)
		dsl.Payload(func() {
			BearerTokenAttribute()
			VersionAttribute()
			projectUIDAttribute()
			dsl.Required("version", "project_uid")
		})
		dsl.Result(FormationCompanyList)
		companyErrors()
		dsl.HTTP(func() {
			dsl.GET("/formations/{project_uid}/companies")
			dsl.Param("version:v")
			dsl.Header("bearer_token:Authorization")
			dsl.Response(dsl.StatusOK)
			companyErrorResponses()
		})
	})

	dsl.Method("create_company", func() {
		dsl.Description("Add a company to a project, usually with no contact yet. origin is added " +
			"(a company the team found) or annotated (a company Self Serve found automatically that " +
			"the team is adding a note, tier or contact to). Formation team only.")
		dsl.Security(JWTAuth)
		dsl.Payload(func() {
			BearerTokenAttribute()
			VersionAttribute()
			projectUIDAttribute()
			dsl.Attribute("origin", dsl.String, "added (default) or annotated. requested is set only by accepting a request.")
			companyEditableFields()
			dsl.Required("version", "project_uid", "org_name")
		})
		dsl.Result(FormationCompanyResult)
		companyErrors()
		dsl.HTTP(func() {
			dsl.POST("/formations/{project_uid}/companies")
			dsl.Param("version:v")
			dsl.Header("bearer_token:Authorization")
			dsl.Response(dsl.StatusCreated, func() {
				dsl.Body("company")
				dsl.Header("etag:ETag")
			})
			companyErrorResponses()
		})
	})

	dsl.Method("get_company", func() {
		dsl.Description("Read one company. Formation team only.")
		dsl.Security(JWTAuth)
		dsl.Payload(func() {
			BearerTokenAttribute()
			VersionAttribute()
			projectUIDAttribute()
			uidAttribute("company")
			dsl.Required("version", "project_uid", "uid")
		})
		dsl.Result(FormationCompanyResult)
		companyErrors()
		dsl.HTTP(func() {
			dsl.GET("/formations/{project_uid}/companies/{uid}")
			dsl.Param("version:v")
			dsl.Header("bearer_token:Authorization")
			dsl.Response(dsl.StatusOK, func() {
				dsl.Body("company")
				dsl.Header("etag:ETag")
			})
			companyErrorResponses()
		})
	})

	dsl.Method("update_company", func() {
		dsl.Description("Replace a company's editable fields. A replacement, not a merge: omitting " +
			"a field clears it. Formation team only.")
		dsl.Security(JWTAuth)
		dsl.Payload(func() {
			BearerTokenAttribute()
			VersionAttribute()
			projectUIDAttribute()
			uidAttribute("company")
			ifMatchAttribute()
			companyEditableFields()
			dsl.Required("version", "project_uid", "uid", "if_match", "org_name")
		})
		dsl.Result(FormationCompanyResult)
		companyErrors()
		dsl.HTTP(func() {
			dsl.PUT("/formations/{project_uid}/companies/{uid}")
			dsl.Param("version:v")
			dsl.Header("bearer_token:Authorization")
			dsl.Header("if_match:If-Match")
			dsl.Response(dsl.StatusOK, func() {
				dsl.Body("company")
				dsl.Header("etag:ETag")
			})
			companyErrorResponses()
		})
	})

	dsl.Method("delete_company", func() {
		dsl.Description("Delete a company the team added by hand (origin added). Any other origin is a 409. " +
			"Formation team only.")
		dsl.Security(JWTAuth)
		dsl.Payload(func() {
			BearerTokenAttribute()
			VersionAttribute()
			projectUIDAttribute()
			uidAttribute("company")
			ifMatchAttribute()
			dsl.Required("version", "project_uid", "uid", "if_match")
		})
		companyErrors()
		dsl.HTTP(func() {
			dsl.DELETE("/formations/{project_uid}/companies/{uid}")
			dsl.Param("version:v")
			dsl.Header("bearer_token:Authorization")
			dsl.Header("if_match:If-Match")
			dsl.Response(dsl.StatusNoContent)
			companyErrorResponses()
		})
	})

	dsl.Method("list_company_requests", func() {
		dsl.Description("List every member request on a project. Formation team only.")
		dsl.Security(JWTAuth)
		dsl.Payload(func() {
			BearerTokenAttribute()
			VersionAttribute()
			projectUIDAttribute()
			dsl.Required("version", "project_uid")
		})
		dsl.Result(FormationCompanyRequestList)
		companyErrors()
		dsl.HTTP(func() {
			dsl.GET("/formations/{project_uid}/company-requests")
			dsl.Param("version:v")
			dsl.Header("bearer_token:Authorization")
			dsl.Response(dsl.StatusOK)
			companyErrorResponses()
		})
	})

	dsl.Method("accept_company_request", func() {
		dsl.Description("Accept a pending request. Links it to the project's matching company, or " +
			"creates one with origin requested when none matches. Formation team only.")
		dsl.Security(JWTAuth)
		dsl.Payload(func() {
			BearerTokenAttribute()
			VersionAttribute()
			projectUIDAttribute()
			uidAttribute("request")
			ifMatchAttribute()
			dsl.Required("version", "project_uid", "uid", "if_match")
		})
		dsl.Result(FormationCompanyRequestResult)
		companyErrors()
		dsl.HTTP(func() {
			dsl.POST("/formations/{project_uid}/company-requests/{uid}/accept")
			dsl.Param("version:v")
			dsl.Header("bearer_token:Authorization")
			dsl.Header("if_match:If-Match")
			dsl.Response(dsl.StatusOK, func() {
				dsl.Body("request")
				dsl.Header("etag:ETag")
			})
			companyErrorResponses()
		})
	})

	dsl.Method("decline_company_request", func() {
		dsl.Description("Decline a pending request, recording who and when. Formation team only.")
		dsl.Security(JWTAuth)
		dsl.Payload(func() {
			BearerTokenAttribute()
			VersionAttribute()
			projectUIDAttribute()
			uidAttribute("request")
			ifMatchAttribute()
			dsl.Required("version", "project_uid", "uid", "if_match")
		})
		dsl.Result(FormationCompanyRequestResult)
		companyErrors()
		dsl.HTTP(func() {
			dsl.POST("/formations/{project_uid}/company-requests/{uid}/decline")
			dsl.Param("version:v")
			dsl.Header("bearer_token:Authorization")
			dsl.Header("if_match:If-Match")
			dsl.Response(dsl.StatusOK, func() {
				dsl.Body("request")
				dsl.Header("etag:ETag")
			})
			companyErrorResponses()
		})
	})

	dsl.Method("get_company_quote", func() {
		dsl.Description("Read a company's quote status. A company with no quote row reads as " +
			"not_requested at revision 0. Formation team only.")
		dsl.Security(JWTAuth)
		dsl.Payload(func() {
			BearerTokenAttribute()
			VersionAttribute()
			projectUIDAttribute()
			uidAttribute("company")
			dsl.Required("version", "project_uid", "uid")
		})
		dsl.Result(FormationCompanyQuoteResult)
		companyErrors()
		dsl.HTTP(func() {
			dsl.GET("/formations/{project_uid}/companies/{uid}/quote")
			dsl.Param("version:v")
			dsl.Header("bearer_token:Authorization")
			dsl.Response(dsl.StatusOK, func() {
				dsl.Body("quote")
				dsl.Header("etag:ETag")
			})
			companyErrorResponses()
		})
	})

	dsl.Method("put_company_quote", func() {
		dsl.Description("Set a company's quote status and text. Any status to any status. If-Match 0 " +
			"creates the row. Approving records who and when; any other status clears them. Formation " +
			"team only.")
		dsl.Security(JWTAuth)
		dsl.Payload(func() {
			BearerTokenAttribute()
			VersionAttribute()
			projectUIDAttribute()
			uidAttribute("company")
			ifMatchAttribute()
			dsl.Attribute("status", dsl.String, "not_requested, requested, in_review or approved.")
			dsl.Attribute("quote_text", dsl.String, "At most 5000 characters.")
			dsl.Required("version", "project_uid", "uid", "if_match", "status")
		})
		dsl.Result(FormationCompanyQuoteResult)
		companyErrors()
		dsl.HTTP(func() {
			dsl.PUT("/formations/{project_uid}/companies/{uid}/quote")
			dsl.Param("version:v")
			dsl.Header("bearer_token:Authorization")
			dsl.Header("if_match:If-Match")
			dsl.Response(dsl.StatusOK, func() {
				dsl.Body("quote")
				dsl.Header("etag:ETag")
			})
			companyErrorResponses()
		})
	})

	dsl.Method("get_company_settings", func() {
		dsl.Description("Read a project's company settings. A project with no row reads as " +
			"quotes_enabled true at revision 0. Formation team only.")
		dsl.Security(JWTAuth)
		dsl.Payload(func() {
			BearerTokenAttribute()
			VersionAttribute()
			projectUIDAttribute()
			dsl.Required("version", "project_uid")
		})
		dsl.Result(FormationCompanySettingsResult)
		companyErrors()
		dsl.HTTP(func() {
			dsl.GET("/formations/{project_uid}/company-settings")
			dsl.Param("version:v")
			dsl.Header("bearer_token:Authorization")
			dsl.Response(dsl.StatusOK, func() {
				dsl.Body("settings")
				dsl.Header("etag:ETag")
			})
			companyErrorResponses()
		})
	})

	dsl.Method("put_company_settings", func() {
		dsl.Description("Switch the quote workflow on or off for a project. If-Match 0 creates the " +
			"row. Formation team only.")
		dsl.Security(JWTAuth)
		dsl.Payload(func() {
			BearerTokenAttribute()
			VersionAttribute()
			projectUIDAttribute()
			ifMatchAttribute()
			dsl.Attribute("quotes_enabled", dsl.Boolean)
			dsl.Required("version", "project_uid", "if_match", "quotes_enabled")
		})
		dsl.Result(FormationCompanySettingsResult)
		companyErrors()
		dsl.HTTP(func() {
			dsl.PUT("/formations/{project_uid}/company-settings")
			dsl.Param("version:v")
			dsl.Header("bearer_token:Authorization")
			dsl.Header("if_match:If-Match")
			dsl.Response(dsl.StatusOK, func() {
				dsl.Body("settings")
				dsl.Header("etag:ETag")
			})
			companyErrorResponses()
		})
	})

	// Requester routes: authenticated at the gateway and nothing more. Which
	// request belongs to the caller is decided in the service from the token.

	dsl.Method("create_company_request", func() {
		dsl.Description("Ask to join a formation. The requester is the caller; it is never taken from " +
			"the payload. The project must be in a formation stage, and a company may have one " +
			"pending request per project. Whether the company is a Gold or Platinum member is " +
			"checked by Self Serve before this is called.")
		dsl.Security(JWTAuth)
		dsl.Payload(func() {
			BearerTokenAttribute()
			VersionAttribute()
			projectUIDAttribute()
			dsl.Attribute("org_name", dsl.String, "Required, at most 200 characters.")
			dsl.Attribute("account_id", dsl.String, "At most 64 characters.")
			dsl.Attribute("org_id", dsl.String, "At most 64 characters.")
			dsl.Attribute("message", dsl.String, "At most 2000 characters.")
			dsl.Required("version", "project_uid", "org_name")
		})
		dsl.Result(FormationCompanyRequestResult)
		companyErrors()
		dsl.HTTP(func() {
			dsl.POST("/formations/{project_uid}/company-requests")
			dsl.Param("version:v")
			dsl.Header("bearer_token:Authorization")
			dsl.Response(dsl.StatusCreated, func() {
				dsl.Body("request")
				dsl.Header("etag:ETag")
			})
			companyErrorResponses()
		})
	})

	dsl.Method("list_my_company_requests", func() {
		dsl.Description("List the caller's own requests on a project.")
		dsl.Security(JWTAuth)
		dsl.Payload(func() {
			BearerTokenAttribute()
			VersionAttribute()
			projectUIDAttribute()
			dsl.Required("version", "project_uid")
		})
		dsl.Result(FormationCompanyRequestList)
		companyErrors()
		dsl.HTTP(func() {
			dsl.GET("/formations/{project_uid}/company-requests/mine")
			dsl.Param("version:v")
			dsl.Header("bearer_token:Authorization")
			dsl.Response(dsl.StatusOK)
			companyErrorResponses()
		})
	})

	dsl.Method("withdraw_company_request", func() {
		dsl.Description("Withdraw the caller's own pending request. Anyone else's request is a 403.")
		dsl.Security(JWTAuth)
		dsl.Payload(func() {
			BearerTokenAttribute()
			VersionAttribute()
			projectUIDAttribute()
			uidAttribute("request")
			ifMatchAttribute()
			dsl.Required("version", "project_uid", "uid", "if_match")
		})
		dsl.Result(FormationCompanyRequestResult)
		companyErrors()
		dsl.HTTP(func() {
			dsl.POST("/formations/{project_uid}/company-requests/{uid}/withdraw")
			dsl.Param("version:v")
			dsl.Header("bearer_token:Authorization")
			dsl.Header("if_match:If-Match")
			dsl.Response(dsl.StatusOK, func() {
				dsl.Body("request")
				dsl.Header("etag:ETag")
			})
			companyErrorResponses()
		})
	})
})
