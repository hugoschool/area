import { HttpResponse, http } from "msw";
import type { WorkflowInput } from "~/lib/workflow";
import { server } from "~/test/server";
import {
    createWorkflow,
    deleteWorkflow,
    getRun,
    getWorkflow,
    listRuns,
    listWorkflows,
    patchWorkflow,
    runWorkflow,
    updateWorkflow,
} from "./workflows";

const base = "http://localhost:8080";

const rawWorkflow = {
    id: 7,
    name: "My workflow",
    enabled: true,
    created_at: "2025-01-01T00:00:00Z",
    updated_at: "2025-01-02T00:00:00Z",
    webhook_url: "https://hooks.example.test/7",
    nodes: [
        {
            id: 11,
            ref: "trigger",
            kind: "action",
            service: "webhook",
            name: "received",
            params: null,
            position: { x: 80, y: 80 },
            account_id: 42,
        },
        {
            id: 12,
            ref: "node_2",
            kind: "reaction",
            service: "github",
            name: "create_issue",
            position: { x: 400, y: 80 },
        },
    ],
    edges: [
        { id: 21, source: "trigger", target: "node_2", branch: "true" },
        { id: 22, source: "node_2", target: "trigger", branch: "other" },
    ],
};

const rawInput: WorkflowInput = {
    name: "My workflow",
    enabled: true,
    nodes: [
        {
            ref: "trigger",
            kind: "action",
            service: "webhook",
            name: "received",
            params: { secret: "x" },
            position: { x: 80, y: 80 },
            accountId: 42,
        },
        {
            ref: "node_2",
            kind: "reaction",
            service: "github",
            name: "create_issue",
            params: { repo: "a/b", title: "T" },
            position: { x: 400, y: 80 },
        },
    ],
    edges: [
        { source: "trigger", target: "node_2" },
        { source: "node_2", target: "trigger", branch: "false" },
    ],
};

describe("workflows API", () => {
    beforeEach(() => {
        localStorage.setItem("token", "token-5");
    });

    it("lists and maps workflow summaries", async () => {
        let auth: string | null = null;
        server.use(
            http.get(`${base}/workflows`, ({ request }) => {
                auth = request.headers.get("Authorization");
                return HttpResponse.json({
                    workflows: [
                        {
                            id: 1,
                            name: "First",
                            enabled: true,
                            created_at: "2025-01-01T00:00:00Z",
                            updated_at: "2025-01-03T00:00:00Z",
                        },
                    ],
                });
            }),
        );

        await expect(listWorkflows()).resolves.toEqual([
            {
                id: 1,
                name: "First",
                enabled: true,
                createdAt: "2025-01-01T00:00:00Z",
                updatedAt: "2025-01-03T00:00:00Z",
            },
        ]);
        expect(auth).toBe("Bearer token-5");

        server.use(http.get(`${base}/workflows`, () => HttpResponse.json({})));
        await expect(listWorkflows()).resolves.toEqual([]);
    });

    it("fetches and maps a workflow", async () => {
        server.use(
            http.get(`${base}/workflows/7`, () =>
                HttpResponse.json({ workflow: rawWorkflow }),
            ),
        );

        await expect(getWorkflow(7)).resolves.toEqual({
            id: 7,
            name: "My workflow",
            enabled: true,
            createdAt: "2025-01-01T00:00:00Z",
            updatedAt: "2025-01-02T00:00:00Z",
            webhookUrl: "https://hooks.example.test/7",
            nodes: [
                {
                    id: 11,
                    ref: "trigger",
                    kind: "action",
                    service: "webhook",
                    name: "received",
                    params: {},
                    position: { x: 80, y: 80 },
                    accountId: 42,
                },
                {
                    id: 12,
                    ref: "node_2",
                    kind: "reaction",
                    service: "github",
                    name: "create_issue",
                    params: {},
                    position: { x: 400, y: 80 },
                },
            ],
            edges: [
                { id: 21, source: "trigger", target: "node_2", branch: "true" },
                { id: 22, source: "node_2", target: "trigger" },
            ],
        });
    });

    it("creates a workflow with snake_case payload", async () => {
        let payload: unknown;
        server.use(
            http.post(`${base}/workflows`, async ({ request }) => {
                payload = await request.json();
                return HttpResponse.json(
                    { workflow: rawWorkflow },
                    { status: 201 },
                );
            }),
        );

        const created = await createWorkflow(rawInput);
        expect(payload).toEqual({
            name: "My workflow",
            enabled: true,
            nodes: [
                {
                    ref: "trigger",
                    kind: "action",
                    service: "webhook",
                    name: "received",
                    params: { secret: "x" },
                    position: { x: 80, y: 80 },
                    account_id: 42,
                },
                {
                    ref: "node_2",
                    kind: "reaction",
                    service: "github",
                    name: "create_issue",
                    params: { repo: "a/b", title: "T" },
                    position: { x: 400, y: 80 },
                },
            ],
            edges: [
                { source: "trigger", target: "node_2" },
                { source: "node_2", target: "trigger", branch: "false" },
            ],
        });
        expect(created.id).toBe(7);
    });

    it("updates, patches and deletes workflows", async () => {
        let updatedPayload: unknown;
        let patchPayload: unknown;
        server.use(
            http.put(`${base}/workflows/7`, async ({ request }) => {
                updatedPayload = await request.json();
                return HttpResponse.json({ workflow: rawWorkflow });
            }),
            http.patch(`${base}/workflows/7`, async ({ request }) => {
                patchPayload = await request.json();
                return HttpResponse.json({
                    workflow: {
                        ...rawWorkflow,
                        enabled: false,
                        name: "Renamed",
                    },
                });
            }),
            http.delete(
                `${base}/workflows/7`,
                () => new HttpResponse(null, { status: 204 }),
            ),
        );

        const updated = await updateWorkflow(7, rawInput);
        expect(updated.id).toBe(7);
        expect(updatedPayload).toMatchObject({
            name: "My workflow",
            nodes: [{ ref: "trigger", account_id: 42 }, { ref: "node_2" }],
        });

        const patched = await patchWorkflow(7, {
            enabled: false,
            name: "Renamed",
        });
        expect(patched).toMatchObject({
            id: 7,
            enabled: false,
            name: "Renamed",
        });
        expect(patchPayload).toEqual({ enabled: false, name: "Renamed" });

        await expect(deleteWorkflow(7)).resolves.toBeUndefined();
    });

    it("maps runs and steps", async () => {
        const rawRun = {
            id: 31,
            workflow_id: 7,
            trigger_source: "manual",
            event_key: "key-1",
            payload: { value: 1 },
            status: "failed",
            error: "boom",
            started_at: "2025-01-03T00:00:00Z",
            finished_at: "2025-01-03T00:01:00Z",
            created_at: "2025-01-03T00:00:00Z",
        };
        const rawStep = {
            id: 41,
            run_id: 31,
            node_ref: "trigger",
            kind: "action",
            service: "webhook",
            name: "received",
            status: "succeeded",
            output: { ok: true },
            error: "",
            started_at: "2025-01-03T00:00:01Z",
            finished_at: "2025-01-03T00:00:02Z",
        };

        let runBody: unknown;
        server.use(
            http.post(`${base}/workflows/7/runs`, async ({ request }) => {
                runBody = await request.json();
                return HttpResponse.json({ run: rawRun }, { status: 201 });
            }),
            http.get(`${base}/workflows/7/runs`, ({ request }) => {
                expect(request.url).toContain("limit=10");
                return HttpResponse.json({
                    runs: [
                        rawRun,
                        {
                            id: 32,
                            workflow_id: 7,
                            trigger_source: "webhook",
                            status: "pending",
                            created_at: "2025-01-04T00:00:00Z",
                        },
                    ],
                });
            }),
            http.get(`${base}/workflows/7/runs/31`, () =>
                HttpResponse.json({
                    run: rawRun,
                    steps: [
                        rawStep,
                        {
                            id: 42,
                            run_id: 31,
                            node_ref: "node_2",
                            kind: "reaction",
                            service: "github",
                            name: "create_issue",
                            status: "failed",
                            error: "failed",
                            started_at: "2025-01-03T00:00:03Z",
                        },
                    ],
                }),
            ),
        );

        await expect(runWorkflow(7, { text: "hello" })).resolves.toEqual({
            id: 31,
            workflowId: 7,
            triggerSource: "manual",
            eventKey: "key-1",
            payload: { value: 1 },
            status: "failed",
            error: "boom",
            startedAt: "2025-01-03T00:00:00Z",
            finishedAt: "2025-01-03T00:01:00Z",
            createdAt: "2025-01-03T00:00:00Z",
        });
        expect(runBody).toEqual({ text: "hello" });

        await expect(listRuns(7, 10)).resolves.toEqual([
            expect.objectContaining({ id: 31, eventKey: "key-1" }),
            expect.objectContaining({
                id: 32,
                eventKey: "",
                payload: {},
                error: "",
            }),
        ]);
        const secondRun = (await listRuns(7, 10))[1];
        expect(secondRun).not.toHaveProperty("startedAt");
        expect(secondRun).not.toHaveProperty("finishedAt");

        const detail = await getRun(7, 31);
        expect(detail.run).toMatchObject({ id: 31, status: "failed" });
        expect(detail.steps).toEqual([
            {
                id: 41,
                runId: 31,
                nodeRef: "trigger",
                kind: "action",
                service: "webhook",
                name: "received",
                status: "succeeded",
                output: { ok: true },
                error: "",
                startedAt: "2025-01-03T00:00:01Z",
                finishedAt: "2025-01-03T00:00:02Z",
            },
            {
                id: 42,
                runId: 31,
                nodeRef: "node_2",
                kind: "reaction",
                service: "github",
                name: "create_issue",
                status: "failed",
                output: {},
                error: "failed",
                startedAt: "2025-01-03T00:00:03Z",
            },
        ]);

        server.use(
            http.post(`${base}/workflows/8/runs`, () =>
                HttpResponse.json({ run: rawRun }),
            ),
        );
        let defaultRunBody: unknown;
        server.use(
            http.post(`${base}/workflows/8/runs`, async ({ request }) => {
                defaultRunBody = await request.json();
                return HttpResponse.json({ run: rawRun });
            }),
        );
        await runWorkflow(8);
        expect(defaultRunBody).toEqual({});
    });

    it("returns empty lists when collections are missing", async () => {
        server.use(
            http.get(`${base}/workflows/7/runs`, () => HttpResponse.json({})),
            http.get(`${base}/workflows/7/runs/31`, () =>
                HttpResponse.json({
                    run: {
                        id: 31,
                        workflow_id: 7,
                        trigger_source: "manual",
                        status: "succeeded",
                        created_at: "2025-01-03T00:00:00Z",
                    },
                }),
            ),
        );

        await expect(listRuns(7)).resolves.toEqual([]);
        await expect(getRun(7, 31)).resolves.toMatchObject({
            run: { id: 31 },
            steps: [],
        });
    });
});
