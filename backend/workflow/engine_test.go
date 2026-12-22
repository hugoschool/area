package workflow_test

import (
	"context"
	"errors"
	"testing"

	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/workflow"
)

type recordedSteps struct {
	steps []*models.WorkflowRunStep
}

func (r *recordedSteps) AddStep(_ context.Context, step *models.WorkflowRunStep) error {
	r.steps = append(r.steps, step)
	return nil
}

func testGraph(t *testing.T, nodes []models.WorkflowNode, edges []models.WorkflowEdge) *workflow.Graph {
	t.Helper()
	for index := range nodes {
		if nodes[index].Params == nil {
			nodes[index].Params = map[string]any{}
		}
		nodes[index].WorkflowID = 1
	}
	for index := range edges {
		edges[index].WorkflowID = 1
	}
	return workflow.NewGraph(models.Workflow{
		ID:      1,
		UserID:  1,
		Name:    "test",
		Enabled: true,
	}, nodes, edges)
}

func nodeModel(id int64, ref, kind, name string, params map[string]any) models.WorkflowNode {
	return models.WorkflowNode{
		ID:      id,
		NodeRef: ref,
		Kind:    kind,
		Service: "test",
		Name:    name,
		Params:  params,
	}
}

func edgeModel(id, source, target int64, branch string) models.WorkflowEdge {
	return models.WorkflowEdge{
		ID:           id,
		SourceNodeID: source,
		TargetNodeID: target,
		Branch:       branch,
	}
}

func execute(t *testing.T, graph *workflow.Graph, event workflow.Event) (*recordedSteps, error) {
	t.Helper()
	engine := workflow.NewEngine(testCatalog(t))
	recorder := &recordedSteps{}
	err := engine.Execute(context.Background(), workflow.ExecutionInput{
		WorkflowID:    1,
		RunID:         10,
		UserID:        1,
		TriggerNodeID: 1,
		Event:         event,
		Graph:         graph,
	}, recorder)
	return recorder, err
}

func TestEngineTakesTrueBranch(t *testing.T) {
	graph := testGraph(t, []models.WorkflowNode{
		nodeModel(1, "trigger", workflow.KindAction, "start", nil),
		nodeModel(2, "node_2", workflow.KindCondition, "result", map[string]any{"result": true}),
		nodeModel(3, "node_3", workflow.KindReaction, "record", map[string]any{"value": "true"}),
		nodeModel(4, "node_4", workflow.KindReaction, "record", map[string]any{"value": "false"}),
	}, []models.WorkflowEdge{
		edgeModel(1, 1, 2, ""),
		edgeModel(2, 2, 3, "true"),
		edgeModel(3, 2, 4, "false"),
	})

	recorder, err := execute(t, graph, workflow.Event{Payload: map[string]any{}})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if len(recorder.steps) != 2 {
		t.Fatalf("expected 2 steps, got %d", len(recorder.steps))
	}
	if recorder.steps[0].NodeRef != "node_2" || recorder.steps[1].NodeRef != "node_3" {
		t.Fatalf("unexpected steps: %s, %s", recorder.steps[0].NodeRef, recorder.steps[1].NodeRef)
	}
}

func TestEngineTakesFalseBranch(t *testing.T) {
	graph := testGraph(t, []models.WorkflowNode{
		nodeModel(1, "trigger", workflow.KindAction, "start", nil),
		nodeModel(2, "node_2", workflow.KindCondition, "result", map[string]any{"result": false}),
		nodeModel(3, "node_3", workflow.KindReaction, "record", map[string]any{"value": "true"}),
		nodeModel(4, "node_4", workflow.KindReaction, "record", map[string]any{"value": "false"}),
	}, []models.WorkflowEdge{
		edgeModel(1, 1, 2, ""),
		edgeModel(2, 2, 3, "true"),
		edgeModel(3, 2, 4, "false"),
	})

	recorder, err := execute(t, graph, workflow.Event{Payload: map[string]any{}})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if len(recorder.steps) != 2 || recorder.steps[1].NodeRef != "node_4" {
		t.Fatalf("unexpected steps: %+v", recorder.steps)
	}
}

func TestEnginePassesNodeOutputsToLaterTemplates(t *testing.T) {
	graph := testGraph(t, []models.WorkflowNode{
		nodeModel(1, "trigger", workflow.KindAction, "start", nil),
		nodeModel(2, "node_2", workflow.KindReaction, "record", map[string]any{"value": "first"}),
		nodeModel(3, "node_3", workflow.KindReaction, "record", map[string]any{"value": "{{ node_2.result }}"}),
	}, []models.WorkflowEdge{
		edgeModel(1, 1, 2, ""),
		edgeModel(2, 2, 3, ""),
	})

	recorder, err := execute(t, graph, workflow.Event{Payload: map[string]any{}})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if got, _ := recorder.steps[1].Output["result"].(string); got != "first" {
		t.Fatalf("expected rendered output first, got %q", got)
	}
}

func TestEngineStopsWhenReactionFails(t *testing.T) {
	catalog := testCatalog(t)
	if err := catalog.RegisterReaction(workflow.ReactionDefinition{
		Service:     "test",
		Name:        "fail",
		DisplayName: "Fail",
		Publishes:   []workflow.Publish{},
	}, workflow.ReactionFunc(func(_ context.Context, _ workflow.NodeContext) (map[string]any, error) {
		return nil, errors.New("boom")
	})); err != nil {
		t.Fatal(err)
	}

	graph := testGraph(t, []models.WorkflowNode{
		nodeModel(1, "trigger", workflow.KindAction, "start", nil),
		nodeModel(2, "node_2", workflow.KindReaction, "fail", nil),
		nodeModel(3, "node_3", workflow.KindReaction, "record", nil),
	}, []models.WorkflowEdge{
		edgeModel(1, 1, 2, ""),
		edgeModel(2, 2, 3, ""),
	})

	engine := workflow.NewEngine(catalog)
	recorder := &recordedSteps{}
	err := engine.Execute(context.Background(), workflow.ExecutionInput{
		WorkflowID:    1,
		RunID:         1,
		UserID:        1,
		TriggerNodeID: 1,
		Event:         workflow.Event{Payload: map[string]any{}},
		Graph:         graph,
	}, recorder)
	if err == nil {
		t.Fatal("expected reaction failure")
	}
	if len(recorder.steps) != 1 || recorder.steps[0].Status != models.StepFailed {
		t.Fatalf("expected one failed step, got %+v", recorder.steps)
	}
}

type fakeAccountResolver struct {
	token     string
	err       error
	calls     int
	userID    int64
	accountID int64
	provider  string
}

func (r *fakeAccountResolver) AccessToken(_ context.Context, userID, accountID int64, provider string) (string, error) {
	r.calls++
	r.userID = userID
	r.accountID = accountID
	r.provider = provider
	if r.err != nil {
		return "", r.err
	}
	return r.token, nil
}

func TestEngineInjectsResolvedAccountToken(t *testing.T) {
	catalog := testCatalog(t)
	var gotToken, gotProvider string
	var gotAccountID int64
	if err := catalog.RegisterReaction(workflow.ReactionDefinition{
		Service:         "test",
		Name:            "account",
		DisplayName:     "Account",
		RequiresAccount: true,
		Publishes:       []workflow.Publish{{Key: "result", Type: workflow.PublishString}},
	}, workflow.ReactionFunc(func(_ context.Context, node workflow.NodeContext) (map[string]any, error) {
		if node.Account == nil {
			return nil, errors.New("missing account credentials")
		}
		gotToken = node.Account.AccessToken
		gotProvider = node.Account.Provider
		gotAccountID = node.Account.ID
		return map[string]any{"result": "ok"}, nil
	})); err != nil {
		t.Fatal(err)
	}

	accountID := int64(77)
	node := nodeModel(2, "node_2", workflow.KindReaction, "account", nil)
	node.AccountID = &accountID
	graph := testGraph(t, []models.WorkflowNode{
		nodeModel(1, "trigger", workflow.KindAction, "start", nil),
		node,
	}, []models.WorkflowEdge{
		edgeModel(1, 1, 2, ""),
	})

	resolver := &fakeAccountResolver{token: "resolved-token"}
	engine := workflow.NewEngine(catalog, workflow.WithAccountResolver(resolver))
	recorder := &recordedSteps{}
	err := engine.Execute(context.Background(), workflow.ExecutionInput{
		WorkflowID:    1,
		RunID:         1,
		UserID:        9,
		TriggerNodeID: 1,
		Event:         workflow.Event{Payload: map[string]any{}},
		Graph:         graph,
	}, recorder)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if resolver.calls != 1 || resolver.userID != 9 || resolver.accountID != 77 || resolver.provider != "test" {
		t.Fatalf("unexpected resolver call: %+v", resolver)
	}
	if gotToken != "resolved-token" || gotProvider != "test" || gotAccountID != 77 {
		t.Fatalf("unexpected credentials: token=%q provider=%q account=%d", gotToken, gotProvider, gotAccountID)
	}
	if got := recorder.steps[0].Output["result"]; got != "ok" {
		t.Fatalf("unexpected output: %v", got)
	}
}

func TestEngineFailsWhenAccountResolutionFails(t *testing.T) {
	catalog := testCatalog(t)
	accountID := int64(77)
	node := nodeModel(2, "node_2", workflow.KindReaction, "record", map[string]any{"value": "x"})
	node.AccountID = &accountID
	graph := testGraph(t, []models.WorkflowNode{
		nodeModel(1, "trigger", workflow.KindAction, "start", nil),
		node,
	}, []models.WorkflowEdge{
		edgeModel(1, 1, 2, ""),
	})

	resolver := &fakeAccountResolver{err: errors.New("workflow: account 77 has no access token")}
	engine := workflow.NewEngine(catalog, workflow.WithAccountResolver(resolver))
	recorder := &recordedSteps{}
	err := engine.Execute(context.Background(), workflow.ExecutionInput{
		WorkflowID:    1,
		RunID:         1,
		UserID:        9,
		TriggerNodeID: 1,
		Event:         workflow.Event{Payload: map[string]any{}},
		Graph:         graph,
	}, recorder)
	if err == nil {
		t.Fatal("expected account resolution failure")
	}
	if len(recorder.steps) != 1 || recorder.steps[0].Status != models.StepFailed {
		t.Fatalf("expected one failed step, got %+v", recorder.steps)
	}
	if recorder.steps[0].Error == "" {
		t.Fatal("failed step should include the resolution error")
	}
}

type fakeAutoAccountResolver struct {
	account      models.OAuthAccount
	accountCalls int
	tokenCalls   int
	token        string
	err          error
}

func (r *fakeAutoAccountResolver) AccountForService(_ context.Context, userID int64, service string) (models.OAuthAccount, error) {
	r.accountCalls++
	account := r.account
	account.UserID = userID
	account.Provider = service
	return account, nil
}

func (r *fakeAutoAccountResolver) AccessToken(_ context.Context, userID, accountID int64, provider string) (string, error) {
	r.tokenCalls++
	if r.err != nil {
		return "", r.err
	}
	return r.token, nil
}

func TestEngineAutoResolvedAccountValidatesAccessToken(t *testing.T) {
	catalog := testCatalog(t)
	var got *workflow.AccountCredentials
	if err := catalog.RegisterReaction(workflow.ReactionDefinition{
		Service:         "test",
		Name:            "auto_account",
		DisplayName:     "Auto account",
		RequiresAccount: true,
		Publishes:       []workflow.Publish{{Key: "result", Type: workflow.PublishString}},
	}, workflow.ReactionFunc(func(_ context.Context, node workflow.NodeContext) (map[string]any, error) {
		got = node.Account
		return map[string]any{"result": "ok"}, nil
	})); err != nil {
		t.Fatal(err)
	}

	graph := testGraph(t, []models.WorkflowNode{
		nodeModel(1, "trigger", workflow.KindAction, "start", nil),
		nodeModel(2, "node_2", workflow.KindReaction, "auto_account", nil),
	}, []models.WorkflowEdge{
		edgeModel(1, 1, 2, ""),
	})
	resolver := &fakeAutoAccountResolver{
		account: models.OAuthAccount{ID: 88},
		token:   "validated-token",
	}
	engine := workflow.NewEngine(catalog, workflow.WithAccountResolver(resolver))
	recorder := &recordedSteps{}
	err := engine.Execute(context.Background(), workflow.ExecutionInput{
		WorkflowID:    1,
		RunID:         1,
		UserID:        9,
		TriggerNodeID: 1,
		Event:         workflow.Event{Payload: map[string]any{}},
		Graph:         graph,
	}, recorder)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if resolver.accountCalls != 1 || resolver.tokenCalls != 1 {
		t.Fatalf("unexpected resolver calls: accounts=%d tokens=%d", resolver.accountCalls, resolver.tokenCalls)
	}
	if got == nil || got.ID != 88 || got.AccessToken != "validated-token" {
		t.Fatalf("unexpected credentials: %+v", got)
	}
}

func TestEngineAutoResolvedAccountRejectsUnusableToken(t *testing.T) {
	catalog := testCatalog(t)
	if err := catalog.RegisterReaction(workflow.ReactionDefinition{
		Service:         "test",
		Name:            "auto_account",
		DisplayName:     "Auto account",
		RequiresAccount: true,
		Publishes:       []workflow.Publish{{Key: "result", Type: workflow.PublishString}},
	}, workflow.ReactionFunc(func(context.Context, workflow.NodeContext) (map[string]any, error) {
		t.Fatal("reaction should not run when the account token is unusable")
		return nil, nil
	})); err != nil {
		t.Fatal(err)
	}

	graph := testGraph(t, []models.WorkflowNode{
		nodeModel(1, "trigger", workflow.KindAction, "start", nil),
		nodeModel(2, "node_2", workflow.KindReaction, "auto_account", nil),
	}, []models.WorkflowEdge{
		edgeModel(1, 1, 2, ""),
	})
	resolver := &fakeAutoAccountResolver{
		account: models.OAuthAccount{ID: 88},
		err:     errors.New("workflow: account 88 access token has expired; relink the provider"),
	}
	engine := workflow.NewEngine(catalog, workflow.WithAccountResolver(resolver))
	recorder := &recordedSteps{}
	err := engine.Execute(context.Background(), workflow.ExecutionInput{
		WorkflowID:    1,
		RunID:         1,
		UserID:        9,
		TriggerNodeID: 1,
		Event:         workflow.Event{Payload: map[string]any{}},
		Graph:         graph,
	}, recorder)
	if err == nil {
		t.Fatal("expected account token validation failure")
	}
	if resolver.tokenCalls != 1 {
		t.Fatalf("expected one token validation call, got %d", resolver.tokenCalls)
	}
	if len(recorder.steps) != 1 || recorder.steps[0].Status != models.StepFailed {
		t.Fatalf("expected one failed step, got %+v", recorder.steps)
	}
}

func TestEngineRequiresResolverForAccountNodes(t *testing.T) {
	accountID := int64(77)
	node := nodeModel(2, "node_2", workflow.KindReaction, "record", map[string]any{"value": "x"})
	node.AccountID = &accountID
	graph := testGraph(t, []models.WorkflowNode{
		nodeModel(1, "trigger", workflow.KindAction, "start", nil),
		node,
	}, []models.WorkflowEdge{
		edgeModel(1, 1, 2, ""),
	})

	recorder, err := execute(t, graph, workflow.Event{Payload: map[string]any{}})
	if err == nil {
		t.Fatal("expected an error without an account resolver")
	}
	if len(recorder.steps) != 1 || recorder.steps[0].Status != models.StepFailed {
		t.Fatalf("expected one failed step, got %+v", recorder.steps)
	}
}
