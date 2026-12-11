// Copyright The Linux Foundation and each contributor to LFX.
// SPDX-License-Identifier: MIT

package service

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	goahttp "goa.design/goa/v3/http"

	server "github.com/linuxfoundation/lfx-v2-formation-service/gen/http/lfx_v2_formation_service/server"
	svc "github.com/linuxfoundation/lfx-v2-formation-service/gen/lfx_v2_formation_service"
	"github.com/linuxfoundation/lfx-v2-formation-service/internal/infrastructure/mock"
)

// companyHandler serves the generated HTTP layer over the real service, so a
// refusal is observed as a client would see it.
func companyHandler(t *testing.T) http.Handler {
	t.Helper()
	t.Setenv("JWT_AUTH_DISABLED_MOCK_LOCAL_PRINCIPAL", staffPrincipal)
	s := NewService(WithAuth(mock.NewAuthService()), WithCompanies(mock.NewCompanyRepository()))
	mux := goahttp.NewMuxer()
	srv := server.New(svc.NewEndpoints(s), mux, goahttp.RequestDecoder, goahttp.ResponseEncoder, nil, nil)
	server.Mount(mux, srv)
	return mux
}

func do(h http.Handler, method, path, body string, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer x")
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// Validation failures must come back as the declared CompanyError, with a code
// and a reason, not as Goa's generic decoder body that a generated client
// rejects.
func TestCompanyValidationRefusalsOverHTTPAreDeclaredErrors(t *testing.T) {
	h := companyHandler(t)
	for name, tc := range map[string]struct {
		method, path, body, reason string
		headers                    []string
	}{
		"bad email":  {"POST", "/formations/p1/companies?v=1", `{"org_name":"Acme","main_contact_email":"nope"}`, "contact_email_invalid", nil},
		"too long":   {"POST", "/formations/p1/companies?v=1", `{"org_name":"` + strings.Repeat("x", 201) + `"}`, "field_too_long", nil},
		"bad origin": {"POST", "/formations/p1/companies?v=1", `{"org_name":"Acme","origin":"requested"}`, "origin_invalid", nil},
		"bad uid":    {"GET", "/formations/p1/companies/not-a-uuid?v=1", ``, "company_uid_invalid", nil},
		"bad request uid": {"POST", "/formations/p1/company-requests/zzz/accept?v=1", ``, "request_uid_invalid",
			[]string{"If-Match", "1"}},
	} {
		t.Run(name, func(t *testing.T) {
			rec := do(h, tc.method, tc.path, tc.body, tc.headers...)
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			var body map[string]any
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			require.Equal(t, tc.reason, body["reason"], rec.Body.String())
			require.Equal(t, "400", body["code"])
		})
	}
}

// The documented minimal body must work: origin is optional and defaults to
// added, which the generated CLI relied on being applied before validation.
func TestCreateCompanyWithMinimalBodyDefaultsOriginOverHTTP(t *testing.T) {
	rec := do(companyHandler(t), "POST", "/formations/p1/companies?v=1", `{"org_name":"Acme"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.Equal(t, "1", rec.Header().Get("ETag"))
	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, "added", body["origin"])
}
