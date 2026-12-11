package workflow

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/hugoschool/area/backend/models"
)

type RunView struct {
	Run   models.WorkflowRun       `json:"run"`
	Steps []models.WorkflowRunStep `json:"steps"`
}

func (s *Store) CreateRun(ctx context.Context, run *models.WorkflowRun) error {
	if run.Status == "" {
		run.Status = models.RunPending
	}
	if run.Payload == nil {
		run.Payload = map[string]any{}
	}
	run.CreatedAt = s.now()
	return s.db.WithContext(ctx).Create(run).Error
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
	if limit <= 0 || limit > 200 {
		limit = 50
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

func (s *Store) RecoverRuns(ctx context.Context) error {
	now := time.Now()
	return s.db.WithContext(ctx).Model(&models.WorkflowRun{}).
		Where("status IN ?", []string{models.RunPending, models.RunRunning}).
		Updates(map[string]any{
			"status":      models.RunFailed,
			"error":       "interrupted by server restart",
			"finished_at": now,
		}).Error
}
