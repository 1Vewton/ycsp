package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/1Vewton/ycsp/backend/internal/codes"
)

func TestOversizedRequestBodyIsRejected(t *testing.T) {
	router, _ := newAuthRouter(t)
	body := `{"display_name":"` + strings.Repeat("a", 16*1024) + `","password":"ycsp2026!"}`

	recorder, payload := performAuthRequest(
		t, router, http.MethodPost, "/api/users", body, nil,
	)

	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusRequestEntityTooLarge)
	}
	if payload["code"] != codes.RequestBodyTooLarge {
		t.Errorf("code = %v, want %q", payload["code"], codes.RequestBodyTooLarge)
	}
}

func TestChunkedOversizedRequestBodyIsRejected(t *testing.T) {
	router, _ := newAuthRouter(t)
	body := `{"display_name":"` + strings.Repeat("a", 16*1024) + `","password":"ycsp2026!"}`

	request := httptest.NewRequest(http.MethodPost, "/api/users", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	// 模拟分块传输：没有可用的 Content-Length，只能等读取时发现超限。
	request.ContentLength = -1

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusRequestEntityTooLarge)
	}
	var payload map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("response is not JSON: %v", err)
	}
	if payload["code"] != codes.RequestBodyTooLarge {
		t.Errorf("code = %v, want %q", payload["code"], codes.RequestBodyTooLarge)
	}
}
