package workflow

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/hugoschool/area/backend/models"
)

type RunView struct {
	Run   models.WorkflowRun       `json:"run"`
	Steps []models.WorkflowRunStep `json:"steps"`
}

// CreateRunIfAbsent records the deduplication key and the run in the same
// transaction. If dedup is true and the event key was already seen, it returns
// duplicate=true without creating a run. Keeping both writes together prevents
// an event from being marked as seen while its run is never persisted.
func (s *Store) CreateRunIfAbsent(ctx context.Context, run *models.WorkflowRun, dedup bool) (bool, error) {
	if run.Status == "" {
		run.Status = models.RunPending
	}
	if run.Payload == nil {
		run.Payload = map[string]any{}
	}
	if dedup && run.TriggerNodeID == nil {
		return false, errors.New("workflow: deduplication requires a trigger node")
	}
	now := s.now()
	run.CreatedAt = now

	duplicate := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if dedup {
			nodeID := *run.TriggerNodeID
			row := models.WorkflowEventKey{
				WorkflowID:  run.WorkflowID,
				NodeID:      nodeID,
				EventKey:    run.EventKey,
				FirstSeenAt: now,
			}
			result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				duplicate = true
				return nil
			}
		}
		return tx.Create(run).Error
	})
	return duplicate, err
}

func (s *Store) MarkRunRunning(ctx context.Context, runID int64) error {
	now := s.now()
	return s.db.WithContext(ctx).Model(&models.WorkflowRun{}).
		Where("id = ? AND status IN ?", runID, []string{models.RunPending, models.RunRunning}).
		Updates(map[string]any{
			"status":     models.RunRunning,
			"started_at": now,
		}).Error
}

func (s *Store) FinishRun(ctx context.Context, runID int64, status, message string) error {
	now := s.now()
	return s.db.WithContext(ctx).Model(&models.WorkflowRun{}).
		Where("id = ?", runID).
		Updates(map[string]any{
			"status":      status,
			"error":       message,
			"finished_at": now,
		}).Error
}

func (s *Store) AddStep(ctx context.Context, step *models.WorkflowRunStep) error {
	if step.Output == nil {
		step.Output = map[string]any{}
	}
	return s.db.WithContext(ctx).Create(step).Error
}

func (s *Store) GetRunByID(ctx context.Context, runID int64) (*models.WorkflowRun, error) {
	var run models.WorkflowRun
	if err := s.db.WithContext(ctx).First(&run, runID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &run, nil
}

func (s *Store) GetRun(ctx context.Context, userID, workflowID, runID int64) (*RunView, error) {
	var run models.WorkflowRun
	err := s.db.WithContext(ctx).
		Table("workflow_runs AS r").
		Select("r.*").
		Joins("JOIN workflows AS w ON w.id = r.workflow_id").
		Where("r.id = ? AND r.workflow_id = ? AND w.user_id = ?", runID, workflowID, userID).
		Take(&run).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}

	var steps []models.WorkflowRunStep
	if err := s.db.WithContext(ctx).
		Where("run_id = ?", run.ID).
		Order("id").
		Find(&steps).Error; err != nil {
		return nil, err
	}
	return &RunView{Run: run, Steps: steps}, nil
}

func (s *Store) ListRuns(ctx context.Context, userID, workflowID int64, limit int) ([]models.WorkflowRun, error) {
	if limit <= 0 {
		limit = 50
	} else if limit > 200 {
		limit = 200
	}
	var runs []models.WorkflowRun
	err := s.db.WithContext(ctx).
		Table("workflow_runs AS r").
		Select("r.*").
		Joins("JOIN workflows AS w ON w.id = r.workflow_id").
		Where("r.workflow_id = ? AND w.user_id = ?", workflowID, userID).
		Order("r.created_at DESC, r.id DESC").
		Limit(limit).
		Find(&runs).Error
	if err != nil {
		return nil, err
	}
	return runs, nil
}

// PurgeRuns deletes finished runs created before the given time. Run steps are
// removed by the ON DELETE CASCADE foreign key.
func (s *Store) PurgeRuns(ctx context.Context, before time.Time) error {
	return s.db.WithContext(ctx).
		Where("created_at < ? AND status IN ?", before, []string{models.RunSucceeded, models.RunFailed}).
		Delete(&models.WorkflowRun{}).Error
}

func (s *Store) RecoverRuns(ctx context.Context) error {
	now := time.Now()
	return s.db.WithContext(ctx).Model(&models.WorkflowRun{}).
		Where("status = ?", models.RunRunning).
		Updates(map[string]any{
			"status":      models.RunFailed,
			"error":       "interrupted by server restart",
			"finished_at": now,
		}).Error
}

// PendingRunIDs returns runs that were persisted but never started. Runs created
// after createdBefore are ignored when it is non-zero, which lets the periodic
// recovery skip events that may still be waiting in the in-process queue.
func (s *Store) PendingRunIDs(ctx context.Context, createdBefore time.Time, limit int) ([]int64, error) {
	if limit <= 0 {
		limit = 100
	}
	query := s.db.WithContext(ctx).
		Model(&models.WorkflowRun{}).
		Where("status = ?", models.RunPending)
	if !createdBefore.IsZero() {
		query = query.Where("created_at < ?", createdBefore)
	}
	var ids []int64
	err := query.Order("id").Limit(limit).Pluck("id", &ids).Error
	return ids, err
}
