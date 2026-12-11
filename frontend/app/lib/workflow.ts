import type { Edge, Node } from "@xyflow/react";
import { type CatalogNode, getCatalogNode } from "~/lib/catalog";

export interface WorkflowNodeConfig {
    id: string;
    catalogId: string;
    position: { x: number; y: number };
    params: Record<string, string | boolean>;
}

/**
 * A user-drawn connection between two nodes. Edges are authored by hand on the
 * canvas; they are the source of truth for how actions relate to the trigger.
 */
export interface WorkflowConnection {
    source: string;
    target: string;
}

export interface Workflow {
    id: string;
    name: string;
    enabled: boolean;
    trigger: WorkflowNodeConfig;
    actions: WorkflowNodeConfig[];
    connections: WorkflowConnection[];
    createdAt: string;
    updatedAt: string;
}

/**
 * Editable representation used by the editor. A trigger may be absent while the
 * user is still composing the workflow, so it is kept separate from the canonical
 * `Workflow` shape to avoid handing invalid payloads to the API layer.
 */
export interface DraftWorkflow {
    id: string;
    name: string;
    enabled: boolean;
    trigger?: WorkflowNodeConfig;
    actions: WorkflowNodeConfig[];
    connections: WorkflowConnection[];
    createdAt: string;
    updatedAt: string;
}

export type FlowNodeData = {
    catalog: CatalogNode;
    params: Record<string, string | boolean>;
};

export type FlowNode = Node<FlowNodeData, "trigger" | "action">;
export type FlowEdge = Edge;

export const NODE_HORIZONTAL_GAP = 320;
export const NODE_VERTICAL_GAP = 160;
const ORIGIN = { x: 80, y: 80 };

export function createWorkflowNode(
    catalogId: string,
    position: { x: number; y: number },
): WorkflowNodeConfig {
    const catalog = getCatalogNode(catalogId);
    const params: Record<string, string | boolean> = {};
    for (const field of catalog?.fields ?? []) {
        params[field.key] = field.type === "boolean" ? false : "";
    }
    return {
        id: crypto.randomUUID(),
        catalogId,
        position,
        params,
    };
}

/**
 * Pick a free-ish spot for a freshly dropped node. Counts the existing nodes so
 * additions do not stack on top of one another, spawning a new column every
 * few nodes.
 */
export function nextNodePosition(nodeCount: number) {
    const column = Math.floor(nodeCount / 3);
    const row = nodeCount % 3;
    return {
        x: ORIGIN.x + NODE_HORIZONTAL_GAP * column,
        y: ORIGIN.y + NODE_VERTICAL_GAP * row,
    };
}

function configToFlowNode(
    config: WorkflowNodeConfig,
    category: "trigger" | "action",
): FlowNode {
    const catalog = getCatalogNode(config.catalogId);
    return {
        id: config.id,
        type: category,
        position: config.position,
        data: {
            catalog:
                catalog ??
                ({
                    id: config.catalogId,
                    serviceId: "unknown",
                    serviceName: "Unknown",
                    category,
                    nameKey: config.catalogId,
                    descriptionKey: "",
                    fields: [],
                    outputs: [],
                } satisfies CatalogNode),
            params: config.params,
        },
    };
}

export function workflowToFlow(draft: DraftWorkflow): {
    nodes: FlowNode[];
    edges: FlowEdge[];
} {
    const nodes: FlowNode[] = [];
    if (draft.trigger) {
        nodes.push(configToFlowNode(draft.trigger, "trigger"));
    }
    for (const action of draft.actions) {
        nodes.push(configToFlowNode(action, "action"));
    }

    const edges: FlowEdge[] = draft.connections.map((connection) => ({
        id: edgeId(connection),
        source: connection.source,
        target: connection.target,
    }));

    return { nodes, edges };
}

export function edgeId(connection: WorkflowConnection): string {
    return `e-${connection.source}-${connection.target}`;
}

/**
 * Fold the current canvas state (nodes + edges) back into the draft. Nodes keep
 * their own identity; edges are taken verbatim from what the user drew, minus
 * any that reference a node that no longer exists.
 */
export function flowToWorkflow(
    nodes: FlowNode[],
    edges: FlowEdge[],
    base: DraftWorkflow,
): DraftWorkflow {
    const triggerNode = nodes.find((node) => node.type === "trigger");
    const actionNodes = nodes.filter((node) => node.type === "action");

    const toConfig = (node: FlowNode): WorkflowNodeConfig => ({
        id: node.id,
        catalogId: node.data.catalog.id,
        position: node.position,
        params: node.data.params,
    });

    const existingIds = new Set(nodes.map((node) => node.id));
    const connections: WorkflowConnection[] = [];
    const seen = new Set<string>();
    for (const edge of edges) {
        if (!existingIds.has(edge.source) || !existingIds.has(edge.target)) {
            continue;
        }
        const id = edgeId({ source: edge.source, target: edge.target });
        if (seen.has(id)) continue;
        seen.add(id);
        connections.push({ source: edge.source, target: edge.target });
    }

    return {
        id: base.id,
        name: base.name,
        enabled: base.enabled,
        trigger: triggerNode ? toConfig(triggerNode) : undefined,
        actions: actionNodes.map(toConfig),
        connections,
        createdAt: base.createdAt,
        updatedAt: base.updatedAt,
    };
}

export function draftToWorkflow(draft: DraftWorkflow): Workflow {
    if (!draft.trigger) {
        throw new Error("cannot serialize a workflow without a trigger");
    }
    return {
        id: draft.id,
        name: draft.name,
        enabled: draft.enabled,
        trigger: draft.trigger,
        actions: draft.actions,
        connections: draft.connections,
        createdAt: draft.createdAt,
        updatedAt: draft.updatedAt,
    };
}

export function workflowToDraft(workflow: Workflow): DraftWorkflow {
    return { ...workflow, connections: workflow.connections ?? [] };
}

/** Node ids reachable from the trigger following the user's connections. */
export function reachableFromTrigger(draft: DraftWorkflow): Set<string> {
    const reachable = new Set<string>();
    if (!draft.trigger) return reachable;
    const outgoing = new Map<string, string[]>();
    for (const connection of draft.connections) {
        const list = outgoing.get(connection.source) ?? [];
        list.push(connection.target);
        outgoing.set(connection.source, list);
    }
    const stack = [draft.trigger.id];
    while (stack.length > 0) {
        const current = stack.pop();
        if (!current || reachable.has(current)) continue;
        reachable.add(current);
        for (const next of outgoing.get(current) ?? []) {
            if (!reachable.has(next)) stack.push(next);
        }
    }
    return reachable;
}

export interface ValidationIssue {
    level: "error" | "warn";
    key: string;
    values?: Record<string, string>;
}

export function validateWorkflow(draft: DraftWorkflow): ValidationIssue[] {
    const issues: ValidationIssue[] = [];

    if (draft.name.trim() === "") {
        issues.push({ level: "error", key: "build.errors.nameRequired" });
    }

    if (!draft.trigger) {
        issues.push({ level: "error", key: "build.errors.triggerRequired" });
    }

    if (draft.actions.length === 0) {
        issues.push({ level: "error", key: "build.errors.actionRequired" });
    }

    const configs = [
        ...(draft.trigger ? [draft.trigger] : []),
        ...draft.actions,
    ];

    for (const config of configs) {
        const catalog = getCatalogNode(config.catalogId);
        if (!catalog) {
            issues.push({
                level: "warn",
                key: "build.warnings.unknownCatalog",
                values: { node: config.catalogId },
            });
            continue;
        }
        for (const field of catalog.fields) {
            if (!field.required) continue;
            const value = config.params[field.key];
            if (typeof value !== "string" || value.trim() === "") {
                issues.push({
                    level: "error",
                    key: "build.errors.paramRequired",
                    values: { node: catalog.nameKey, field: field.labelKey },
                });
            }
        }
    }

    // Because connections are drawn by hand, flag actions the trigger never reaches.
    if (draft.trigger) {
        const reachable = reachableFromTrigger(draft);
        for (const action of draft.actions) {
            if (!reachable.has(action.id)) {
                issues.push({
                    level: "warn",
                    key: "build.warnings.unconnectedAction",
                    values: {
                        node:
                            getCatalogNode(action.catalogId)?.nameKey ??
                            action.catalogId,
                    },
                });
            }
        }
    }

    const seen = new Set<string>();
    for (const action of draft.actions) {
        const signature = `${action.catalogId}:${JSON.stringify(action.params)}`;
        if (seen.has(signature)) {
            issues.push({
                level: "warn",
                key: "build.warnings.duplicateAction",
            });
        }
        seen.add(signature);
    }

    return issues;
}
