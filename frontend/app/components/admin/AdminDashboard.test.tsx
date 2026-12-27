import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { MemoryRouter, Route, Routes } from "react-router";
import { server } from "~/test/server";
import AdminDashboard from "./AdminDashboard";
import AdminGuard from "./AdminGuard";

const base = "http://localhost:8080";
const meUrl = `${base}/users/me`;
const usersUrl = `${base}/admin/users`;
const servicesUrl = `${base}/admin/services`;
const auditUrl = `${base}/admin/audit-logs`;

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

const rawAudit = {
    id: 5,
    actor_user_id: 1,
    actor_username: "root",
    action: "user.disable",
    target_type: "user",
    target_id: "2",
    details: { username: "alice" },
    created_at: "2025-01-02T00:00:00Z",
};

function renderDashboard() {
    return render(
        <MemoryRouter initialEntries={["/admin"]}>
            <Routes>
                <Route
                    path="/admin"
                    element={
                        <AdminGuard>
                            <AdminDashboard />
                        </AdminGuard>
                    }
                />
                <Route path="/login" element={<div>Login page</div>} />
                <Route path="/profile" element={<div>Profile page</div>} />
                <Route
                    path="/admin/users/:id"
                    element={<div>User detail page</div>}
                />
            </Routes>
        </MemoryRouter>,
    );
}

describe("AdminDashboard", () => {
    it("redirects to login without a token", async () => {
        renderDashboard();
        expect(await screen.findByText("Login page")).toBeInTheDocument();
    });

    it("refuses a normal user", async () => {
        localStorage.setItem("token", "user-token");
        let adminRequests = 0;
        server.use(
            http.get(meUrl, () =>
                HttpResponse.json({
                    id: 2,
                    username: "alice",
                    role: "user",
                    created_at: "2025-01-01T00:00:00Z",
                }),
            ),
            http.get(usersUrl, () => {
                adminRequests += 1;
                return HttpResponse.json({ users: [] });
            }),
        );

        renderDashboard();

        expect(await screen.findByRole("alert")).toHaveTextContent(
            "Administrator access required.",
        );
        expect(adminRequests).toBe(0);
    });

    it("lists users, services and audit entries with actor and time", async () => {
        localStorage.setItem("token", "admin-token");
        server.use(
            http.get(meUrl, () =>
                HttpResponse.json({
                    id: 1,
                    username: "root",
                    role: "admin",
                    created_at: "2025-01-01T00:00:00Z",
                }),
            ),
            http.get(usersUrl, () => HttpResponse.json({ users: [rawUser] })),
            http.get(servicesUrl, () =>
                HttpResponse.json({ services: [rawService] }),
            ),
            http.get(auditUrl, () =>
                HttpResponse.json({ audit_logs: [rawAudit] }),
            ),
        );

        renderDashboard();

        expect(
            await screen.findByRole("link", { name: "alice" }),
        ).toHaveAttribute("href", "/admin/users/2");
        expect(screen.getByText("Timer")).toBeInTheDocument();
        expect(screen.getByText("root (#1)")).toBeInTheDocument();
        expect(screen.getByText("user.disable")).toBeInTheDocument();
        expect(screen.getByRole("link", { name: "user #2" })).toHaveAttribute(
            "href",
            "/admin/users/2",
        );
        const time = screen.getByText(/2025/).closest("time");
        expect(time).toHaveAttribute("dateTime", "2025-01-02T00:00:00Z");
    });

    it("disables a user and refreshes the audit log", async () => {
        localStorage.setItem("token", "admin-token");
        let patchBody: unknown;
        let auditCalls = 0;
        server.use(
            http.get(meUrl, () =>
                HttpResponse.json({
                    id: 1,
                    username: "root",
                    role: "admin",
                    created_at: "2025-01-01T00:00:00Z",
                }),
            ),
            http.get(usersUrl, () => HttpResponse.json({ users: [rawUser] })),
            http.get(servicesUrl, () =>
                HttpResponse.json({ services: [rawService] }),
            ),
            http.get(auditUrl, () => {
                auditCalls += 1;
                return HttpResponse.json({ audit_logs: [rawAudit] });
            }),
            http.patch(`${base}/admin/users/2`, async ({ request }) => {
                patchBody = await request.json();
                return HttpResponse.json({
                    ...rawUser,
                    disabled: true,
                    disabled_at: "2025-01-03T00:00:00Z",
                });
            }),
        );
        const user = userEvent.setup();
        renderDashboard();

        await user.click(
            await screen.findByRole("button", { name: "Disable alice" }),
        );

        await waitFor(() => expect(patchBody).toEqual({ disabled: true }));
        expect(
            await screen.findByRole("button", { name: "Enable alice" }),
        ).toBeInTheDocument();
        await waitFor(() => expect(auditCalls).toBe(2));
    });

    it("disables a service", async () => {
        localStorage.setItem("token", "admin-token");
        let patchBody: unknown;
        server.use(
            http.get(meUrl, () =>
                HttpResponse.json({
                    id: 1,
                    username: "root",
                    role: "admin",
                    created_at: "2025-01-01T00:00:00Z",
                }),
            ),
            http.get(usersUrl, () => HttpResponse.json({ users: [] })),
            http.get(servicesUrl, () =>
                HttpResponse.json({ services: [rawService] }),
            ),
            http.get(auditUrl, () => HttpResponse.json({ audit_logs: [] })),
            http.patch(`${base}/admin/services/timer`, async ({ request }) => {
                patchBody = await request.json();
                return HttpResponse.json({
                    ...rawService,
                    disabled: true,
                    disabled_at: "2025-01-03T00:00:00Z",
                });
            }),
        );
        const user = userEvent.setup();
        renderDashboard();

        await user.click(
            await screen.findByRole("button", { name: "Disable Timer" }),
        );

        await waitFor(() => expect(patchBody).toEqual({ disabled: true }));
        expect(
            await screen.findByRole("button", { name: "Enable Timer" }),
        ).toBeInTheDocument();
    });

    it("shows action errors", async () => {
        localStorage.setItem("token", "admin-token");
        server.use(
            http.get(meUrl, () =>
                HttpResponse.json({
                    id: 1,
                    username: "root",
                    role: "admin",
                    created_at: "2025-01-01T00:00:00Z",
                }),
            ),
            http.get(usersUrl, () => HttpResponse.json({ users: [rawUser] })),
            http.get(servicesUrl, () =>
                HttpResponse.json({ services: [rawService] }),
            ),
            http.get(auditUrl, () => HttpResponse.json({ audit_logs: [] })),
            http.patch(`${base}/admin/users/2`, () =>
                HttpResponse.json(
                    { error: "cannot disable your own account" },
                    { status: 409 },
                ),
            ),
        );
        const user = userEvent.setup();
        renderDashboard();

        await user.click(
            await screen.findByRole("button", { name: "Disable alice" }),
        );

        expect(await screen.findByRole("alert")).toHaveTextContent(
            "cannot disable your own account",
        );
    });

    it("shows a load error and retries", async () => {
        localStorage.setItem("token", "admin-token");
        let calls = 0;
        server.use(
            http.get(meUrl, () =>
                HttpResponse.json({
                    id: 1,
                    username: "root",
                    role: "admin",
                    created_at: "2025-01-01T00:00:00Z",
                }),
            ),
            http.get(usersUrl, () => {
                calls += 1;
                return calls === 1
                    ? HttpResponse.json({}, { status: 500 })
                    : HttpResponse.json({ users: [rawUser] });
            }),
            http.get(servicesUrl, () => HttpResponse.json({ services: [] })),
            http.get(auditUrl, () => HttpResponse.json({ audit_logs: [] })),
        );
        const user = userEvent.setup();
        renderDashboard();

        expect(await screen.findByRole("alert")).toHaveTextContent(
            "Could not load the administration area, try again.",
        );
        await user.click(screen.getByRole("button", { name: "Retry" }));
        expect(
            await screen.findByRole("link", { name: "alice" }),
        ).toBeInTheDocument();
    });

    it("signs out on a 401", async () => {
        localStorage.setItem("token", "admin-token");
        server.use(
            http.get(meUrl, () =>
                HttpResponse.json({
                    id: 1,
                    username: "root",
                    role: "admin",
                    created_at: "2025-01-01T00:00:00Z",
                }),
            ),
            http.get(usersUrl, () => HttpResponse.json({}, { status: 401 })),
            http.get(servicesUrl, () => HttpResponse.json({ services: [] })),
            http.get(auditUrl, () => HttpResponse.json({ audit_logs: [] })),
        );

        renderDashboard();

        expect(await screen.findByText("Login page")).toBeInTheDocument();
        expect(localStorage.getItem("token")).toBeNull();
    });
});
