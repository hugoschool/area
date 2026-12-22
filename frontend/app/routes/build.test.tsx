import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { MemoryRouter, Route, Routes } from "react-router";
import { testCatalog } from "~/test/fixtures";
import { server } from "~/test/server";
import Build, { meta } from "./build";

const base = "http://localhost:8080";

const { getCatalogMock } = vi.hoisted(() => ({
    getCatalogMock: vi.fn(),
}));

vi.mock("~/lib/api/catalog", () => ({
    getCatalog: getCatalogMock,
}));

vi.mock("~/components/build/WorkflowCanvas", () => ({
    default: () => null,
}));

const rawWorkflow = {
    id: 7,
    name: "Existing workflow",
    enabled: true,
    created_at: "2025-01-01T00:00:00Z",
    updated_at: "2025-01-02T00:00:00Z",
    nodes: [
        {
            id: 1,
            ref: "trigger",
            kind: "action",
            service: "webhook",
            name: "received",
            params: {},
            position: { x: 80, y: 80 },
        },
        {
            id: 2,
            ref: "node_2",
            kind: "reaction",
            service: "github",
            name: "create_issue",
            params: { repo: "owner/repo", title: "Issue", private: false },
            position: { x: 400, y: 80 },
        },
    ],
    edges: [{ id: 3, source: "trigger", target: "node_2" }],
};

function renderBuild(url = "/build") {
    return render(
        <MemoryRouter initialEntries={[url]}>
            <Routes>
                <Route path="/build" element={<Build />} />
                <Route path="/login" element={<div>Login page</div>} />
            </Routes>
        </MemoryRouter>,
    );
}

function mockWorkflowEndpoints() {
    server.use(
        http.get(`${base}/workflows`, () =>
            HttpResponse.json({
                workflows: [
                    {
                        id: 7,
                        name: "Existing workflow",
                        enabled: true,
                        created_at: rawWorkflow.created_at,
                        updated_at: rawWorkflow.updated_at,
                    },
                ],
            }),
        ),
        http.get(`${base}/workflows/7`, () =>
            HttpResponse.json({ workflow: rawWorkflow }),
        ),
        http.get(`${base}/workflows/7/runs`, () =>
            HttpResponse.json({ runs: [] }),
        ),
    );
}

describe("Build route", () => {
    beforeEach(() => {
        getCatalogMock.mockReset();
        server.use(
            http.get(`${base}/workflows`, () =>
                HttpResponse.json({ workflows: [] }),
            ),
            http.get(`${base}/workflows/7/runs`, () =>
                HttpResponse.json({ runs: [] }),
            ),
        );
    });

    it("exposes page metadata", () => {
        expect(meta()).toEqual([{ title: "AREA · Build" }]);
    });

    it("requires authentication", () => {
        renderBuild();
        expect(
            screen.getByText("You need to be signed in to build a workflow."),
        ).toBeInTheDocument();
        expect(screen.getByRole("link", { name: "Sign in" })).toHaveAttribute(
            "href",
            "/login",
        );
        expect(getCatalogMock).not.toHaveBeenCalled();
    });

    it("retries loading the catalog after a failure", async () => {
        localStorage.setItem("token", "token-1");
        getCatalogMock
            .mockRejectedValueOnce(new Error("down"))
            .mockResolvedValue(testCatalog);
        const user = userEvent.setup();
        renderBuild();

        expect(
            await screen.findByText("Could not load the capability catalog."),
        ).toBeInTheDocument();
        await user.click(screen.getByRole("button", { name: "Retry" }));

        await waitFor(() => {
            expect(getCatalogMock).toHaveBeenNthCalledWith(2, true);
        });
        expect(
            await screen.findByRole("heading", { name: "Workflow settings" }),
        ).toBeInTheDocument();
        expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
        expect(
            screen.getByText("The workflow needs a name."),
        ).toBeInTheDocument();
    });

    it("shows a not found state for an invalid id and starts a new workflow", async () => {
        localStorage.setItem("token", "token-1");
        getCatalogMock.mockResolvedValue(testCatalog);
        const user = userEvent.setup();
        renderBuild("/build?id=invalid");

        expect(
            await screen.findByText("Workflow not found"),
        ).toBeInTheDocument();
        const startNew = screen.getByRole("link", {
            name: "Start a new workflow",
        });
        expect(startNew).toHaveAttribute("href", "/build");
        await user.click(startNew);

        await waitFor(() => {
            expect(screen.getAllByLabelText("Name")[0]).toHaveValue("");
        });
    });

    it("shows a not found state when the workflow request returns 404", async () => {
        localStorage.setItem("token", "token-1");
        getCatalogMock.mockResolvedValue(testCatalog);
        server.use(
            http.get(`${base}/workflows/7`, () =>
                HttpResponse.json({}, { status: 404 }),
            ),
            http.get(`${base}/workflows/7/runs`, () =>
                HttpResponse.json({ runs: [] }),
            ),
            http.get(`${base}/workflows`, () =>
                HttpResponse.json({ workflows: [] }),
            ),
        );

        renderBuild("/build?id=7");

        expect(
            await screen.findByText("Workflow not found"),
        ).toBeInTheDocument();
    });

    it("signs out on a 401 while loading a workflow", async () => {
        localStorage.setItem("token", "token-1");
        getCatalogMock.mockResolvedValue(testCatalog);
        server.use(
            http.get(`${base}/workflows/7`, () =>
                HttpResponse.json({}, { status: 401 }),
            ),
            http.get(`${base}/workflows/7/runs`, () =>
                HttpResponse.json({ runs: [] }),
            ),
            http.get(`${base}/workflows`, () =>
                HttpResponse.json({ workflows: [] }),
            ),
        );

        renderBuild("/build?id=7");

        expect(await screen.findByText("Login page")).toBeInTheDocument();
        expect(localStorage.getItem("token")).toBeNull();
    });

    it("loads and saves an existing workflow", async () => {
        localStorage.setItem("token", "token-1");
        getCatalogMock.mockResolvedValue(testCatalog);
        mockWorkflowEndpoints();
        let savedBody: unknown;
        server.use(
            http.put(`${base}/workflows/7`, async ({ request }) => {
                savedBody = await request.json();
                const body = savedBody as {
                    name: string;
                    enabled: boolean;
                };
                return HttpResponse.json({
                    workflow: {
                        ...rawWorkflow,
                        name: body.name,
                        enabled: body.enabled,
                    },
                });
            }),
        );
        const user = userEvent.setup();
        renderBuild("/build?id=7");

        const nameInputs = await screen.findAllByLabelText("Name");
        await waitFor(() => {
            expect(nameInputs[0]).toHaveValue("Existing workflow");
        });
        fireEvent.change(nameInputs[0], {
            target: { value: "Updated workflow" },
        });
        await user.click(screen.getByRole("checkbox", { name: "Enabled" }));
        await user.click(screen.getByRole("button", { name: "Save" }));

        expect(savedBody).toMatchObject({
            name: "Updated workflow",
            enabled: false,
            nodes: [
                { ref: "trigger", kind: "action" },
                { ref: "node_2", kind: "reaction" },
            ],
            edges: [{ source: "trigger", target: "node_2" }],
        });
        expect(await screen.findByText("Saved")).toBeInTheDocument();
        expect(nameInputs[0]).toHaveValue("Updated workflow");
    });

    it("shows server validation details when saving fails", async () => {
        localStorage.setItem("token", "token-1");
        getCatalogMock.mockResolvedValue(testCatalog);
        mockWorkflowEndpoints();
        server.use(
            http.put(`${base}/workflows/7`, () =>
                HttpResponse.json(
                    { error: "Invalid workflow", details: ["Server detail"] },
                    { status: 400 },
                ),
            ),
        );
        const user = userEvent.setup();
        renderBuild("/build?id=7");
        await waitFor(() => {
            expect(screen.getAllByLabelText("Name")[0]).toHaveValue(
                "Existing workflow",
            );
        });

        await user.click(screen.getByRole("button", { name: "Save" }));

        expect(await screen.findByText("Save failed")).toBeInTheDocument();
        expect(screen.getByText("Server detail")).toBeInTheDocument();
    });

    it("signs out on a 401 when saving", async () => {
        localStorage.setItem("token", "token-1");
        getCatalogMock.mockResolvedValue(testCatalog);
        mockWorkflowEndpoints();
        server.use(
            http.put(`${base}/workflows/7`, () =>
                HttpResponse.json({}, { status: 401 }),
            ),
        );
        const user = userEvent.setup();
        renderBuild("/build?id=7");
        await waitFor(() => {
            expect(screen.getAllByLabelText("Name")[0]).toHaveValue(
                "Existing workflow",
            );
        });

        await user.click(screen.getByRole("button", { name: "Save" }));

        expect(await screen.findByText("Login page")).toBeInTheDocument();
        expect(localStorage.getItem("token")).toBeNull();
    });

    it("confirms before discarding unsaved changes with a new workflow", async () => {
        localStorage.setItem("token", "token-1");
        getCatalogMock.mockResolvedValue(testCatalog);
        mockWorkflowEndpoints();
        const confirmSpy = vi.spyOn(window, "confirm").mockReturnValue(false);
        const user = userEvent.setup();
        renderBuild("/build?id=7");
        const nameInputs = await screen.findAllByLabelText("Name");
        await waitFor(() => {
            expect(nameInputs[0]).toHaveValue("Existing workflow");
        });

        fireEvent.change(nameInputs[0], { target: { value: "Dirty" } });
        await user.click(screen.getByRole("button", { name: "New workflow" }));
        expect(confirmSpy).toHaveBeenCalledWith(
            "Discard unsaved changes and open another workflow?",
        );
        expect(screen.getAllByLabelText("Name")[0]).toHaveValue("Dirty");

        confirmSpy.mockReturnValue(true);
        await user.click(screen.getByRole("button", { name: "New workflow" }));
        await waitFor(() => {
            expect(screen.getAllByLabelText("Name")[0]).toHaveValue("");
        });
    });
});
