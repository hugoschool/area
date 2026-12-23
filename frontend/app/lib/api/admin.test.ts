import { HttpResponse, http } from "msw";
import { server } from "~/test/server";
import {
    getAdminUser,
    getAdminUserRun,
    getAdminUserWorkflow,
    listAdminAuditLogs,
    listAdminServices,
    listAdminUserRuns,
    listAdminUsers,
    listAdminUserWorkflows,
    setAdminServiceDisabled,
    setAdminUserDisabled,
} from "./admin";

const base = "http://localhost:8080";

const rawUser = {
    id: 2,
    username: "alice",
    role: "user",
    disabled: false,
    created_at: "2025-01-01T00:00:00Z",
};

const rawService = {
    id: "timer",
    name: "Timer",
    description: "Scheduled triggers",
    auth: "none",
    configured: true,
    disabled: false,
};

const rawAuditLog = {
    id: 5,
    actor_user_id: 1,
    actor_username: "root",
    action: "user.disable",
    target_type: "user",
    target_id: "2",
    details: { username: "alice" },
    created_at: "2025-01-02T00:00:00Z",
};

const rawWorkflow = {
    id: 7,
    name: "Workflow",
    enabled: true,
    created_at: "2025-01-01T00:00:00Z",
    updated_at: "2025-01-02T00:00:00Z",
    nodes: [],
    edges: [],
};

const rawRun = {
    id: 12,
    workflow_id: 7,
    trigger_source: "manual",
    event_key: "",
    payload: {},
    status: "succeeded",
    error: "",
    created_at: "2025-01-03T00:00:00Z",
};

describe("admin API", () => {
    beforeEach(() => {
        localStorage.setItem("token", "admin-token");
    });

    it("lists and updates users", async () => {
        let auth: string | null = null;
        let patchBody: unknown;
        server.use(
            http.get(`${base}/admin/users`, ({ request }) => {
                auth = request.headers.get("Authorization");
                return HttpResponse.json({ users: [rawUser] });
            }),
            http.get(`${base}/admin/users/2`, () =>
                HttpResponse.json({
                    ...rawUser,
                    linked_providers: [
                        {
                            id: "github",
                            name: "GitHub",
                            provider_user_id: "gh-2",
                            linked_at: "2025-01-03T00:00:00Z",
                        },
                    ],
                }),
            ),
            http.patch(`${base}/admin/users/2`, async ({ request }) => {
                patchBody = await request.json();
                return HttpResponse.json({
                    ...rawUser,
                    disabled: true,
                    disabled_at: "2025-01-04T00:00:00Z",
                });
            }),
        );

        await expect(listAdminUsers()).resolves.toEqual([
            {
                id: 2,
                username: "alice",
                role: "user",
                disabled: false,
                createdAt: "2025-01-01T00:00:00Z",
            },
        ]);
        expect(auth).toBe("Bearer admin-token");

        const detail = await getAdminUser(2);
        expect(detail.linkedProviders).toEqual([
            {
                id: "github",
                name: "GitHub",
                providerUserId: "gh-2",
                linkedAt: "2025-01-03T00:00:00Z",
            },
        ]);

        const disabled = await setAdminUserDisabled(2, true);
        expect(patchBody).toEqual({ disabled: true });
        expect(disabled.disabled).toBe(true);
        expect(disabled.disabledAt).toBe("2025-01-04T00:00:00Z");
    });

    it("lists and updates services", async () => {
        let patchBody: unknown;
        server.use(
            http.get(`${base}/admin/services`, () =>
                HttpResponse.json({ services: [rawService] }),
            ),
            http.patch(`${base}/admin/services/timer`, async ({ request }) => {
                patchBody = await request.json();
                return HttpResponse.json({
                    ...rawService,
                    disabled: true,
                    disabled_at: "2025-01-04T00:00:00Z",
                });
            }),
        );

        await expect(listAdminServices()).resolves.toEqual([
            {
                id: "timer",
                name: "Timer",
                description: "Scheduled triggers",
                auth: "none",
                configured: true,
                disabled: false,
            },
        ]);

        const updated = await setAdminServiceDisabled("timer", true);
        expect(patchBody).toEqual({ disabled: true });
        expect(updated.disabled).toBe(true);
        expect(updated.disabledAt).toBe("2025-01-04T00:00:00Z");
    });

    it("lists audit logs with filters", async () => {
        let url = "";
        server.use(
            http.get(`${base}/admin/audit-logs`, ({ request }) => {
                url = request.url;
                return HttpResponse.json({ audit_logs: [rawAuditLog] });
            }),
        );

        const logs = await listAdminAuditLogs({
            limit: 20,
            action: "user.disable",
            targetType: "user",
            targetId: "2",
        });

        expect(url).toContain("limit=20");
        expect(url).toContain("action=user.disable");
        expect(url).toContain("target_type=user");
        expect(url).toContain("target_id=2");
        expect(logs).toEqual([
            {
                id: 5,
                actorUserId: 1,
                actorUsername: "root",
                action: "user.disable",
                targetType: "user",
                targetId: "2",
                details: { username: "alice" },
                createdAt: "2025-01-02T00:00:00Z",
            },
        ]);
    });

    it("inspects user workflows and execution records", async () => {
        server.use(
            http.get(`${base}/admin/users/2/workflows`, () =>
                HttpResponse.json({
                    workflows: [
                        {
                            id: 7,
                            name: "Workflow",
                            enabled: true,
                            created_at: "2025-01-01T00:00:00Z",
                            updated_at: "2025-01-02T00:00:00Z",
                        },
                    ],
                }),
            ),
            http.get(`${base}/admin/users/2/workflows/7`, () =>
                HttpResponse.json({ workflow: rawWorkflow }),
            ),
            http.get(`${base}/admin/users/2/workflows/7/runs`, () =>
                HttpResponse.json({ runs: [rawRun] }),
            ),
            http.get(`${base}/admin/users/2/workflows/7/runs/12`, () =>
                HttpResponse.json({
                    run: rawRun,
                    steps: [
                        {
                            id: 3,
                            run_id: 12,
                            node_ref: "trigger",
                            kind: "action",
                            service: "webhook",
                            name: "received",
                            status: "succeeded",
                            output: { ok: true },
                            error: "",
                            started_at: "2025-01-03T00:00:01Z",
                        },
                    ],
                }),
            ),
        );

        const workflows = await listAdminUserWorkflows(2);
        expect(workflows).toEqual([
            {
                id: 7,
                name: "Workflow",
                enabled: true,
                createdAt: "2025-01-01T00:00:00Z",
                updatedAt: "2025-01-02T00:00:00Z",
            },
        ]);
        await expect(getAdminUserWorkflow(2, 7)).resolves.toMatchObject({
            id: 7,
            name: "Workflow",
        });
        await expect(listAdminUserRuns(2, 7)).resolves.toMatchObject([
            { id: 12, triggerSource: "manual", status: "succeeded" },
        ]);
        const detail = await getAdminUserRun(2, 7, 12);
        expect(detail.run.id).toBe(12);
        expect(detail.steps).toMatchObject([
            {
                id: 3,
                nodeRef: "trigger",
                output: { ok: true },
            },
        ]);
    });
});
