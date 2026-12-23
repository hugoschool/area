import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { MemoryRouter, Route, Routes } from "react-router";
import { server } from "~/test/server";
import AdminUserDetail from "./AdminUserDetail";

const base = "http://localhost:8080";

const rawUser = {
    id: 2,
    username: "alice",
    role: "user",
    disabled: false,
    created_at: "2025-01-01T00:00:00Z",
    linked_providers: [
        {
            id: "github",
            name: "GitHub",
            provider_user_id: "gh-2",
            linked_at: "2025-01-02T00:00:00Z",
        },
    ],
};

const rawWorkflows = {
    workflows: [
        {
            id: 7,
            name: "Deploy",
            enabled: true,
            created_at: "2025-01-01T00:00:00Z",
            updated_at: "2025-01-02T00:00:00Z",
        },
    ],
};

function renderUser(id = "2") {
    return render(
        <MemoryRouter initialEntries={[`/admin/users/${id}`]}>
            <Routes>
                <Route path="/admin/users/:id" element={<AdminUserDetail />} />
                <Route path="/login" element={<div>Login page</div>} />
                <Route path="/admin" element={<div>Admin page</div>} />
            </Routes>
        </MemoryRouter>,
    );
}

describe("AdminUserDetail", () => {
    beforeEach(() => {
        localStorage.setItem("token", "admin-token");
    });

    it("loads a user, linked providers and workflows without tokens", async () => {
        server.use(
            http.get(`${base}/admin/users/2`, () => HttpResponse.json(rawUser)),
            http.get(`${base}/admin/users/2/workflows`, () =>
                HttpResponse.json(rawWorkflows),
            ),
        );

        renderUser();

        expect(
            await screen.findByRole("heading", { name: "alice" }),
        ).toBeInTheDocument();
        expect(screen.getByText("GitHub")).toBeInTheDocument();
        expect(screen.getByText("gh-2")).toBeInTheDocument();
        expect(
            screen.getByText(
                "Third-party tokens are never shown by the administration area.",
            ),
        ).toBeInTheDocument();
        expect(screen.getByRole("link", { name: /Deploy/ })).toHaveAttribute(
            "href",
            "/admin/users/2/workflows/7",
        );
        expect(
            screen.getByRole("link", { name: "Back to administration" }),
        ).toHaveAttribute("href", "/admin");
    });

    it("disables a user", async () => {
        let patchBody: unknown;
        server.use(
            http.get(`${base}/admin/users/2`, () => HttpResponse.json(rawUser)),
            http.get(`${base}/admin/users/2/workflows`, () =>
                HttpResponse.json({ workflows: [] }),
            ),
            http.patch(`${base}/admin/users/2`, async ({ request }) => {
                patchBody = await request.json();
                return HttpResponse.json({
                    id: 2,
                    username: "alice",
                    role: "user",
                    disabled: true,
                    disabled_at: "2025-01-03T00:00:00Z",
                    created_at: "2025-01-01T00:00:00Z",
                });
            }),
        );
        const user = userEvent.setup();
        renderUser();

        await user.click(
            await screen.findByRole("button", { name: "Disable user" }),
        );

        await waitFor(() => expect(patchBody).toEqual({ disabled: true }));
        expect(
            await screen.findByRole("button", { name: "Enable user" }),
        ).toBeInTheDocument();
        expect(screen.getAllByText("Disabled").length).toBeGreaterThan(0);
    });

    it("shows not found state", async () => {
        server.use(
            http.get(`${base}/admin/users/2`, () =>
                HttpResponse.json({}, { status: 404 }),
            ),
            http.get(`${base}/admin/users/2/workflows`, () =>
                HttpResponse.json({ workflows: [] }),
            ),
        );
        renderUser();
        expect(await screen.findByRole("alert")).toHaveTextContent(
            "User not found.",
        );
    });

    it("rejects an invalid id", async () => {
        renderUser("invalid");
        expect(await screen.findByRole("alert")).toHaveTextContent(
            "User not found.",
        );
    });

    it("signs out on 401", async () => {
        server.use(
            http.get(`${base}/admin/users/2`, () =>
                HttpResponse.json({}, { status: 401 }),
            ),
            http.get(`${base}/admin/users/2/workflows`, () =>
                HttpResponse.json({ workflows: [] }),
            ),
        );
        renderUser();
        expect(await screen.findByText("Login page")).toBeInTheDocument();
        expect(localStorage.getItem("token")).toBeNull();
    });
});
