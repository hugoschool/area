import type { Connection, Edge, Node } from "@xyflow/react";
import {
    type CatalogCapability,
    type CatalogIndex,
    type CatalogParam,
    capabilityNameKey,
    findCapability,
    type JsonValue,
    type NodeKind,
    paramLabelKey,
} from "~/lib/catalog";

export type { JsonValue, NodeKind };

export type Branch = "true" | "false";

export interface WorkflowNode {
    ref: string;
    kind: NodeKind;
    service: string;
    name: string;
    params: Record<string, JsonValue>;
    position: { x: number; y: number };
    accountId?: number;
}

export interface WorkflowEdge {
    source: string;
    target: string;
    branch?: Branch;
}

export interface DraftWorkflow {
    id: number | null;
    name: string;
    enabled: boolean;
    nodes: WorkflowNode[];
    edges: WorkflowEdge[];
}

export interface WorkflowInput {
    name: string;
    enabled: boolean;
    nodes: WorkflowNode[];
    edges: WorkflowEdge[];
}

export interface WorkflowNodeView extends WorkflowNode {
    id: number;
}

export interface WorkflowEdgeView extends WorkflowEdge {
    id: number;
}

export interface WorkflowView {
    id: number;
    name: string;
    enabled: boolean;
    createdAt: string;
    updatedAt: string;
    webhookUrl?: string;
    nodes: WorkflowNodeView[];
    edges: WorkflowEdgeView[];
}

export interface WorkflowSummary {
    id: number;
    name: string;
    enabled: boolean;
    createdAt: string;
    updatedAt: string;
}

export type RunStatus = "pending" | "running" | "succeeded" | "failed";
export type StepStatus = "succeeded" | "failed" | "skipped";

export interface WorkflowRun {
    id: number;
    workflowId: number;
    triggerSource: string;
    eventKey: string;
    payload: Record<string, JsonValue>;
    status: RunStatus;
    error: string;
    startedAt?: string;
    finishedAt?: string;
    createdAt: string;
}

export interface WorkflowRunStep {
    id: number;
    runId: number;
    nodeRef: string;
    kind: NodeKind;
    service: string;
    name: string;
    status: StepStatus;
    output: JsonValue;
    error: string;
    startedAt: string;
    finishedAt?: string;
}

export interface RunDetail {
    run: WorkflowRun;
    steps: WorkflowRunStep[];
}

export interface FlowNodeData {
    capability: CatalogCapability;
    params: Record<string, JsonValue>;
    accountId?: number;
    [key: string]: unknown;
}

export type FlowNode = Node<FlowNodeData, "trigger" | "condition" | "reaction">;
export type FlowEdge = Edge;

export interface ValidationIssue {
    level: "error" | "warn";
    key: string;
    values?: Record<string, string>;
}

export const NODE_HORIZONTAL_GAP = 320;
export const NODE_VERTICAL_GAP = 160;
const ORIGIN = { x: 80, y: 80 };
const NODE_REF_PATTERN = /^[A-Za-z][A-Za-z0-9_]{0,63}$/;
const TEMPLATE_PATTERN = /\{\{([^{}]*)\}\}/g;
const PATH_PATTERN = /^[A-Za-z][A-Za-z0-9_]*(?:\.[A-Za-z0-9_]+)*$/;

export function emptyDraft(): DraftWorkflow {
    return {
        id: null,
        name: "",
        enabled: true,
        nodes: [],
        edges: [],
    };
}

export function isTriggerNode(node: WorkflowNode): boolean {
    return node.kind === "action" && node.ref === "trigger";
}

export function triggerNode(draft: DraftWorkflow): WorkflowNode | undefined {
    return draft.nodes.find(isTriggerNode);
}

export function nodeByRef(
    draft: DraftWorkflow,
    ref: string,
): WorkflowNode | undefined {
    return draft.nodes.find((node) => node.ref === ref);
}

export function nextNodePosition(nodeCount: number) {
    const column = Math.floor(nodeCount / 3);
    const row = nodeCount % 3;
    return {
        x: ORIGIN.x + NODE_HORIZONTAL_GAP * column,
        y: ORIGIN.y + NODE_VERTICAL_GAP * row,
    };
}

export function nextNodeRef(nodes: WorkflowNode[]): string {
    let max = 1;
    for (const node of nodes) {
        const match = /^node_(\d+)$/.exec(node.ref);
        if (match) {
            max = Math.max(max, Number(match[1]));
        }
    }
    return `node_${max + 1}`;
}

function cloneJson(value: JsonValue): JsonValue {
    return JSON.parse(JSON.stringify(value)) as JsonValue;
}

export function defaultParams(
    capability: CatalogCapability,
): Record<string, JsonValue> {
    const params: Record<string, JsonValue> = {};
    for (const param of capability.params) {
        if (param.default !== undefined) {
            params[param.key] = cloneJson(param.default);
        } else if (param.type === "boolean") {
            params[param.key] = false;
        } else if (
            param.type === "string" ||
            param.type === "text" ||
            param.type === "url" ||
            param.type === "select"
        ) {
            params[param.key] = "";
        }
    }
    return params;
}

export function createWorkflowNode(
    capability: CatalogCapability,
    existingNodes: WorkflowNode[],
    position?: { x: number; y: number },
): WorkflowNode {
    return {
        ref:
            capability.kind === "action"
                ? "trigger"
                : nextNodeRef(existingNodes),
        kind: capability.kind,
        service: capability.service,
        name: capability.name,
        params: defaultParams(capability),
        position: position ?? nextNodePosition(existingNodes.length),
    };
}

function fallbackCapability(node: WorkflowNode): CatalogCapability {
    return {
        kind: node.kind,
        service: node.service,
        name: node.name,
        displayName: `${node.service}/${node.name}`,
        params: [],
        publishes: [],
    };
}

export function edgeId(
    edge: Pick<WorkflowEdge, "source" | "target" | "branch">,
): string {
    return `e-${edge.source}-${edge.target}-${edge.branch ?? "none"}`;
}

export function branchOfEdge(edge: FlowEdge): Branch | undefined {
    const value = edge.data?.branch;
    if (value === "true" || value === "false") return value;
    if (edge.sourceHandle === "true" || edge.sourceHandle === "false") {
        return edge.sourceHandle;
    }
    return undefined;
}

export function draftToFlow(
    draft: DraftWorkflow,
    index: CatalogIndex | null,
    selectedRef: string | null = null,
): { nodes: FlowNode[]; edges: FlowEdge[] } {
    const nodes: FlowNode[] = draft.nodes.map((node) => {
        const capability =
            findCapability(index, node.kind, node.service, node.name) ??
            fallbackCapability(node);
        return {
            id: node.ref,
            type: node.kind === "action" ? "trigger" : node.kind,
            position: node.position,
            selected: node.ref === selectedRef,
            data: {
                capability,
                params: node.params,
                ...(node.accountId !== undefined
                    ? { accountId: node.accountId }
                    : {}),
            },
        };
    });

    const edges: FlowEdge[] = draft.edges.map((edge) => ({
        id: edgeId(edge),
        source: edge.source,
        target: edge.target,
        sourceHandle: edge.branch ?? undefined,
        label: edge.branch ?? undefined,
        data: { branch: edge.branch },
        type: "smoothstep",
    }));

    return { nodes, edges };
}

export function flowToDraft(
    nodes: FlowNode[],
    edges: FlowEdge[],
    base: DraftWorkflow,
): DraftWorkflow {
    const refs = new Set(nodes.map((node) => node.id));
    const workflowNodes: WorkflowNode[] = nodes.map((node) => ({
        ref: node.id,
        kind: node.data.capability.kind,
        service: node.data.capability.service,
        name: node.data.capability.name,
        params: node.data.params,
        position: node.position,
        ...(node.data.accountId !== undefined
            ? { accountId: node.data.accountId }
            : {}),
    }));

    const workflowEdges: WorkflowEdge[] = [];
    const seen = new Set<string>();
    for (const edge of edges) {
        if (!refs.has(edge.source) || !refs.has(edge.target)) continue;
        const branch = branchOfEdge(edge);
        const value: WorkflowEdge = {
            source: edge.source,
            target: edge.target,
            ...(branch ? { branch } : {}),
        };
        const id = edgeId(value);
        if (seen.has(id)) continue;
        seen.add(id);
        workflowEdges.push(value);
    }

    return {
        ...base,
        nodes: workflowNodes,
        edges: workflowEdges,
    };
}

export function viewToDraft(view: WorkflowView): DraftWorkflow {
    return {
        id: view.id,
        name: view.name,
        enabled: view.enabled,
        nodes: view.nodes.map((node) => ({
            ref: node.ref,
            kind: node.kind,
            service: node.service,
            name: node.name,
            params: node.params,
            position: node.position,
            ...(node.accountId !== undefined
                ? { accountId: node.accountId }
                : {}),
        })),
        edges: view.edges.map((edge) => ({
            source: edge.source,
            target: edge.target,
            ...(edge.branch ? { branch: edge.branch } : {}),
        })),
    };
}

export function draftToInput(draft: DraftWorkflow): WorkflowInput {
    return {
        name: draft.name,
        enabled: draft.enabled,
        nodes: draft.nodes,
        edges: draft.edges,
    };
}

function error(key: string, values?: Record<string, string>): ValidationIssue {
    return { level: "error", key, values };
}

function warning(
    key: string,
    values?: Record<string, string>,
): ValidationIssue {
    return { level: "warn", key, values };
}

function capabilityFor(
    index: CatalogIndex | null,
    node: WorkflowNode,
): CatalogCapability | undefined {
    return findCapability(index, node.kind, node.service, node.name);
}

function isBlank(value: JsonValue | undefined): boolean {
    return (
        value === undefined ||
        value === null ||
        (typeof value === "string" && value.trim() === "")
    );
}

function validateParamValue(
    capability: CatalogCapability,
    param: CatalogParam,
    value: JsonValue | undefined,
): ValidationIssue | null {
    const values = {
        node: capabilityNameKey(capability),
        field: paramLabelKey(capability, param),
    };

    if (isBlank(value)) {
        return param.required
            ? error("build.errors.paramRequired", values)
            : null;
    }

    switch (param.type) {
        case "string":
        case "text":
        case "select":
            if (typeof value !== "string") {
                return error("build.errors.paramType", values);
            }
            if (
                param.type === "select" &&
                value !== "" &&
                !(param.options ?? []).some((option) => option.value === value)
            ) {
                return error("build.errors.paramOption", values);
            }
            return null;
        case "url": {
            if (typeof value !== "string") {
                return error("build.errors.paramType", values);
            }
            if (value.includes("{{")) {
                return error("build.errors.paramStaticUrl", values);
            }
            try {
                const parsed = new URL(value);
                if (
                    parsed.protocol !== "http:" &&
                    parsed.protocol !== "https:"
                ) {
                    return error("build.errors.paramUrl", values);
                }
            } catch {
                return error("build.errors.paramUrl", values);
            }
            return null;
        }
        case "number":
            if (typeof value !== "number" || !Number.isFinite(value)) {
                return error("build.errors.paramType", values);
            }
            if (param.min !== undefined && value < param.min) {
                return error("build.errors.paramMin", values);
            }
            if (param.max !== undefined && value > param.max) {
                return error("build.errors.paramMax", values);
            }
            return null;
        case "boolean":
            return typeof value === "boolean"
                ? null
                : error("build.errors.paramType", values);
        case "json":
            return null;
        default:
            return null;
    }
}

function collectStrings(value: JsonValue | undefined, out: string[] = []) {
    if (typeof value === "string") {
        out.push(value);
    } else if (Array.isArray(value)) {
        for (const item of value) collectStrings(item, out);
    } else if (value && typeof value === "object") {
        for (const item of Object.values(value)) collectStrings(item, out);
    }
    return out;
}

function parsePath(raw: string): { root: string; path: string[] } | null {
    const trimmed = raw.trim();
    if (!PATH_PATTERN.test(trimmed)) return null;
    const [root, ...path] = trimmed.split(".");
    return { root, path };
}

function validateReference(
    node: WorkflowNode,
    root: string,
    path: string[],
    ancestors: Set<string>,
    nodesByRef: Map<string, WorkflowNode>,
    index: CatalogIndex | null,
): ValidationIssue | null {
    const values = { ref: node.ref, root };
    if (!ancestors.has(root)) {
        return error("build.errors.templateRoot", values);
    }
    const rootNode = nodesByRef.get(root);
    if (!rootNode) {
        return error("build.errors.templateRoot", values);
    }
    if (rootNode.kind === "action" && root !== "trigger") {
        return error("build.errors.templateRoot", values);
    }
    const capability = capabilityFor(index, rootNode);
    if (!capability) return null;

    if (path.length === 0) {
        return error("build.errors.templateKey", { ...values, key: "" });
    }
    const publish = capability.publishes.find((item) => item.key === path[0]);
    if (!publish) {
        return error("build.errors.templateKey", {
            ...values,
            key: path[0],
        });
    }
    if (
        path.length > 1 &&
        publish.type !== "object" &&
        publish.type !== "array" &&
        publish.type !== "any"
    ) {
        return error("build.errors.templateNested", {
            ref: node.ref,
            key: path.join("."),
        });
    }
    return null;
}

function validateTemplate(
    text: string,
    node: WorkflowNode,
    ancestors: Set<string>,
    nodesByRef: Map<string, WorkflowNode>,
    index: CatalogIndex | null,
): ValidationIssue[] {
    const issues: ValidationIssue[] = [];
    const matches = [...text.matchAll(TEMPLATE_PATTERN)];
    const opens = (text.match(/\{\{/g) ?? []).length;
    const closes = (text.match(/\}\}/g) ?? []).length;
    if (opens !== closes || matches.length !== opens) {
        issues.push(error("build.errors.templateSyntax", { ref: node.ref }));
        return issues;
    }
    for (const match of matches) {
        const parsed = parsePath(match[1]);
        if (!parsed) {
            issues.push(
                error("build.errors.templateSyntax", { ref: node.ref }),
            );
            continue;
        }
        const issue = validateReference(
            node,
            parsed.root,
            parsed.path,
            ancestors,
            nodesByRef,
            index,
        );
        if (issue) issues.push(issue);
    }
    return issues;
}

export function validateDraft(
    draft: DraftWorkflow,
    index: CatalogIndex | null,
): ValidationIssue[] {
    const issues: ValidationIssue[] = [];
    if (draft.name.trim() === "") {
        issues.push(error("build.errors.nameRequired"));
    }

    const nodesByRef = new Map<string, WorkflowNode>();
    for (const node of draft.nodes) {
        if (nodesByRef.has(node.ref)) {
            issues.push(error("build.errors.duplicateRef", { ref: node.ref }));
            continue;
        }
        nodesByRef.set(node.ref, node);
        if (!NODE_REF_PATTERN.test(node.ref)) {
            issues.push(error("build.errors.invalidRef", { ref: node.ref }));
        }
        if (node.kind === "action" && node.ref !== "trigger") {
            issues.push(error("build.errors.triggerRef", { ref: node.ref }));
        }
    }

    const incoming = new Map<string, WorkflowEdge[]>();
    const outgoing = new Map<string, WorkflowEdge[]>();
    for (const edge of draft.edges) {
        const entry = incoming.get(edge.target) ?? [];
        entry.push(edge);
        incoming.set(edge.target, entry);
        const out = outgoing.get(edge.source) ?? [];
        out.push(edge);
        outgoing.set(edge.source, out);
    }

    function ancestorsOf(ref: string): Set<string> {
        const result = new Set<string>();
        const stack = [...(incoming.get(ref) ?? []).map((edge) => edge.source)];
        while (stack.length > 0) {
            const current = stack.pop();
            if (!current || result.has(current)) continue;
            result.add(current);
            for (const edge of incoming.get(current) ?? []) {
                if (!result.has(edge.source)) stack.push(edge.source);
            }
        }
        return result;
    }

    for (const node of draft.nodes) {
        const capability = capabilityFor(index, node);
        if (!capability) {
            issues.push(
                error("build.errors.unknownCapability", { ref: node.ref }),
            );
            continue;
        }

        const knownParams = new Set(
            capability.params.map((param) => param.key),
        );
        for (const key of Object.keys(node.params)) {
            if (!knownParams.has(key)) {
                issues.push(
                    error("build.errors.unknownParam", {
                        ref: node.ref,
                        field: key,
                    }),
                );
            }
        }

        for (const param of capability.params) {
            const issue = validateParamValue(
                capability,
                param,
                node.params[param.key],
            );
            if (issue) issues.push(issue);
        }

        const ancestors = ancestorsOf(node.ref);
        if (node.kind === "condition") {
            const rawPath = node.params.path;
            if (typeof rawPath === "string" && rawPath.trim() !== "") {
                const parsed = parsePath(rawPath);
                if (!parsed) {
                    issues.push(
                        error("build.errors.paramPath", {
                            node: capabilityNameKey(capability),
                            field: paramLabelKey(
                                capability,
                                capability.params.find(
                                    (param) => param.key === "path",
                                ) ?? {
                                    key: "path",
                                    type: "string",
                                    required: true,
                                },
                            ),
                        }),
                    );
                } else {
                    const issue = validateReference(
                        node,
                        parsed.root,
                        parsed.path,
                        ancestors,
                        nodesByRef,
                        index,
                    );
                    if (issue) issues.push(issue);
                }
            }
        }

        for (const [key, value] of Object.entries(node.params)) {
            if (node.kind === "condition" && key === "path") continue;
            for (const text of collectStrings(value)) {
                issues.push(
                    ...validateTemplate(
                        text,
                        node,
                        ancestors,
                        nodesByRef,
                        index,
                    ),
                );
            }
        }
    }

    const actions = draft.nodes.filter((node) => node.kind === "action");
    const conditions = draft.nodes.filter((node) => node.kind === "condition");
    const reactions = draft.nodes.filter((node) => node.kind === "reaction");

    if (actions.length !== 1) {
        issues.push(error("build.errors.triggerRequired"));
    }
    if (conditions.length > 1) {
        issues.push(error("build.errors.conditionLimit"));
    }
    if (reactions.length === 0) {
        issues.push(error("build.errors.reactionRequired"));
    }

    const edgeKeys = new Set<string>();
    for (const edge of draft.edges) {
        const source = nodesByRef.get(edge.source);
        const target = nodesByRef.get(edge.target);
        if (!source || !target) {
            issues.push(
                error("build.errors.edgeUnknown", {
                    source: edge.source,
                    target: edge.target,
                }),
            );
            continue;
        }
        if (edge.source === edge.target) {
            issues.push(error("build.errors.edgeSelf", { ref: edge.source }));
            continue;
        }
        const key = edgeId(edge);
        if (edgeKeys.has(key)) {
            issues.push(error("build.errors.edgeDuplicate"));
            continue;
        }
        edgeKeys.add(key);

        if (source.kind === "condition") {
            if (edge.branch !== "true" && edge.branch !== "false") {
                issues.push(
                    error("build.errors.edgeBranchRequired", {
                        ref: source.ref,
                    }),
                );
            }
            if (target.kind !== "reaction") {
                issues.push(
                    error("build.errors.branchTarget", {
                        ref: source.ref,
                    }),
                );
            }
        } else if (edge.branch !== undefined) {
            issues.push(error("build.errors.edgeBranch", { ref: source.ref }));
        }
    }

    for (const node of draft.nodes) {
        const nodeIncoming = (incoming.get(node.ref) ?? []).filter((edge) =>
            nodesByRef.has(edge.source),
        );
        const nodeOutgoing = (outgoing.get(node.ref) ?? []).filter((edge) =>
            nodesByRef.has(edge.target),
        );

        if (node.kind === "action") {
            if (nodeIncoming.length > 0) {
                issues.push(
                    error("build.errors.actionIncoming", { ref: node.ref }),
                );
            }
        } else if (nodeIncoming.length !== 1) {
            issues.push(
                error("build.errors.multipleIncoming", {
                    ref: node.ref,
                    incomingCount: String(nodeIncoming.length),
                }),
            );
        }

        if (node.kind === "condition") {
            const trueEdges = nodeOutgoing.filter(
                (edge) => edge.branch === "true",
            );
            const falseEdges = nodeOutgoing.filter(
                (edge) => edge.branch === "false",
            );
            if (trueEdges.length !== 1 || falseEdges.length !== 1) {
                issues.push(
                    error("build.errors.conditionBranches", {
                        ref: node.ref,
                    }),
                );
            }
            if (
                trueEdges.length === 1 &&
                falseEdges.length === 1 &&
                trueEdges[0].target === falseEdges[0].target
            ) {
                issues.push(
                    error("build.errors.branchMerged", { ref: node.ref }),
                );
            }
        } else if (nodeOutgoing.length > 1) {
            issues.push(
                error("build.errors.tooManyOutgoing", { ref: node.ref }),
            );
        }
    }

    if (actions.length === 1) {
        const trigger = actions[0];
        const reachable = new Set<string>();
        const stack = [trigger.ref];
        while (stack.length > 0) {
            const current = stack.pop();
            if (!current || reachable.has(current)) continue;
            reachable.add(current);
            for (const edge of outgoing.get(current) ?? []) {
                if (!reachable.has(edge.target)) stack.push(edge.target);
            }
        }
        for (const node of draft.nodes) {
            if (!reachable.has(node.ref)) {
                issues.push(
                    error("build.errors.unreachable", { ref: node.ref }),
                );
            }
        }
    }

    const signatures = new Set<string>();
    for (const reaction of reactions) {
        const signature = `${reaction.service}:${reaction.name}:${JSON.stringify(reaction.params)}`;
        if (signatures.has(signature)) {
            issues.push(warning("build.warnings.duplicateReaction"));
        }
        signatures.add(signature);
    }

    return issues;
}

export function connectionError(
    draft: DraftWorkflow,
    connection: Connection,
): string | null {
    const { source, target } = connection;
    if (!source || !target) return "build.errors.connectionUnknown";
    if (source === target) return "build.errors.connectionSelf";

    const sourceNode = nodeByRef(draft, source);
    const targetNode = nodeByRef(draft, target);
    if (!sourceNode || !targetNode) return "build.errors.connectionUnknown";
    if (targetNode.kind === "action") {
        return "build.errors.connectionTargetTrigger";
    }

    let branch: Branch | undefined;
    if (sourceNode.kind === "condition") {
        if (
            connection.sourceHandle !== "true" &&
            connection.sourceHandle !== "false"
        ) {
            return "build.errors.connectionBranch";
        }
        branch = connection.sourceHandle;
        if (targetNode.kind !== "reaction") {
            return "build.errors.connectionBranchTarget";
        }
    }

    const key = edgeId({ source, target, branch });
    if (draft.edges.some((edge) => edgeId(edge) === key)) {
        return "build.errors.connectionDuplicate";
    }

    if (sourceNode.kind === "condition") {
        const sameBranch = draft.edges.filter(
            (edge) => edge.source === source && edge.branch === branch,
        );
        if (sameBranch.length > 0) {
            return "build.errors.connectionBranchUsed";
        }
        const otherBranch = branch === "true" ? "false" : "true";
        if (
            draft.edges.some(
                (edge) =>
                    edge.source === source &&
                    edge.branch === otherBranch &&
                    edge.target === target,
            )
        ) {
            return "build.errors.connectionBranchMerge";
        }
    } else if (draft.edges.some((edge) => edge.source === source)) {
        return "build.errors.connectionOutgoing";
    }

    if (draft.edges.some((edge) => edge.target === target)) {
        return "build.errors.connectionIncoming";
    }

    return null;
}
