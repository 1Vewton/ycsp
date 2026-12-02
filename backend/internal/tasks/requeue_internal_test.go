package tasks

import (
	"testing"
	"time"

	"github.com/1Vewton/ycsp/backend/internal/codes"
	"github.com/1Vewton/ycsp/backend/internal/store"
	"github.com/1Vewton/ycsp/backend/internal/testutil"
)

func TestRequeueStaleRunningTasksOnlyResetsOldTasks(t *testing.T) {
	database := testutil.OpenDatabase(t)
	now := time.Now().UTC()
	freshStart := now.Add(-time.Minute)
	staleStart := now.Add(-staleRunningTaskAge - time.Minute)

	fresh := store.PredictionTask{
		Formula: "NaCl", Status: store.TaskStatusRunning, StartedAt: &freshStart,
	}
	stale := store.PredictionTask{
		Formula: "NaCl", Status: store.TaskStatusRunning, StartedAt: &staleStart,
	}
	missingStart := store.PredictionTask{
		Formula: "NaCl", Status: store.TaskStatusRunning,
	}
	for _, task := range []*store.PredictionTask{&fresh, &stale, &missingStart} {
		if err := database.Create(task).Error; err != nil {
			t.Fatalf("create task: %v", err)
		}
	}

	service := newService(database, nil, 1)
	service.requeueStaleRunningTasks(now)

	var reloaded store.PredictionTask
	if err := database.First(&reloaded, fresh.ID).Error; err != nil {
		t.Fatalf("load fresh task: %v", err)
	}
	if reloaded.Status != store.TaskStatusRunning {
		t.Errorf("fresh task status = %q, want running", reloaded.Status)
	}
	for _, task := range []store.PredictionTask{stale, missingStart} {
		reloaded = store.PredictionTask{}
		if err := database.First(&reloaded, task.ID).Error; err != nil {
			t.Fatalf("load stale task: %v", err)
		}
		if reloaded.Status != store.TaskStatusPending {
			t.Errorf("stale task %d status = %q, want pending", task.ID, reloaded.Status)
		}
	}
}

func TestFailDoesNotOverwriteATaskThatIsNoLongerRunning(t *testing.T) {
	database := testutil.OpenDatabase(t)
	task := store.PredictionTask{Formula: "NaCl", Status: store.TaskStatusSucceeded}
	if err := database.Create(&task).Error; err != nil {
		t.Fatalf("create task: %v", err)
	}

	service := newService(database, nil, 1)
	service.fail(
		"test-trace", task.ID, codes.InternalError, nil,
		time.Now().UTC(), 1,
	)

	var reloaded store.PredictionTask
	if err := database.First(&reloaded, task.ID).Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if reloaded.Status != store.TaskStatusSucceeded {
		t.Errorf("status = %q, want succeeded", reloaded.Status)
	}
	if reloaded.ErrorCode != "" {
		t.Errorf("error code = %q, want empty", reloaded.ErrorCode)
	}
}
