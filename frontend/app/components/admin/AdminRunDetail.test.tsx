import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { MemoryRouter, Route, Routes } from "react-router";
import { server } from "~/test/server";
import AdminRunDetail from "./AdminRunDetail";

const base = "http://localhost:8080";

const rawWorkflow = {
    id: 7,
    name: "Deploy",
    enabled: true,
    created_at: "2025-01-01T00:00:00Z",
    updated_at: "2025-01-02T00:00:00Z",
    nodes: [],
    edges: [],
};

const rawRun = {
    id: 12,
    workflow_id: 7,
    trigger_source: "webhook",
    event_key: "e1",
    payload: {},
    status: "failed",
    error: "Reaction failed",
    created_at: "2025-01-03T00:00:00Z",
};

function renderRun(runId = "12") {
    return render(
        <MemoryRouter
            initialEntries={[`/admin/users/2/workflows/7/runs/${runId}`]}
        >
            <Routes>
                <Route
                    path="/admin/users/:id/workflows/:workflowId/runs/:runId"
                    element={<AdminRunDetail />}
                />
                <Route path="/login" element={<div>Login page</div>} />
                <Route path="/admin" element={<div>Admin page</div>} />
                <Route
                    path="/admin/users/:id/workflows/:workflowId"
                    element={<div>Workflow page</div>}
                />
            </Routes>
        </MemoryRouter>,
    );
}

describe("AdminRunDetail", () => {
    beforeEach(() => {
        localStorage.setItem("token", "admin-token");
    });

    it("shows an execution record with its steps", async () => {
        server.use(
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
                            id: 1,
                            run_id: 12,
                            node_ref: "node_2",
                            kind: "reaction",
                            service: "github",
                            name: "create_issue",
                            status: "failed",
                            output: {},
                            error: "API error",
                            started_at: "2025-01-03T00:00:01Z",
                        },
                    ],
                }),
            ),
        );
        renderRun();

        expect(
            await screen.findByRole("heading", {
                name: "Execution record #12",
            }),
        ).toBeInTheDocument();
        expect(screen.getByText("Reaction failed")).toBeInTheDocument();
        expect(screen.getByText("API error")).toBeInTheDocument();
        expect(
            screen.getByText("node_2 · github/create_issue"),
        ).toBeInTheDocument();
        expect(
            screen.getByRole("link", { name: "Back to execution records" }),
        ).toHaveAttribute("href", "/admin/users/2/workflows/7");
    });

    it("shows execution record not found", async () => {
        server.use(
            http.get(`${base}/admin/users/2/workflows/7`, () =>
                HttpResponse.json({ workflow: rawWorkflow }),
            ),
            http.get(`${base}/admin/users/2/workflows/7/runs`, () =>
                HttpResponse.json({ runs: [] }),
            ),
            http.get(`${base}/admin/users/2/workflows/7/runs/12`, () =>
                HttpResponse.json({}, { status: 404 }),
            ),
        );
        renderRun();
        expect(await screen.findByRole("alert")).toHaveTextContent(
            "Execution record not found.",
        );
    });

    it("signs out on 401", async () => {
        server.use(
            http.get(`${base}/admin/users/2/workflows/7`, () =>
                HttpResponse.json({ workflow: rawWorkflow }),
            ),
            http.get(`${base}/admin/users/2/workflows/7/runs`, () =>
                HttpResponse.json({ runs: [] }),
            ),
            http.get(`${base}/admin/users/2/workflows/7/runs/12`, () =>
                HttpResponse.json({}, { status: 401 }),
            ),
        );
        renderRun();
        expect(await screen.findByText("Login page")).toBeInTheDocument();
        expect(localStorage.getItem("token")).toBeNull();
    });

    it("shows a logs error when refreshing execution records fails", async () => {
        let runsCalls = 0;
        server.use(
            http.get(`${base}/admin/users/2/workflows/7`, () =>
                HttpResponse.json({ workflow: rawWorkflow }),
            ),
            http.get(`${base}/admin/users/2/workflows/7/runs`, () => {
                runsCalls += 1;
                return runsCalls === 1
                    ? HttpResponse.json({ runs: [rawRun] })
                    : HttpResponse.json({}, { status: 500 });
            }),
            http.get(`${base}/admin/users/2/workflows/7/runs/12`, () =>
                HttpResponse.json({ run: rawRun, steps: [] }),
            ),
        );
        const user = userEvent.setup();
        renderRun();

        await screen.findByRole("heading", { name: "Execution record #12" });
        await user.click(screen.getByRole("button", { name: "Refresh" }));

        expect(await screen.findByRole("alert")).toHaveTextContent(
            "Could not load the logs, try again.",
        );
    });

    it("shows a loading state instead of the previous record when switching runs", async () => {
        let releaseRun13: (() => void) | undefined;
        const run13Pending = new Promise<void>((resolve) => {
            releaseRun13 = resolve;
        });
        const secondRun = {
            ...rawRun,
            id: 13,
            status: "succeeded",
            error: "",
        };
        server.use(
            http.get(`${base}/admin/users/2/workflows/7`, () =>
                HttpResponse.json({ workflow: rawWorkflow }),
            ),
            http.get(`${base}/admin/users/2/workflows/7/runs`, () =>
                HttpResponse.json({ runs: [rawRun, secondRun] }),
            ),
            http.get(`${base}/admin/users/2/workflows/7/runs/12`, () =>
                HttpResponse.json({
                    run: rawRun,
                    steps: [
                        {
                            id: 1,
                            run_id: 12,
                            node_ref: "node_2",
                            kind: "reaction",
                            service: "github",
                            name: "create_issue",
                            status: "failed",
                            output: {},
                            error: "Old API error",
                            started_at: "2025-01-03T00:00:01Z",
                        },
                    ],
                }),
            ),
            http.get(`${base}/admin/users/2/workflows/7/runs/13`, async () => {
                await run13Pending;
                return HttpResponse.json({
                    run: secondRun,
                    steps: [
                        {
                            id: 2,
                            run_id: 13,
                            node_ref: "node_2",
                            kind: "reaction",
                            service: "github",
                            name: "create_issue",
                            status: "succeeded",
                            output: { ok: true },
                            error: "",
                            started_at: "2025-01-04T00:00:01Z",
                        },
                    ],
                });
            }),
        );
        const user = userEvent.setup();
        renderRun();

        expect(
            await screen.findByRole("heading", {
                name: "Execution record #12",
            }),
        ).toBeInTheDocument();
        expect(await screen.findByText("Old API error")).toBeInTheDocument();

        await user.click(screen.getByRole("link", { name: /#13/ }));

        expect(
            await screen.findByText("Loading administration area…"),
        ).toBeInTheDocument();
        expect(screen.queryByText("Old API error")).not.toBeInTheDocument();
        expect(screen.queryByText("Reaction failed")).not.toBeInTheDocument();

        releaseRun13?.();
        expect(
            await screen.findByRole("heading", {
                name: "Execution record #13",
            }),
        ).toBeInTheDocument();
        expect(await screen.findByText(/"ok": true/)).toBeInTheDocument();
    });
});
