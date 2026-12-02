package api_test

import (
	"net/http"
	"testing"

	"github.com/1Vewton/ycsp/backend/internal/codes"
)

func TestUnknownRouteUsesTheUnifiedEnvelope(t *testing.T) {
	router, _ := newAuthRouter(t)

	recorder, payload := performAuthRequest(
		t, router, http.MethodGet, "/api/does-not-exist", "", nil,
	)

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", recorder.Code)
	}
	if payload["code"] != codes.EndpointNotFound {
		t.Errorf("code = %v, want %q", payload["code"], codes.EndpointNotFound)
	}
}

func TestMethodNotAllowedUsesTheUnifiedEnvelope(t *testing.T) {
	router, _ := newAuthRouter(t)

	recorder, payload := performAuthRequest(
		t, router, http.MethodGet, "/api/users", "", nil,
	)

	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", recorder.Code)
	}
	if payload["code"] != codes.EndpointNotFound {
		t.Errorf("code = %v, want %q", payload["code"], codes.EndpointNotFound)
	}
}
