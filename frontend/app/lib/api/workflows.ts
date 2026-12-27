import type {
    JsonValue,
    NodeKind,
    WorkflowEdge,
    WorkflowInput,
    WorkflowNode,
    WorkflowRun,
    WorkflowRunStep,
    WorkflowSummary,
    WorkflowView,
} from "~/lib/workflow";
import { request } from "./request";

export interface RawNode {
    id: number;
    ref: string;
    kind: NodeKind;
    service: string;
    name: string;
    params?: Record<string, JsonValue> | null;
    position: { x: number; y: number };
    account_id?: number | null;
}

export interface RawEdge {
    id: number;
    source: string;
    target: string;
    branch?: string;
}

export interface RawWorkflowView {
    id: number;
    name: string;
    enabled: boolean;
    created_at: string;
    updated_at: string;
    webhook_url?: string;
    nodes: RawNode[];
    edges: RawEdge[];
}

export interface RawWorkflowSummary {
    id: number;
    name: string;
    enabled: boolean;
    created_at: string;
    updated_at: string;
}

export interface RawWorkflowRun {
    id: number;
    workflow_id: number;
    trigger_source: string;
    event_key?: string;
    payload?: Record<string, JsonValue> | null;
    status: WorkflowRun["status"];
    error?: string;
    started_at?: string;
    finished_at?: string;
    created_at: string;
}

export interface RawWorkflowRunStep {
    id: number;
    run_id: number;
    node_ref: string;
    kind: NodeKind;
    service: string;
    name: string;
    status: WorkflowRunStep["status"];
    output?: JsonValue;
    error?: string;
    started_at: string;
    finished_at?: string;
}

export interface RawWorkflowInput {
    name: string;
    enabled: boolean;
    nodes: Array<{
        ref: string;
        kind: NodeKind;
        service: string;
        name: string;
        params: Record<string, JsonValue>;
        position: { x: number; y: number };
        account_id?: number;
    }>;
    edges: Array<{
        source: string;
        target: string;
        branch?: string;
    }>;
}

function nodeFromApi(node: RawNode): WorkflowNode {
    return {
        ref: node.ref,
        kind: node.kind,
        service: node.service,
        name: node.name,
        params: node.params ?? {},
        position: node.position,
        ...(node.account_id !== undefined && node.account_id !== null
            ? { accountId: node.account_id }
            : {}),
    };
}

function edgeFromApi(edge: RawEdge): WorkflowEdge {
    return {
        source: edge.source,
        target: edge.target,
        ...(edge.branch === "true" || edge.branch === "false"
            ? { branch: edge.branch }
            : {}),
    };
}

export function workflowFromApi(raw: RawWorkflowView): WorkflowView {
    return {
        id: raw.id,
        name: raw.name,
        enabled: raw.enabled,
        createdAt: raw.created_at,
        updatedAt: raw.updated_at,
        ...(raw.webhook_url ? { webhookUrl: raw.webhook_url } : {}),
        nodes: raw.nodes.map((node) => ({
            ...nodeFromApi(node),
            id: node.id,
        })),
        edges: raw.edges.map((edge) => ({
            ...edgeFromApi(edge),
            id: edge.id,
        })),
    };
}

export function summaryFromApi(raw: RawWorkflowSummary): WorkflowSummary {
    return {
        id: raw.id,
        name: raw.name,
        enabled: raw.enabled,
        createdAt: raw.created_at,
        updatedAt: raw.updated_at,
    };
}

function workflowToApi(input: WorkflowInput): RawWorkflowInput {
    return {
        name: input.name,
        enabled: input.enabled,
        nodes: input.nodes.map((node) => ({
            ref: node.ref,
            kind: node.kind,
            service: node.service,
            name: node.name,
            params: node.params,
            position: node.position,
            ...(node.accountId !== undefined
                ? { account_id: node.accountId }
                : {}),
        })),
        edges: input.edges.map((edge) => ({
            source: edge.source,
            target: edge.target,
            ...(edge.branch ? { branch: edge.branch } : {}),
        })),
    };
}

export function runFromApi(raw: RawWorkflowRun): WorkflowRun {
    return {
        id: raw.id,
        workflowId: raw.workflow_id,
        triggerSource: raw.trigger_source,
        eventKey: raw.event_key ?? "",
        payload: raw.payload ?? {},
        status: raw.status,
        error: raw.error ?? "",
        ...(raw.started_at ? { startedAt: raw.started_at } : {}),
        ...(raw.finished_at ? { finishedAt: raw.finished_at } : {}),
        createdAt: raw.created_at,
    };
}

export function stepFromApi(raw: RawWorkflowRunStep): WorkflowRunStep {
    return {
        id: raw.id,
        runId: raw.run_id,
        nodeRef: raw.node_ref,
        kind: raw.kind,
        service: raw.service,
        name: raw.name,
        status: raw.status,
        output: raw.output ?? {},
        error: raw.error ?? "",
        startedAt: raw.started_at,
        ...(raw.finished_at ? { finishedAt: raw.finished_at } : {}),
    };
}

export async function listWorkflows(): Promise<WorkflowSummary[]> {
    const data = await request<{ workflows: RawWorkflowSummary[] }>(
        "/workflows",
    );
    return (data.workflows ?? []).map(summaryFromApi);
}

export async function getWorkflow(id: number): Promise<WorkflowView> {
    const data = await request<{ workflow: RawWorkflowView }>(
        `/workflows/${id}`,
    );
    return workflowFromApi(data.workflow);
}

export async function createWorkflow(
    input: WorkflowInput,
): Promise<WorkflowView> {
    const data = await request<{ workflow: RawWorkflowView }>("/workflows", {
        method: "POST",
        body: JSON.stringify(workflowToApi(input)),
    });
    return workflowFromApi(data.workflow);
}

export async function updateWorkflow(
    id: number,
    input: WorkflowInput,
): Promise<WorkflowView> {
    const data = await request<{ workflow: RawWorkflowView }>(
        `/workflows/${id}`,
        {
            method: "PUT",
            body: JSON.stringify(workflowToApi(input)),
        },
    );
    return workflowFromApi(data.workflow);
}

export async function patchWorkflow(
    id: number,
    patch: { name?: string; enabled?: boolean },
): Promise<WorkflowView> {
    const data = await request<{ workflow: RawWorkflowView }>(
        `/workflows/${id}`,
        {
            method: "PATCH",
            body: JSON.stringify(patch),
        },
    );
    return workflowFromApi(data.workflow);
}

export async function deleteWorkflow(id: number): Promise<void> {
    await request<void>(`/workflows/${id}`, { method: "DELETE" });
}

export async function runWorkflow(
    id: number,
    payload: Record<string, JsonValue> = {},
): Promise<WorkflowRun> {
    const data = await request<{ run: RawWorkflowRun }>(
        `/workflows/${id}/runs`,
        {
            method: "POST",
            body: JSON.stringify(payload),
        },
    );
    return runFromApi(data.run);
}

export async function listRuns(id: number, limit = 50): Promise<WorkflowRun[]> {
    const data = await request<{ runs: RawWorkflowRun[] }>(
        `/workflows/${id}/runs?limit=${limit}`,
    );
    return (data.runs ?? []).map(runFromApi);
}

export async function getRun(
    id: number,
    runId: number,
): Promise<{ run: WorkflowRun; steps: WorkflowRunStep[] }> {
    const data = await request<{
        run: RawWorkflowRun;
        steps: RawWorkflowRunStep[];
    }>(`/workflows/${id}/runs/${runId}`);
    return {
        run: runFromApi(data.run),
        steps: (data.steps ?? []).map(stepFromApi),
    };
}
