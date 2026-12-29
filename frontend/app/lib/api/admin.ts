import type {
    RunDetail,
    WorkflowRun,
    WorkflowSummary,
    WorkflowView,
} from "~/lib/workflow";
import { request } from "./request";
import {
    type RawWorkflowRun,
    type RawWorkflowRunStep,
    type RawWorkflowSummary,
    type RawWorkflowView,
    runFromApi,
    stepFromApi,
    summaryFromApi,
    workflowFromApi,
} from "./workflows";

export interface AdminUser {
    id: number;
    username: string;
    role: "user" | "admin";
    disabled: boolean;
    disabledAt?: string;
    createdAt: string;
}

export interface AdminLinkedProvider {
    id: string;
    name: string;
    providerUserId: string;
    username?: string;
    email?: string;
    linkedAt: string;
}

export interface AdminUserDetail extends AdminUser {
    linkedProviders: AdminLinkedProvider[];
}

export interface AdminService {
    id: string;
    name: string;
    description: string;
    auth: string;
    configured: boolean;
    disabled: boolean;
    disabledAt?: string;
}

export interface AdminAuditLog {
    id: number;
    actorUserId: number;
    actorUsername: string;
    action: string;
    targetType: string;
    targetId: string;
    details: Record<string, unknown>;
    createdAt: string;
}

export interface AdminAuditLogFilters {
    limit?: number;
    action?: string;
    targetType?: string;
    targetId?: string;
}

interface RawAdminUser {
    id: number;
    username: string;
    role: "user" | "admin";
    disabled: boolean;
    disabled_at?: string;
    created_at: string;
}

interface RawAdminLinkedProvider {
    id: string;
    name: string;
    provider_user_id: string;
    username?: string;
    email?: string;
    linked_at: string;
}

interface RawAdminUserDetail extends RawAdminUser {
    linked_providers?: RawAdminLinkedProvider[] | null;
}

interface RawAdminService {
    id: string;
    name: string;
    description: string;
    auth: string;
    configured: boolean;
    disabled: boolean;
    disabled_at?: string;
}

interface RawAdminAuditLog {
    id: number;
    actor_user_id: number;
    actor_username: string;
    action: string;
    target_type: string;
    target_id: string;
    details?: Record<string, unknown> | null;
    created_at: string;
}

function adminUserFromApi(raw: RawAdminUser): AdminUser {
    return {
        id: raw.id,
        username: raw.username,
        role: raw.role === "admin" ? "admin" : "user",
        disabled: raw.disabled,
        ...(raw.disabled_at ? { disabledAt: raw.disabled_at } : {}),
        createdAt: raw.created_at,
    };
}

function linkedProviderFromApi(
    raw: RawAdminLinkedProvider,
): AdminLinkedProvider {
    return {
        id: raw.id,
        name: raw.name,
        providerUserId: raw.provider_user_id,
        ...(raw.username ? { username: raw.username } : {}),
        ...(raw.email ? { email: raw.email } : {}),
        linkedAt: raw.linked_at,
    };
}

function adminUserDetailFromApi(raw: RawAdminUserDetail): AdminUserDetail {
    return {
        ...adminUserFromApi(raw),
        linkedProviders: (raw.linked_providers ?? []).map(
            linkedProviderFromApi,
        ),
    };
}

function adminServiceFromApi(raw: RawAdminService): AdminService {
    return {
        id: raw.id,
        name: raw.name,
        description: raw.description,
        auth: raw.auth,
        configured: raw.configured,
        disabled: raw.disabled,
        ...(raw.disabled_at ? { disabledAt: raw.disabled_at } : {}),
    };
}

function adminAuditLogFromApi(raw: RawAdminAuditLog): AdminAuditLog {
    return {
        id: raw.id,
        actorUserId: raw.actor_user_id,
        actorUsername: raw.actor_username,
        action: raw.action,
        targetType: raw.target_type,
        targetId: raw.target_id,
        details: raw.details ?? {},
        createdAt: raw.created_at,
    };
}

export async function listAdminUsers(): Promise<AdminUser[]> {
    const data = await request<{ users: RawAdminUser[] }>("/admin/users");
    return (data.users ?? []).map(adminUserFromApi);
}

export async function getAdminUser(id: number): Promise<AdminUserDetail> {
    const data = await request<RawAdminUserDetail>(`/admin/users/${id}`);
    return adminUserDetailFromApi(data);
}

export async function setAdminUserDisabled(
    id: number,
    disabled: boolean,
): Promise<AdminUser> {
    const data = await request<RawAdminUser>(`/admin/users/${id}`, {
        method: "PATCH",
        body: JSON.stringify({ disabled }),
    });
    return adminUserFromApi(data);
}

export async function listAdminServices(): Promise<AdminService[]> {
    const data = await request<{ services: RawAdminService[] }>(
        "/admin/services",
    );
    return (data.services ?? []).map(adminServiceFromApi);
}

export async function getAdminService(id: string): Promise<AdminService> {
    const data = await request<RawAdminService>(
        `/admin/services/${encodeURIComponent(id)}`,
    );
    return adminServiceFromApi(data);
}

export async function setAdminServiceDisabled(
    id: string,
    disabled: boolean,
): Promise<AdminService> {
    const data = await request<RawAdminService>(
        `/admin/services/${encodeURIComponent(id)}`,
        {
            method: "PATCH",
            body: JSON.stringify({ disabled }),
        },
    );
    return adminServiceFromApi(data);
}

export async function listAdminAuditLogs(
    filters: AdminAuditLogFilters = {},
): Promise<AdminAuditLog[]> {
    const params = new URLSearchParams();
    if (filters.limit !== undefined) {
        params.set("limit", String(filters.limit));
    }
    if (filters.action) {
        params.set("action", filters.action);
    }
    if (filters.targetType) {
        params.set("target_type", filters.targetType);
    }
    if (filters.targetId) {
        params.set("target_id", filters.targetId);
    }
    const query = params.toString();
    const data = await request<{ audit_logs: RawAdminAuditLog[] }>(
        `/admin/audit-logs${query ? `?${query}` : ""}`,
    );
    return (data.audit_logs ?? []).map(adminAuditLogFromApi);
}

export async function listAdminUserWorkflows(
    userId: number,
): Promise<WorkflowSummary[]> {
    const data = await request<{ workflows: RawWorkflowSummary[] }>(
        `/admin/users/${userId}/workflows`,
    );
    return (data.workflows ?? []).map(summaryFromApi);
}

export async function getAdminUserWorkflow(
    userId: number,
    workflowId: number,
): Promise<WorkflowView> {
    const data = await request<{ workflow: RawWorkflowView }>(
        `/admin/users/${userId}/workflows/${workflowId}`,
    );
    return workflowFromApi(data.workflow);
}

export async function listAdminUserRuns(
    userId: number,
    workflowId: number,
    limit = 50,
): Promise<WorkflowRun[]> {
    const data = await request<{ runs: RawWorkflowRun[] }>(
        `/admin/users/${userId}/workflows/${workflowId}/runs?limit=${limit}`,
    );
    return (data.runs ?? []).map(runFromApi);
}

export async function getAdminUserRun(
    userId: number,
    workflowId: number,
    runId: number,
): Promise<RunDetail> {
    const data = await request<{
        run: RawWorkflowRun;
        steps: RawWorkflowRunStep[];
    }>(`/admin/users/${userId}/workflows/${workflowId}/runs/${runId}`);
    return {
        run: runFromApi(data.run),
        steps: (data.steps ?? []).map(stepFromApi),
    };
}
