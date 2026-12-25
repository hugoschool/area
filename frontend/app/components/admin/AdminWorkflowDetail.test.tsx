import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { MemoryRouter, Route, Routes } from "react-router";
import { server } from "~/test/server";
import AdminWorkflowDetail from "./AdminWorkflowDetail";

const base = "http://localhost:8080";

const rawWorkflow = {
    id: 7,
    name: "Deploy",
    enabled: true,
    created_at: "2025-01-01T00:00:00Z",
    updated_at: "2025-01-02T00:00:00Z",
    nodes: [
        {
            id: 11,
            ref: "trigger",
            kind: "action",
            service: "webhook",
            name: "received",
            params: {},
            position: { x: 0, y: 0 },
        },
    ],
    edges: [
        {
            id: 21,
            source: "trigger",
            target: "node_2",
            branch: "true",
        },
    ],
};

const rawRun = {
    id: 12,
    workflow_id: 7,
    trigger_source: "webhook",
    event_key: "e1",
    payload: {},
    status: "succeeded",
    error: "",
    created_at: "2025-01-03T00:00:00Z",
};

function renderWorkflow(workflowId = "7") {
    return render(
        <MemoryRouter
            initialEntries={[`/admin/users/2/workflows/${workflowId}`]}
        >
            <Routes>
                <Route
                    path="/admin/users/:id/workflows/:workflowId"
                    element={<AdminWorkflowDetail />}
                />
                <Route path="/login" element={<div>Login page</div>} />
                <Route path="/admin" element={<div>Admin page</div>} />
                <Route
                    path="/admin/users/:id/workflows/:workflowId/runs/:runId"
                    element={<div>Run page</div>}
                />
            </Routes>
        </MemoryRouter>,
    );
}

describe("AdminWorkflowDetail", () => {
    beforeEach(() => {
        localStorage.setItem("token", "admin-token");
    });

    it("shows sanitized workflow details and links to execution records", async () => {
        let runsCalls = 0;
        server.use(
            http.get(`${base}/admin/users/2/workflows/7`, () =>
                HttpResponse.json({ workflow: rawWorkflow }),
            ),
            http.get(`${base}/admin/users/2/workflows/7/runs`, () => {
                runsCalls += 1;
                return HttpResponse.json({ runs: [rawRun] });
            }),
        );
        const user = userEvent.setup();
        renderWorkflow();

        expect(
            await screen.findByRole("heading", { name: "Deploy" }),
        ).toBeInTheDocument();
        expect(
            screen.getByText("trigger · action · webhook/received"),
        ).toBeInTheDocument();
        expect(screen.getByText("trigger → node_2")).toBeInTheDocument();
        expect(screen.getByText("true")).toBeInTheDocument();
        const runLink = await screen.findByRole("link", {
            name: /#12.*webhook.*Succeeded/,
        });
        expect(runLink).toHaveAttribute(
            "href",
            "/admin/users/2/workflows/7/runs/12",
        );
        expect(
            screen.getByRole("link", { name: "Back to user" }),
        ).toHaveAttribute("href", "/admin/users/2");

        await user.click(screen.getByRole("button", { name: "Refresh" }));
        await waitFor(() => expect(runsCalls).toBe(2));

        await user.click(runLink);
        expect(await screen.findByText("Run page")).toBeInTheDocument();
    });

    it("shows workflow not found", async () => {
        server.use(
            http.get(`${base}/admin/users/2/workflows/7`, () =>
                HttpResponse.json({}, { status: 404 }),
            ),
            http.get(`${base}/admin/users/2/workflows/7/runs`, () =>
                HttpResponse.json({ runs: [] }),
            ),
        );
        renderWorkflow();
        expect(await screen.findByRole("alert")).toHaveTextContent(
            "Workflow not found.",
        );
    });

    it("signs out on 401", async () => {
        server.use(
            http.get(`${base}/admin/users/2/workflows/7`, () =>
                HttpResponse.json({}, { status: 401 }),
            ),
            http.get(`${base}/admin/users/2/workflows/7/runs`, () =>
                HttpResponse.json({ runs: [] }),
            ),
        );
        renderWorkflow();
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
        );
        const user = userEvent.setup();
        renderWorkflow();

        await screen.findByRole("link", { name: /#12/ });
        await user.click(screen.getByRole("button", { name: "Refresh" }));

        expect(await screen.findByRole("alert")).toHaveTextContent(
            "Could not load the logs, try again.",
        );
    });

    it("shows forbidden when refreshing execution records is rejected", async () => {
        let runsCalls = 0;
        server.use(
            http.get(`${base}/admin/users/2/workflows/7`, () =>
                HttpResponse.json({ workflow: rawWorkflow }),
            ),
            http.get(`${base}/admin/users/2/workflows/7/runs`, () => {
                runsCalls += 1;
                return runsCalls === 1
                    ? HttpResponse.json({ runs: [rawRun] })
                    : HttpResponse.json({}, { status: 403 });
            }),
        );
        const user = userEvent.setup();
        renderWorkflow();

        await screen.findByRole("link", { name: /#12/ });
        await user.click(screen.getByRole("button", { name: "Refresh" }));

        expect(await screen.findByRole("alert")).toHaveTextContent(
            "Administrator access required.",
        );
    });
});
