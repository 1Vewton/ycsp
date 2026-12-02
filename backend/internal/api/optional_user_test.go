package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/1Vewton/ycsp/backend/internal/session"
	"github.com/1Vewton/ycsp/backend/internal/testutil"
	"github.com/1Vewton/ycsp/backend/internal/users"
)

func TestOptionalUserIDTreatsAStaleSessionAsAnonymous(t *testing.T) {
	database := testutil.OpenDatabase(t)
	sessions := session.NewMemoryStore()
	handlers := newAuthHandlers(AuthOptions{
		Users:    users.New(database),
		Sessions: sessions,
	})

	sessionID, err := sessions.Create(context.Background(), 999, time.Hour)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	request := httptest.NewRequest(http.MethodPost, "/api/tasks", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sessionID})
	writer := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(writer)
	context.Request = request

	if userID := handlers.optionalUserID(context); userID != nil {
		t.Errorf("userID = %v, want nil for a missing user", userID)
	}
}
