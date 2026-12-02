package tasks_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/1Vewton/ycsp/backend/internal/compute"
	"github.com/1Vewton/ycsp/backend/internal/store"
	"github.com/1Vewton/ycsp/backend/internal/tasks"
)

func TestCleanupAnonymousTasksOnlyDeletesOldTerminalAnonymousTasks(t *testing.T) {
	database := openTestDatabase(t)
	now := time.Now().UTC()

	user := store.User{DisplayName: "cleanup-user"}
	if err := database.Create(&user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}

	oldAnonymous := store.PredictionTask{
		Formula: "NaCl", Status: store.TaskStatusSucceeded,
		CreatedAt: now.Add(-48 * time.Hour),
	}
	recentAnonymous := store.PredictionTask{
		Formula: "NaCl", Status: store.TaskStatusSucceeded,
		CreatedAt: now.Add(-time.Hour),
	}
	oldPending := store.PredictionTask{
		Formula: "NaCl", Status: store.TaskStatusPending,
		CreatedAt: now.Add(-48 * time.Hour),
	}
	oldSignedIn := store.PredictionTask{
		Formula: "NaCl", Status: store.TaskStatusSucceeded, UserID: &user.ID,
		CreatedAt: now.Add(-48 * time.Hour),
	}
	for _, task := range []*store.PredictionTask{
		&oldAnonymous, &recentAnonymous, &oldPending, &oldSignedIn,
	} {
		if err := database.Create(task).Error; err != nil {
			t.Fatalf("create task %q: %v", task.Formula, err)
		}
	}

	result := store.StructureResult{
		TaskID: oldAnonymous.ID, Family: store.FamilyIonic, Prototype: "rock_salt",
		CoordinationNumber: 6,
		EdgeAAngstrom:      5.66, EdgeBAngstrom: 5.66, EdgeCAngstrom: 5.66,
		AngleAlphaDegree: 90, AngleBetaDegree: 90, AngleGammaDegree: 90,
		Atoms: "[]", Rule: `{}`, Caveats: "[]",
	}
	if err := database.Create(&result).Error; err != nil {
		t.Fatalf("create result: %v", err)
	}

	service := tasks.New(database, stubPredictor{predict: func(
		context.Context, string,
	) (compute.Prediction, error) {
		return samplePrediction("NaCl"), nil
	}})

	deleted, err := service.CleanupAnonymousTasks(now.Add(-24 * time.Hour))
	if err != nil {
		t.Fatalf("CleanupAnonymousTasks: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("deleted = %d, want 1", deleted)
	}

	for _, task := range []store.PredictionTask{oldAnonymous} {
		var found store.PredictionTask
		err := database.First(&found, task.ID).Error
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Errorf("old anonymous task %d still exists (err=%v)", task.ID, err)
		}
	}
	var resultCount int64
	if err := database.Model(&store.StructureResult{}).
		Where("task_id = ?", oldAnonymous.ID).
		Count(&resultCount).Error; err != nil {
		t.Fatalf("count result: %v", err)
	}
	if resultCount != 0 {
		t.Errorf("old result rows = %d, want 0", resultCount)
	}

	for _, task := range []store.PredictionTask{recentAnonymous, oldPending, oldSignedIn} {
		var found store.PredictionTask
		if err := database.First(&found, task.ID).Error; err != nil {
			t.Errorf("task %d should be kept: %v", task.ID, err)
		}
	}
}

func TestCleanupAnonymousTasksRejectsZeroCutoff(t *testing.T) {
	service := tasks.New(openTestDatabase(t), stubPredictor{})

	if _, err := service.CleanupAnonymousTasks(time.Time{}); err == nil {
		t.Fatal("expected an error for a zero cutoff")
	}
}
