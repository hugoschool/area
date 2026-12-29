package workflow

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/hugoschool/area/backend/models"
)

type EdgeSpec struct {
	SourceRef string
	TargetRef string
	Branch    string
}

type DueTimer struct {
	WorkflowID int64
	NodeID     int64
	NextRunAt  time.Time
}

type Store struct {
	db  *gorm.DB
	now func() time.Time
}

func NewStore(db *gorm.DB) *Store {
	return &Store{db: db, now: time.Now}
}

func (s *Store) CreateWorkflow(ctx context.Context, workflow *models.Workflow, nodes []models.WorkflowNode, edges []EdgeSpec) (*Graph, error) {
	workflow.UpdatedAt = s.now()
	enabled := workflow.Enabled
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(workflow).Error; err != nil {
			return err
		}
		if !enabled {
			if err := tx.Model(workflow).UpdateColumn("enabled", false).Error; err != nil {
				return err
			}
			workflow.Enabled = false
		}
		for index := range nodes {
			nodes[index].WorkflowID = workflow.ID
		}
		if len(nodes) > 0 {
			if err := tx.Create(&nodes).Error; err != nil {
				return err
			}
		}
		byRef := make(map[string]int64, len(nodes))
		for index := range nodes {
			byRef[nodes[index].NodeRef] = nodes[index].ID
		}
		dbEdges := make([]models.WorkflowEdge, 0, len(edges))
		for _, edge := range edges {
			sourceID, sourceOK := byRef[edge.SourceRef]
			targetID, targetOK := byRef[edge.TargetRef]
			if !sourceOK || !targetOK {
				return invalid("edge %q -> %q references a missing node", edge.SourceRef, edge.TargetRef)
			}
			dbEdges = append(dbEdges, models.WorkflowEdge{
				WorkflowID:   workflow.ID,
				SourceNodeID: sourceID,
				TargetNodeID: targetID,
				Branch:       edge.Branch,
			})
		}
		if len(dbEdges) > 0 {
			if err := tx.Create(&dbEdges).Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return s.GetWorkflowByID(ctx, workflow.ID)
}

func (s *Store) ReplaceWorkflow(ctx context.Context, userID, workflowID int64, name string, enabled bool, nodes []models.WorkflowNode, edges []EdgeSpec) (*Graph, error) {
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var workflow models.Workflow
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND user_id = ?", workflowID, userID).
			First(&workflow).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return err
		}

		if err := tx.Model(&workflow).Updates(map[string]any{
			"name":       name,
			"enabled":    enabled,
			"updated_at": s.now(),
		}).Error; err != nil {
			return err
		}

		var existing []models.WorkflowNode
		if err := tx.Where("workflow_id = ?", workflowID).Find(&existing).Error; err != nil {
			return err
		}
		existingByRef := make(map[string]*models.WorkflowNode, len(existing))
		for index := range existing {
			existingByRef[existing[index].NodeRef] = &existing[index]
		}

		byRef := make(map[string]int64, len(nodes))
		for index := range nodes {
			node := &nodes[index]
			node.WorkflowID = workflowID
			if node.Params == nil {
				node.Params = map[string]any{}
			}
			if current, ok := existingByRef[node.NodeRef]; ok {
				node.ID = current.ID
				if err := tx.Model(node).Select(
					"node_ref", "kind", "service", "name", "params",
					"position_x", "position_y", "account_id",
				).Updates(node).Error; err != nil {
					return err
				}
				byRef[node.NodeRef] = node.ID
				continue
			}
			if err := tx.Create(node).Error; err != nil {
				return err
			}
			byRef[node.NodeRef] = node.ID
		}

		keepIDs := make([]int64, 0, len(byRef))
		for _, id := range byRef {
			keepIDs = append(keepIDs, id)
		}
		deleteQuery := tx.Where("workflow_id = ?", workflowID)
		if len(keepIDs) > 0 {
			deleteQuery = deleteQuery.Where("id NOT IN ?", keepIDs)
		}
		if err := deleteQuery.Delete(&models.WorkflowNode{}).Error; err != nil {
			return err
		}

		if err := tx.Where("workflow_id = ?", workflowID).Delete(&models.WorkflowEdge{}).Error; err != nil {
			return err
		}
		dbEdges := make([]models.WorkflowEdge, 0, len(edges))
		for _, edge := range edges {
			sourceID, sourceOK := byRef[edge.SourceRef]
			targetID, targetOK := byRef[edge.TargetRef]
			if !sourceOK || !targetOK {
				return invalid("edge %q -> %q references a missing node", edge.SourceRef, edge.TargetRef)
			}
			dbEdges = append(dbEdges, models.WorkflowEdge{
				WorkflowID:   workflowID,
				SourceNodeID: sourceID,
				TargetNodeID: targetID,
				Branch:       edge.Branch,
			})
		}
		if len(dbEdges) > 0 {
			if err := tx.Create(&dbEdges).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.GetWorkflowByID(ctx, workflowID)
}

func (s *Store) GetWorkflow(ctx context.Context, userID, workflowID int64) (*Graph, error) {
	return s.loadGraph(ctx, "id = ? AND user_id = ?", workflowID, userID)
}

func (s *Store) GetWorkflowByID(ctx context.Context, workflowID int64) (*Graph, error) {
	return s.loadGraph(ctx, "id = ?", workflowID)
}

func (s *Store) loadGraph(ctx context.Context, query string, args ...any) (*Graph, error) {
	var workflow models.Workflow
	if err := s.db.WithContext(ctx).Where(query, args...).First(&workflow).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}

	var nodes []models.WorkflowNode
	if err := s.db.WithContext(ctx).Where("workflow_id = ?", workflow.ID).Order("id").Find(&nodes).Error; err != nil {
		return nil, err
	}
	for index := range nodes {
		if nodes[index].Params == nil {
			nodes[index].Params = map[string]any{}
		}
	}
	var edges []models.WorkflowEdge
	if err := s.db.WithContext(ctx).Where("workflow_id = ?", workflow.ID).Order("id").Find(&edges).Error; err != nil {
		return nil, err
	}
	return NewGraph(workflow, nodes, edges), nil
}

func (s *Store) ListWorkflows(ctx context.Context, userID int64) ([]models.Workflow, error) {
	var workflows []models.Workflow
	if err := s.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Order("updated_at DESC, id DESC").
		Find(&workflows).Error; err != nil {
		return nil, err
	}
	return workflows, nil
}

func (s *Store) SetEnabled(ctx context.Context, userID, workflowID int64, enabled bool) (*Graph, error) {
	result := s.db.WithContext(ctx).Model(&models.Workflow{}).
		Where("id = ? AND user_id = ?", workflowID, userID).
		Updates(map[string]any{"enabled": enabled, "updated_at": s.now()})
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, ErrNotFound
	}
	return s.GetWorkflowByID(ctx, workflowID)
}

func (s *Store) UpdateName(ctx context.Context, userID, workflowID int64, name string) error {
	result := s.db.WithContext(ctx).Model(&models.Workflow{}).
		Where("id = ? AND user_id = ?", workflowID, userID).
		Updates(map[string]any{"name": name, "updated_at": s.now()})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteWorkflow(ctx context.Context, userID, workflowID int64) error {
	result := s.db.WithContext(ctx).
		Where("id = ? AND user_id = ?", workflowID, userID).
		Delete(&models.Workflow{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) EnsureWebhookToken(ctx context.Context, workflowID, nodeID int64) (string, error) {
	var token models.WorkflowWebhookToken
	err := s.db.WithContext(ctx).Where("workflow_id = ?", workflowID).First(&token).Error
	if err == nil {
		if token.NodeID != nodeID {
			if err := s.db.WithContext(ctx).Model(&token).Update("node_id", nodeID).Error; err != nil {
				return "", err
			}
		}
		return token.Token, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", err
	}

	for attempt := 0; attempt < 3; attempt++ {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			return "", err
		}
		token = models.WorkflowWebhookToken{
			WorkflowID: workflowID,
			NodeID:     nodeID,
			Token:      base64.RawURLEncoding.EncodeToString(raw),
			CreatedAt:  s.now(),
		}
		err = s.db.WithContext(ctx).Create(&token).Error
		if err == nil {
			return token.Token, nil
		}
		if !errors.Is(err, gorm.ErrDuplicatedKey) {
			return "", err
		}
		// A concurrent request may have created the token for this workflow
		// first. Reuse it and point it at the current trigger node; otherwise the
		// generated token itself collided and we retry with a new one.
		var existing models.WorkflowWebhookToken
		if fetchErr := s.db.WithContext(ctx).Where("workflow_id = ?", workflowID).First(&existing).Error; fetchErr == nil {
			if existing.NodeID != nodeID {
				if updateErr := s.db.WithContext(ctx).Model(&existing).Update("node_id", nodeID).Error; updateErr != nil {
					return "", updateErr
				}
			}
			return existing.Token, nil
		}
	}
	return "", errors.New("workflow: could not generate a unique webhook token")
}

func (s *Store) WebhookToken(ctx context.Context, workflowID int64) (string, bool, error) {
	var token models.WorkflowWebhookToken
	err := s.db.WithContext(ctx).Where("workflow_id = ?", workflowID).First(&token).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", false, nil
		}
		return "", false, err
	}
	return token.Token, true, nil
}

func (s *Store) WebhookTokenRecord(ctx context.Context, workflowID int64) (*models.WorkflowWebhookToken, error) {
	var token models.WorkflowWebhookToken
	if err := s.db.WithContext(ctx).Where("workflow_id = ?", workflowID).First(&token).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &token, nil
}

func (s *Store) RestoreWebhookToken(ctx context.Context, workflowID int64, token *models.WorkflowWebhookToken) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("workflow_id = ?", workflowID).Delete(&models.WorkflowWebhookToken{}).Error; err != nil {
			return err
		}
		if token == nil {
			return nil
		}
		restored := *token
		restored.WorkflowID = workflowID
		return tx.Create(&restored).Error
	})
}

func (s *Store) DeleteWebhookToken(ctx context.Context, workflowID int64) error {
	return s.db.WithContext(ctx).
		Where("workflow_id = ?", workflowID).
		Delete(&models.WorkflowWebhookToken{}).Error
}

func (s *Store) WorkflowByToken(ctx context.Context, token string) (*Graph, *models.WorkflowWebhookToken, error) {
	var record models.WorkflowWebhookToken
	if err := s.db.WithContext(ctx).Where("token = ?", token).First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrNotFound
		}
		return nil, nil, err
	}
	graph, err := s.GetWorkflowByID(ctx, record.WorkflowID)
	if err != nil {
		return nil, nil, err
	}
	return graph, &record, nil
}

func (s *Store) ProviderWebhook(ctx context.Context, workflowID int64) (*models.WorkflowProviderWebhook, error) {
	var record models.WorkflowProviderWebhook
	if err := s.db.WithContext(ctx).Where("workflow_id = ?", workflowID).First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &record, nil
}

func (s *Store) ProviderWebhookByToken(ctx context.Context, provider, token string) (*models.WorkflowProviderWebhook, error) {
	var record models.WorkflowProviderWebhook
	if err := s.db.WithContext(ctx).
		Where("provider = ? AND token = ?", provider, token).
		First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &record, nil
}

func (s *Store) ProviderWebhooksForUser(ctx context.Context, userID int64, provider string) ([]models.WorkflowProviderWebhook, error) {
	var records []models.WorkflowProviderWebhook
	err := s.db.WithContext(ctx).
		Table("workflow_provider_webhooks AS pw").
		Select("pw.*").
		Joins("JOIN workflows AS w ON w.id = pw.workflow_id").
		Where("w.user_id = ? AND pw.provider = ?", userID, provider).
		Find(&records).Error
	return records, err
}

func (s *Store) SaveProviderWebhook(ctx context.Context, record *models.WorkflowProviderWebhook) error {
	if record.CreatedAt.IsZero() {
		record.CreatedAt = s.now()
	}
	if record.Metadata == nil {
		record.Metadata = map[string]any{}
	}
	return s.db.WithContext(ctx).Save(record).Error
}

func (s *Store) DeleteProviderWebhook(ctx context.Context, workflowID int64) error {
	return s.db.WithContext(ctx).
		Where("workflow_id = ?", workflowID).
		Delete(&models.WorkflowProviderWebhook{}).Error
}

func (s *Store) ReplaceTriggerStates(ctx context.Context, workflowID, nodeID int64, nextRun time.Time) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("workflow_id = ?", workflowID).Delete(&models.WorkflowTriggerState{}).Error; err != nil {
			return err
		}
		state := models.WorkflowTriggerState{
			WorkflowID: workflowID,
			NodeID:     nodeID,
			Cursor:     map[string]any{cursorTriggerKey: TriggerTimer},
			NextRunAt:  &nextRun,
		}
		return tx.Create(&state).Error
	})
}

func (s *Store) DeleteTriggerStates(ctx context.Context, workflowID int64) error {
	return s.db.WithContext(ctx).
		Where("workflow_id = ?", workflowID).
		Delete(&models.WorkflowTriggerState{}).Error
}

func (s *Store) TriggerStates(ctx context.Context, workflowID int64) ([]models.WorkflowTriggerState, error) {
	var states []models.WorkflowTriggerState
	err := s.db.WithContext(ctx).
		Where("workflow_id = ?", workflowID).
		Order("node_id").
		Find(&states).Error
	return states, err
}

func (s *Store) RestoreTriggerStates(ctx context.Context, workflowID int64, states []models.WorkflowTriggerState) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("workflow_id = ?", workflowID).Delete(&models.WorkflowTriggerState{}).Error; err != nil {
			return err
		}
		if len(states) == 0 {
			return nil
		}
		restored := make([]models.WorkflowTriggerState, len(states))
		for index := range states {
			restored[index] = states[index]
			restored[index].WorkflowID = workflowID
		}
		return tx.Create(&restored).Error
	})
}

func (s *Store) TriggerState(ctx context.Context, workflowID int64) (*models.WorkflowTriggerState, error) {
	var state models.WorkflowTriggerState
	err := s.db.WithContext(ctx).
		Where("workflow_id = ?", workflowID).
		Order("node_id").
		First(&state).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &state, nil
}

func (s *Store) SaveRSSTriggerState(ctx context.Context, state *models.WorkflowTriggerState) error {
	if state.Cursor == nil {
		state.Cursor = map[string]any{}
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("workflow_id = ? AND node_id <> ?", state.WorkflowID, state.NodeID).
			Delete(&models.WorkflowTriggerState{}).Error; err != nil {
			return err
		}
		return tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "workflow_id"}, {Name: "node_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"cursor", "next_run_at", "last_run_at"}),
		}).Create(state).Error
	})
}

func (s *Store) DueTimers(ctx context.Context, now time.Time, limit int) ([]DueTimer, error) {
	var due []DueTimer
	err := s.db.WithContext(ctx).
		Table("workflow_trigger_states AS ts").
		Select("ts.workflow_id, ts.node_id, ts.next_run_at").
		Joins("JOIN workflows AS w ON w.id = ts.workflow_id").
		Where("w.enabled = ? AND ts.next_run_at IS NOT NULL AND ts.next_run_at <= ?", true, now).
		Where("COALESCE(ts.cursor->>'trigger', '') <> ?", TriggerRSS).
		Order("ts.next_run_at, ts.workflow_id, ts.node_id").
		Limit(limit).
		Scan(&due).Error
	return due, err
}

func (s *Store) DueRSS(ctx context.Context, now time.Time, limit int) ([]models.WorkflowTriggerState, error) {
	var states []models.WorkflowTriggerState
	err := s.db.WithContext(ctx).
		Model(&models.WorkflowTriggerState{}).
		Select("workflow_trigger_states.*").
		Joins("JOIN workflows AS w ON w.id = workflow_trigger_states.workflow_id").
		Where("w.enabled = ?", true).
		Where("workflow_trigger_states.next_run_at IS NOT NULL AND workflow_trigger_states.next_run_at <= ?", now).
		Where("workflow_trigger_states.cursor->>'trigger' = ?", TriggerRSS).
		Order("workflow_trigger_states.next_run_at, workflow_trigger_states.workflow_id, workflow_trigger_states.node_id").
		Limit(limit).
		Find(&states).Error
	return states, err
}

func (s *Store) AdvanceTimer(ctx context.Context, workflowID, nodeID int64, expectedNextRun, lastRun, nextRun time.Time) error {
	return s.db.WithContext(ctx).Model(&models.WorkflowTriggerState{}).
		Where("workflow_id = ? AND node_id = ? AND next_run_at = ?", workflowID, nodeID, expectedNextRun).
		Updates(map[string]any{
			"last_run_at": lastRun,
			"next_run_at": nextRun,
		}).Error
}

func (s *Store) EventKeySeen(ctx context.Context, workflowID, nodeID int64, eventKey string) (bool, error) {
	var count int64
	err := s.db.WithContext(ctx).
		Model(&models.WorkflowEventKey{}).
		Where("workflow_id = ? AND node_id = ? AND event_key = ?", workflowID, nodeID, eventKey).
		Count(&count).Error
	return count > 0, err
}

// EnabledWorkflowIDsByTriggerService returns enabled workflows whose action
// trigger uses the given service. Event dispatch re-reads each graph before
// triggering so disabled, replaced or deleted workflows are not executed.
func (s *Store) EnabledWorkflowIDsByTriggerService(ctx context.Context, service string) ([]int64, error) {
	var ids []int64
	err := s.db.WithContext(ctx).
		Table("workflow_nodes AS n").
		Joins("JOIN workflows AS w ON w.id = n.workflow_id").
		Where("w.enabled = ? AND n.kind = ? AND n.service = ?", true, KindAction, service).
		Distinct("n.workflow_id").
		Order("n.workflow_id").
		Pluck("n.workflow_id", &ids).Error
	return ids, err
}

func (s *Store) EnabledWorkflowIDsByTriggerServiceForUser(ctx context.Context, service string, userID int64) ([]int64, error) {
	var ids []int64
	err := s.db.WithContext(ctx).
		Table("workflow_nodes AS n").
		Joins("JOIN workflows AS w ON w.id = n.workflow_id").
		Where("w.enabled = ? AND w.user_id = ? AND n.kind = ? AND n.service = ?", true, userID, KindAction, service).
		Distinct("n.workflow_id").
		Order("n.workflow_id").
		Pluck("n.workflow_id", &ids).Error
	return ids, err
}

func (s *Store) PurgeEvents(ctx context.Context, before time.Time) error {
	return s.db.WithContext(ctx).
		Where("first_seen_at < ?", before).
		Delete(&models.WorkflowEventKey{}).Error
}

func (s *Store) CheckAccount(ctx context.Context, userID, accountID int64, service string) error {
	var account models.OAuthAccount
	err := s.db.WithContext(ctx).
		Where("id = ? AND user_id = ? AND provider = ?", accountID, userID, service).
		First(&account).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return invalid("account %d is not linked to this user for service %q", accountID, service)
		}
		return err
	}
	return nil
}

// AccountForService returns the user's linked account for a provider service.
// Users link at most one account per provider.
func (s *Store) AccountForService(ctx context.Context, userID int64, service string) (models.OAuthAccount, error) {
	var account models.OAuthAccount
	err := s.db.WithContext(ctx).
		Where("user_id = ? AND provider = ?", userID, service).
		First(&account).Error
	return account, err
}

// ResolveAccount resolves the credentials for an explicit account or, when
// accountID is nil, for the user's linked account for the provider.
func (s *Store) ResolveAccount(ctx context.Context, userID int64, accountID *int64, provider string) (*AccountCredentials, error) {
	id := accountID
	if id == nil {
		account, err := s.AccountForService(ctx, userID, provider)
		if err != nil {
			return nil, err
		}
		id = &account.ID
	}
	token, err := s.AccessToken(ctx, userID, *id, provider)
	if err != nil {
		return nil, err
	}
	return &AccountCredentials{
		ID:          *id,
		Provider:    provider,
		AccessToken: token,
	}, nil
}

// AccessToken resolves the usable access token of an account linked to the
// given user and provider. The token must never be included in logs or errors.
func (s *Store) AccessToken(ctx context.Context, userID, accountID int64, provider string) (string, error) {
	var account models.OAuthAccount
	err := s.db.WithContext(ctx).
		Select("id", "access_token", "token_expiry").
		Where("id = ? AND user_id = ? AND provider = ?", accountID, userID, provider).
		First(&account).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", fmt.Errorf("workflow: account %d is not linked to this user for service %q", accountID, provider)
		}
		return "", err
	}
	if account.AccessToken == "" {
		return "", fmt.Errorf("workflow: account %d has no access token; relink the provider", accountID)
	}
	if account.TokenExpiry != nil && !account.TokenExpiry.After(s.now()) {
		return "", fmt.Errorf("workflow: account %d access token has expired; relink the provider", accountID)
	}
	return account.AccessToken, nil
}
