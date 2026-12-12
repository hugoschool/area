package workflow

import (
	"sort"

	"github.com/hugoschool/area/backend/models"
)

type Position struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type NodeInput struct {
	Ref       string         `json:"ref"`
	Kind      string         `json:"kind"`
	Service   string         `json:"service"`
	Name      string         `json:"name"`
	Params    map[string]any `json:"params"`
	Position  Position       `json:"position"`
	AccountID *int64         `json:"account_id,omitempty"`
}

type EdgeInput struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Branch string `json:"branch,omitempty"`
}

type WorkflowInput struct {
	Name    string      `json:"name"`
	Enabled bool        `json:"enabled"`
	Nodes   []NodeInput `json:"nodes"`
	Edges   []EdgeInput `json:"edges"`
}

type NodeView struct {
	ID        int64          `json:"id"`
	Ref       string         `json:"ref"`
	Kind      string         `json:"kind"`
	Service   string         `json:"service"`
	Name      string         `json:"name"`
	Params    map[string]any `json:"params"`
	Position  Position       `json:"position"`
	AccountID *int64         `json:"account_id,omitempty"`
}

type EdgeView struct {
	ID     int64  `json:"id"`
	Source string `json:"source"`
	Target string `json:"target"`
	Branch string `json:"branch,omitempty"`
}

type WorkflowView struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Enabled    bool       `json:"enabled"`
	CreatedAt  string     `json:"created_at"`
	UpdatedAt  string     `json:"updated_at"`
	Nodes      []NodeView `json:"nodes"`
	Edges      []EdgeView `json:"edges"`
	WebhookURL string     `json:"webhook_url,omitempty"`
}

type WorkflowSummary struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Enabled   bool   `json:"enabled"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

type Graph struct {
	Workflow models.Workflow
	Nodes    []models.WorkflowNode
	Edges    []models.WorkflowEdge

	byID  map[int64]*models.WorkflowNode
	byRef map[string]*models.WorkflowNode
	out   map[int64][]models.WorkflowEdge
	in    map[int64][]models.WorkflowEdge
}

func NewGraph(workflow models.Workflow, nodes []models.WorkflowNode, edges []models.WorkflowEdge) *Graph {
	graph := &Graph{
		Workflow: workflow,
		Nodes:    nodes,
		Edges:    edges,
		byID:     make(map[int64]*models.WorkflowNode, len(nodes)),
		byRef:    make(map[string]*models.WorkflowNode, len(nodes)),
		out:      make(map[int64][]models.WorkflowEdge),
		in:       make(map[int64][]models.WorkflowEdge),
	}
	for index := range nodes {
		node := &nodes[index]
		graph.byID[node.ID] = node
		graph.byRef[node.NodeRef] = node
	}
	for _, edge := range edges {
		graph.out[edge.SourceNodeID] = append(graph.out[edge.SourceNodeID], edge)
		graph.in[edge.TargetNodeID] = append(graph.in[edge.TargetNodeID], edge)
	}
	for id := range graph.out {
		sort.Slice(graph.out[id], func(i, j int) bool {
			return graph.out[id][i].ID < graph.out[id][j].ID
		})
	}
	return graph
}

func (g *Graph) NodeByID(id int64) (*models.WorkflowNode, bool) {
	node, ok := g.byID[id]
	return node, ok
}

func (g *Graph) NodeByRef(ref string) (*models.WorkflowNode, bool) {
	node, ok := g.byRef[ref]
	return node, ok
}

func (g *Graph) Outgoing(nodeID int64) []models.WorkflowEdge {
	return g.out[nodeID]
}

func (g *Graph) Incoming(nodeID int64) []models.WorkflowEdge {
	return g.in[nodeID]
}

func (g *Graph) TriggerNode() (*models.WorkflowNode, bool) {
	for index := range g.Nodes {
		if g.Nodes[index].Kind == KindAction {
			return &g.Nodes[index], true
		}
	}
	return nil, false
}

func (g *Graph) View(baseURL string, webhookToken string) WorkflowView {
	nodes := make([]NodeView, 0, len(g.Nodes))
	for _, node := range g.Nodes {
		nodes = append(nodes, NodeView{
			ID:        node.ID,
			Ref:       node.NodeRef,
			Kind:      node.Kind,
			Service:   node.Service,
			Name:      node.Name,
			Params:    node.Params,
			Position:  Position{X: node.PositionX, Y: node.PositionY},
			AccountID: node.AccountID,
		})
	}

	edges := make([]EdgeView, 0, len(g.Edges))
	for _, edge := range g.Edges {
		source, sourceOK := g.byID[edge.SourceNodeID]
		target, targetOK := g.byID[edge.TargetNodeID]
		if !sourceOK || !targetOK {
			continue
		}
		edges = append(edges, EdgeView{
			ID:     edge.ID,
			Source: source.NodeRef,
			Target: target.NodeRef,
			Branch: edge.Branch,
		})
	}

	view := WorkflowView{
		ID:        g.Workflow.ID,
		Name:      g.Workflow.Name,
		Enabled:   g.Workflow.Enabled,
		CreatedAt: g.Workflow.CreatedAt.UTC().Format("2006-01-02T15:04:05Z07:00"),
		UpdatedAt: g.Workflow.UpdatedAt.UTC().Format("2006-01-02T15:04:05Z07:00"),
		Nodes:     nodes,
		Edges:     edges,
	}
	if webhookToken != "" {
		view.WebhookURL = baseURL + "/webhooks/" + webhookToken
	}
	return view
}
