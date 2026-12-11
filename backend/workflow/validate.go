package workflow

import (
	"regexp"
	"sort"
	"strings"
)

var nodeRefPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)

const (
	maxWorkflowNodes = 200
	maxWorkflowEdges = 500
	maxWorkflowName  = 120
)

type validationNode struct {
	input      NodeInput
	params     []Param
	publishes  []Publish
	out        []EdgeInput
	in         []EdgeInput
	parentRefs []string
}

func ValidateWorkflow(input WorkflowInput, catalog *Catalog, executable bool) error {
	validation := &ValidationError{}

	name := strings.TrimSpace(input.Name)
	if name == "" {
		validation.add("workflow name is required")
	}
	if len(name) > maxWorkflowName {
		validation.add("workflow name must be at most %d characters", maxWorkflowName)
	}
	if len(input.Nodes) > maxWorkflowNodes {
		validation.add("workflow has too many nodes (max %d)", maxWorkflowNodes)
	}
	if len(input.Edges) > maxWorkflowEdges {
		validation.add("workflow has too many edges (max %d)", maxWorkflowEdges)
	}

	nodes := make(map[string]*validationNode, len(input.Nodes))
	order := make([]string, 0, len(input.Nodes))
	for index, node := range input.Nodes {
		ref := strings.TrimSpace(node.Ref)
		if !nodeRefPattern.MatchString(ref) {
			validation.add("node %d has invalid ref %q", index, node.Ref)
			continue
		}
		if _, exists := nodes[ref]; exists {
			validation.add("node ref %q is used twice", ref)
			continue
		}

		node.Ref = ref
		switch node.Kind {
		case KindAction, KindCondition, KindReaction:
		default:
			validation.add("node %q has unknown kind %q", ref, node.Kind)
			continue
		}

		params, publishes, ok := definitionForNode(catalog, node.Kind, node.Service, node.Name)
		if !ok {
			validation.add("node %q references unknown %s %s/%s", ref, node.Kind, node.Service, node.Name)
			continue
		}

		merged := ApplyDefaults(params, node.Params)
		if problems := ValidateParams(params, merged); len(problems) > 0 {
			for _, problem := range problems {
				validation.add("node %q: %s", ref, problem)
			}
		}
		node.Params = merged

		vnode := &validationNode{
			input:     node,
			params:    params,
			publishes: publishes,
		}
		nodes[ref] = vnode
		order = append(order, ref)
	}

	edgeKeys := make(map[string]bool, len(input.Edges))
	for index, edge := range input.Edges {
		sourceRef := strings.TrimSpace(edge.Source)
		targetRef := strings.TrimSpace(edge.Target)
		branch := edge.Branch

		if branch != BranchNone && branch != BranchTrue && branch != BranchFalse {
			validation.add("edge %d has invalid branch %q", index, branch)
		}
		if sourceRef == targetRef {
			validation.add("edge %d links node %q to itself", index, sourceRef)
		}
		source, sourceOK := nodes[sourceRef]
		target, targetOK := nodes[targetRef]
		if !sourceOK {
			validation.add("edge %d has unknown source %q", index, sourceRef)
		}
		if !targetOK {
			validation.add("edge %d has unknown target %q", index, targetRef)
		}
		if !sourceOK || !targetOK {
			continue
		}

		if source.input.Kind == KindCondition {
			if branch != BranchTrue && branch != BranchFalse {
				validation.add("edge %d leaves condition %q without a true/false branch", index, sourceRef)
			}
		} else if branch != BranchNone {
			validation.add("edge %d leaves %s node %q with a branch", index, source.input.Kind, sourceRef)
		}

		key := sourceRef + "\x00" + targetRef + "\x00" + branch
		if edgeKeys[key] {
			validation.add("edge %q -> %q (%s) is declared twice", sourceRef, targetRef, branch)
			continue
		}
		edgeKeys[key] = true
		source.out = append(source.out, edge)
		target.in = append(target.in, edge)
		target.parentRefs = append(target.parentRefs, sourceRef)
	}

	if executable {
		validateExecutable(validation, nodes, order)
	}

	validateReferences(validation, nodes, order)

	if len(validation.Problems) > 0 {
		return validation
	}
	return nil
}

func validateExecutable(validation *ValidationError, nodes map[string]*validationNode, order []string) {
	var actions []string
	var conditions []string
	var reactions []string
	for _, ref := range order {
		switch nodes[ref].input.Kind {
		case KindAction:
			actions = append(actions, ref)
		case KindCondition:
			conditions = append(conditions, ref)
		case KindReaction:
			reactions = append(reactions, ref)
		}
	}

	if len(actions) != 1 {
		validation.add("workflow must have exactly one action, found %d", len(actions))
	}
	if len(conditions) > 1 {
		validation.add("workflow may have at most one condition, found %d", len(conditions))
	}
	if len(reactions) == 0 {
		validation.add("workflow must have at least one reaction")
	}
	if len(actions) != 1 || len(nodes) == 0 {
		return
	}

	triggerRef := actions[0]
	if triggerRef != TriggerRef {
		validation.add("the action node ref must be %q, got %q", TriggerRef, triggerRef)
	}

	for _, ref := range order {
		node := nodes[ref]
		indegree := len(node.in)
		outdegree := len(node.out)

		if node.input.Kind == KindAction && indegree > 0 {
			validation.add("action %q must not have incoming edges", ref)
		}
		if node.input.Kind != KindAction && indegree != 1 {
			validation.add("%s %q must have exactly one incoming edge, found %d", node.input.Kind, ref, indegree)
		}
		if node.input.Kind == KindCondition {
			if outdegree != 2 {
				validation.add("condition %q must have exactly two outgoing edges, found %d", ref, outdegree)
			}
			var trueEdges, falseEdges []EdgeInput
			for _, edge := range node.out {
				switch edge.Branch {
				case BranchTrue:
					trueEdges = append(trueEdges, edge)
				case BranchFalse:
					falseEdges = append(falseEdges, edge)
				}
			}
			if len(trueEdges) != 1 {
				validation.add("condition %q must have exactly one true edge, found %d", ref, len(trueEdges))
			}
			if len(falseEdges) != 1 {
				validation.add("condition %q must have exactly one false edge, found %d", ref, len(falseEdges))
			}
			if len(trueEdges) == 1 && len(falseEdges) == 1 && trueEdges[0].Target == falseEdges[0].Target {
				validation.add("condition %q sends both branches to %q; branches must not merge", ref, trueEdges[0].Target)
			}
			for _, edge := range node.out {
				target, ok := nodes[edge.Target]
				if !ok {
					continue
				}
				if target.input.Kind != KindReaction {
					validation.add("condition %q branch %s must start with a reaction", ref, edge.Branch)
				}
			}
		} else if outdegree > 1 {
			validation.add("%s %q must have at most one outgoing edge, found %d", node.input.Kind, ref, outdegree)
		}

		if node.input.Kind == KindReaction && outdegree == 0 && len(node.in) == 0 {
			validation.add("reaction %q is unreachable", ref)
		}
	}

	reachable := make(map[string]bool, len(nodes))
	queue := []string{triggerRef}
	for len(queue) > 0 {
		ref := queue[0]
		queue = queue[1:]
		if reachable[ref] {
			continue
		}
		reachable[ref] = true
		for _, edge := range nodes[ref].out {
			queue = append(queue, edge.Target)
		}
	}
	for _, ref := range order {
		if !reachable[ref] {
			validation.add("%s %q is not reachable from the trigger", nodes[ref].input.Kind, ref)
		}
	}
}

func validateReferences(validation *ValidationError, nodes map[string]*validationNode, order []string) {
	for _, ref := range order {
		node := nodes[ref]
		ancestors := ancestorRefs(nodes, ref)

		if node.input.Kind == KindCondition {
			rawPath, ok := node.input.Params["path"].(string)
			if ok && strings.TrimSpace(rawPath) != "" {
				path, err := ParsePath(rawPath)
				if err != nil {
					validation.add("condition %q has invalid path: %v", ref, err)
				} else {
					validateReference(validation, nodes, ancestors, ref, path[0], path[1:])
				}
			}
		}

		for _, text := range collectStrings(node.input.Params) {
			templates, err := ParseTemplate(text)
			if err != nil {
				validation.add("node %q has invalid template: %v", ref, err)
				continue
			}
			for _, template := range templates {
				if node.input.Kind == KindCondition && template.Root == ref && len(template.Path) > 0 && template.Path[0] == "path" {
					continue
				}
				validateReference(validation, nodes, ancestors, ref, template.Root, template.Path)
			}
		}
	}
}

func validateReference(validation *ValidationError, nodes map[string]*validationNode, ancestors map[string]bool, currentRef, root string, path []string) {
	if !ancestors[root] {
		validation.add("node %q references %q, which is not an earlier node", currentRef, root)
		return
	}
	rootNode, ok := nodes[root]
	if !ok {
		validation.add("node %q references unknown node %q", currentRef, root)
		return
	}
	if rootNode.input.Kind == KindAction && root != TriggerRef {
		validation.add("node %q references action %q, but the trigger ref is %q", currentRef, root, TriggerRef)
	}
	if len(path) == 0 {
		validation.add("node %q references node %q without a key", currentRef, root)
		return
	}

	publish, ok := publishedKey(rootNode.publishes, path[0])
	if !ok {
		validation.add("node %q references undeclared key %q on node %q", currentRef, path[0], root)
		return
	}
	if len(path) > 1 {
		switch publish.Type {
		case PublishObject, PublishArray, PublishAny:
		default:
			validation.add("node %q references nested key %q on %s value %q", currentRef, strings.Join(path, "."), publish.Type, path[0])
		}
	}
}

func ancestorRefs(nodes map[string]*validationNode, ref string) map[string]bool {
	ancestors := make(map[string]bool)
	seen := make(map[string]bool)
	var walk func(string)
	walk = func(current string) {
		if seen[current] {
			return
		}
		seen[current] = true
		node, ok := nodes[current]
		if !ok {
			return
		}
		for _, parent := range node.parentRefs {
			ancestors[parent] = true
			walk(parent)
		}
	}
	walk(ref)
	return ancestors
}

func collectStrings(value any) []string {
	var out []string
	var walk func(any)
	walk = func(current any) {
		switch typed := current.(type) {
		case string:
			out = append(out, typed)
		case map[string]any:
			keys := make([]string, 0, len(typed))
			for key := range typed {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				walk(typed[key])
			}
		case []any:
			for _, item := range typed {
				walk(item)
			}
		}
	}
	walk(value)
	return out
}
