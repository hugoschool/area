import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { MemoryRouter, Route, Routes } from "react-router";
import { server } from "~/test/server";
import WorkflowDetail from "./WorkflowDetail";

const base = "http://localhost:8080";

const workflowResponse = {
    workflow: {
        id: 7,
        name: "Deploy workflow",
        enabled: true,
        created_at: "2025-01-01T00:00:00Z",
        updated_at: "2025-01-02T00:00:00Z",
        nodes: [],
        edges: [],
    },
};

const run = {
    id: 12,
    workflow_id: 7,
    trigger_source: "webhook",
    event_key: "event-1",
    payload: {},
    status: "succeeded",
    error: "",
    started_at: "2025-01-03T00:00:00Z",
    finished_at: "2025-01-03T00:00:05Z",
    created_at: "2025-01-03T00:00:00Z",
};

function renderDetail(id = "7") {
    return render(
        <MemoryRouter initialEntries={[`/profile/workflows/${id}`]}>
            <Routes>
                <Route
                    path="/profile/workflows/:id"
                    element={<WorkflowDetail />}
                />
                <Route path="/login" element={<div>Login page</div>} />
                <Route
                    path="/profile/workflow"
                    element={<div>Workflows page</div>}
                />
                <Route path="/build" element={<div>Build page</div>} />
            </Routes>
        </MemoryRouter>,
    );
}

describe("WorkflowDetail", () => {
    it("redirects to login without a token", async () => {
        renderDetail();
        expect(await screen.findByText("Login page")).toBeInTheDocument();
    });

    it("shows an error for an invalid workflow id", async () => {
        localStorage.setItem("token", "token-1");
        renderDetail("invalid");

        expect(await screen.findByRole("alert")).toHaveTextContent(
            "Workflow not found.",
        );
    });

    it("loads workflow details, runs and run details", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/workflows/7`, () =>
                HttpResponse.json(workflowResponse),
            ),
            http.get(`${base}/workflows/7/runs`, () =>
                HttpResponse.json({ runs: [run] }),
            ),
            http.get(`${base}/workflows/7/runs/12`, () =>
                HttpResponse.json({
                    run: {
                        ...run,
                        status: "failed",
                        error: "Reaction failed",
                    },
                    steps: [
                        {
                            id: 1,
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
                        {
                            id: 2,
                            run_id: 12,
                            node_ref: "node_2",
                            kind: "reaction",
                            service: "github",
                            name: "create_issue",
                            status: "failed",
                            output: {},
                            error: "API error",
                            started_at: "2025-01-03T00:00:02Z",
                        },
                    ],
                }),
            ),
        );
        const user = userEvent.setup();
        renderDetail();

        expect(
            await screen.findByRole("heading", { name: "Deploy workflow" }),
        ).toBeInTheDocument();
        expect(screen.getByText("Enabled")).toBeInTheDocument();
        expect(screen.getByText("Created")).toBeInTheDocument();
        expect(screen.getByText("Last updated")).toBeInTheDocument();
        expect(screen.getByText("Nodes")).toBeInTheDocument();
        expect(
            screen.getByRole("link", { name: "Edit workflow" }),
        ).toHaveAttribute("href", "/build?id=7");
        expect(
            screen.getByRole("link", { name: "Back to workflows" }),
        ).toHaveAttribute("href", "/profile/workflow");

        const runButton = await screen.findByRole("button", {
            name: /#12.*webhook.*Succeeded/,
        });
        await user.click(runButton);

        expect(await screen.findByText("Reaction failed")).toBeInTheDocument();
        expect(screen.getByText("API error")).toBeInTheDocument();
        expect(
            screen.getByText("trigger · webhook/received"),
        ).toBeInTheDocument();
        expect(
            screen.getByText("node_2 · github/create_issue"),
        ).toBeInTheDocument();
        expect(screen.getByText(/"ok": true/)).toBeInTheDocument();
        expect(screen.getByRole("button", { name: "Refresh" })).toBeEnabled();
    });

    it("shows a not found error on 404", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/workflows/7`, () =>
                HttpResponse.json({}, { status: 404 }),
            ),
            http.get(`${base}/workflows/7/runs`, () =>
                HttpResponse.json({ runs: [] }),
            ),
        );

        renderDetail();

        expect(await screen.findByRole("alert")).toHaveTextContent(
            "Workflow not found.",
        );
        expect(
            screen.getByRole("link", { name: "Back to workflows" }),
        ).toHaveAttribute("href", "/profile/workflow");
    });

    it("shows a load error on other failures", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/workflows/7`, () =>
                HttpResponse.json({}, { status: 500 }),
            ),
            http.get(`${base}/workflows/7/runs`, () =>
                HttpResponse.json({ runs: [] }),
            ),
        );

        renderDetail();

        expect(await screen.findByRole("alert")).toHaveTextContent(
            "Could not load this workflow, try again.",
        );
    });

    it("signs out on a 401 while loading", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/workflows/7`, () =>
                HttpResponse.json({}, { status: 401 }),
            ),
            http.get(`${base}/workflows/7/runs`, () =>
                HttpResponse.json({ runs: [] }),
            ),
        );

        renderDetail();

        expect(await screen.findByText("Login page")).toBeInTheDocument();
        expect(localStorage.getItem("token")).toBeNull();
    });

    it("toggles the enabled state", async () => {
        localStorage.setItem("token", "token-1");
        let patchBody: unknown;
        let runsCalls = 0;
        server.use(
            http.get(`${base}/workflows/7`, () =>
                HttpResponse.json(workflowResponse),
            ),
            http.patch(`${base}/workflows/7`, async ({ request }) => {
                patchBody = await request.json();
                return HttpResponse.json({
                    workflow: { ...workflowResponse.workflow, enabled: false },
                });
            }),
            http.get(`${base}/workflows/7/runs`, () => {
                runsCalls += 1;
                return HttpResponse.json({ runs: [] });
            }),
        );
        const user = userEvent.setup();
        renderDetail();

        await user.click(
            await screen.findByRole("button", { name: "Deactivate" }),
        );

        expect(patchBody).toEqual({ enabled: false });
        expect(
            await screen.findByRole("button", { name: "Activate" }),
        ).toBeInTheDocument();
        expect(screen.getByText("Disabled")).toBeInTheDocument();

        await user.click(screen.getByRole("button", { name: "Refresh" }));
        await waitFor(() => expect(runsCalls).toBeGreaterThanOrEqual(2));
    });

    it("shows a toggle error when saving fails", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/workflows/7`, () =>
                HttpResponse.json(workflowResponse),
            ),
            http.patch(`${base}/workflows/7`, () =>
                HttpResponse.json({}, { status: 500 }),
            ),
            http.get(`${base}/workflows/7/runs`, () =>
                HttpResponse.json({ runs: [] }),
            ),
        );
        const user = userEvent.setup();
        renderDetail();

        await user.click(
            await screen.findByRole("button", { name: "Deactivate" }),
        );

        expect(await screen.findByRole("alert")).toHaveTextContent(
            "Could not update this workflow, try again.",
        );
        expect(
            screen.getByRole("button", { name: "Deactivate" }),
        ).toBeEnabled();
    });

    it("signs out on a 401 while toggling", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/workflows/7`, () =>
                HttpResponse.json(workflowResponse),
            ),
            http.patch(`${base}/workflows/7`, () =>
                HttpResponse.json({}, { status: 401 }),
            ),
            http.get(`${base}/workflows/7/runs`, () =>
                HttpResponse.json({ runs: [] }),
            ),
        );
        const user = userEvent.setup();
        renderDetail();

        await user.click(
            await screen.findByRole("button", { name: "Deactivate" }),
        );

        expect(await screen.findByText("Login page")).toBeInTheDocument();
        expect(localStorage.getItem("token")).toBeNull();
    });

    it("shows log errors", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/workflows/7`, () =>
                HttpResponse.json(workflowResponse),
            ),
            http.get(`${base}/workflows/7/runs`, () =>
                HttpResponse.json({}, { status: 500 }),
            ),
        );

        renderDetail();

        expect(
            await screen.findByRole("heading", { name: "Deploy workflow" }),
        ).toBeInTheDocument();
        expect(await screen.findByRole("alert")).toHaveTextContent(
            "Could not load the logs, try again.",
        );
    });

    it("shows an empty log state and detail errors", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/workflows/7`, () =>
                HttpResponse.json(workflowResponse),
            ),
            http.get(`${base}/workflows/7/runs`, () =>
                HttpResponse.json({ runs: [run] }),
            ),
            http.get(`${base}/workflows/7/runs/12`, () =>
                HttpResponse.json({}, { status: 500 }),
            ),
        );
        const user = userEvent.setup();
        renderDetail();

        const runButton = await screen.findByRole("button", {
            name: /#12/,
        });
        await user.click(runButton);

        expect(await screen.findByRole("alert")).toHaveTextContent(
            "Could not load the logs, try again.",
        );
    });

    it("shows an empty logs state", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/workflows/7`, () =>
                HttpResponse.json({
                    workflow: { ...workflowResponse.workflow, name: "  " },
                }),
            ),
            http.get(`${base}/workflows/7/runs`, () =>
                HttpResponse.json({ runs: [] }),
            ),
        );

        renderDetail();

        expect(
            await screen.findByRole("heading", { name: "Untitled workflow" }),
        ).toBeInTheDocument();
        expect(screen.getByText("No runs recorded yet.")).toBeInTheDocument();
    });
});
