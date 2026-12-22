import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { MemoryRouter, Route, Routes } from "react-router";
import { server } from "~/test/server";
import Workflows from "./Workflows";

const base = "http://localhost:8080";

function renderWorkflows() {
    return render(
        <MemoryRouter initialEntries={["/profile/workflow"]}>
            <Routes>
                <Route path="/profile/workflow" element={<Workflows />} />
                <Route path="/login" element={<div>Login page</div>} />
                <Route
                    path="/profile/workflows/:id"
                    element={<div>Workflow detail</div>}
                />
                <Route path="/build" element={<div>Build page</div>} />
            </Routes>
        </MemoryRouter>,
    );
}

describe("Workflows", () => {
    it("redirects to login when there is no token", async () => {
        renderWorkflows();
        expect(await screen.findByText("Login page")).toBeInTheDocument();
    });

    it("lists workflows sorted by update time", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/workflows`, () =>
                HttpResponse.json({
                    workflows: [
                        {
                            id: 1,
                            name: "Older",
                            enabled: false,
                            created_at: "2025-01-01T00:00:00Z",
                            updated_at: "2025-01-01T00:00:00Z",
                        },
                        {
                            id: 2,
                            name: "   ",
                            enabled: true,
                            created_at: "2025-01-01T00:00:00Z",
                            updated_at: "2025-01-03T00:00:00Z",
                        },
                    ],
                }),
            ),
        );

        renderWorkflows();

        const items = await screen.findAllByRole("listitem");
        expect(items).toHaveLength(2);
        expect(items[0]).toHaveTextContent("Untitled workflow");
        expect(items[0]).toHaveTextContent("Enabled");
        expect(items[1]).toHaveTextContent("Older");
        expect(items[1]).toHaveTextContent("Disabled");
        expect(
            screen.getByRole("link", { name: /Untitled workflow/ }),
        ).toHaveAttribute("href", "/profile/workflows/2");
        expect(
            screen.getByRole("link", { name: "Create a workflow" }),
        ).toHaveAttribute("href", "/build");

        const user = userEvent.setup();
        await user.click(screen.getByRole("link", { name: /Older/ }));
        expect(await screen.findByText("Workflow detail")).toBeInTheDocument();
    });

    it("shows an empty state", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/workflows`, () =>
                HttpResponse.json({ workflows: [] }),
            ),
        );

        renderWorkflows();

        expect(
            await screen.findByText("You have not created any workflows yet."),
        ).toBeInTheDocument();
    });

    it("shows a load error", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/workflows`, () =>
                HttpResponse.json({}, { status: 500 }),
            ),
        );

        renderWorkflows();

        expect(await screen.findByRole("alert")).toHaveTextContent(
            "Could not load your workflows, try again.",
        );
    });

    it("signs out on a 401", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/workflows`, () =>
                HttpResponse.json({}, { status: 401 }),
            ),
        );

        renderWorkflows();

        expect(await screen.findByText("Login page")).toBeInTheDocument();
        expect(localStorage.getItem("token")).toBeNull();
    });
});
