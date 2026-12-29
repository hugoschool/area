import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { MemoryRouter, Route, Routes } from "react-router";
import { server } from "~/test/server";
import Profile from "./Profile";

const base = "http://localhost:8080";

const userResponse = {
    id: 42,
    username: "alice",
    created_at: "2020-01-15T00:00:00Z",
};

const providersResponse = {
    providers: [
        {
            id: "github",
            name: "GitHub",
            description: "Code host",
            auth: "oauth2",
            configured: true,
            installable: false,
            scopes: ["repo"],
        },
        {
            id: "gitlab",
            name: "GitLab",
            description: "Other host",
            auth: "oauth2",
            configured: false,
            installable: false,
        },
        {
            id: "bitbucket",
            name: "Bitbucket",
            description: "Bitbucket host",
            auth: "oauth2",
            configured: false,
            installable: false,
        },
        {
            id: "discord",
            name: "Discord",
            description: "Messages and reactions in Discord channels.",
            auth: "oauth2",
            configured: true,
            installable: true,
            scopes: ["identify", "email", "guilds"],
        },
        {
            id: "basic",
            name: "Basic auth",
            description: "Not OAuth",
            auth: "api_key",
            configured: true,
            installable: false,
        },
    ],
};

const linkedResponse = {
    providers: [
        { id: "bitbucket", name: "Bitbucket", provider_user_id: "bb-9" },
    ],
};

function renderProfile() {
    return render(
        <MemoryRouter initialEntries={["/profile"]}>
            <Routes>
                <Route path="/profile" element={<Profile />} />
                <Route path="/login" element={<div>Login page</div>} />
            </Routes>
        </MemoryRouter>,
    );
}

const originalLocation = window.location;

function stubLocation() {
    const assign = vi.fn();
    Object.defineProperty(window, "location", {
        configurable: true,
        writable: true,
        value: { assign },
    });
    return assign;
}

describe("Profile", () => {
    afterEach(() => {
        Object.defineProperty(window, "location", {
            configurable: true,
            writable: true,
            value: originalLocation,
        });
    });

    it("redirects to login when there is no token", async () => {
        renderProfile();
        expect(await screen.findByText("Login page")).toBeInTheDocument();
    });

    it("renders the user and provider list", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/users/me`, () => HttpResponse.json(userResponse)),
            http.get(`${base}/providers`, () =>
                HttpResponse.json(providersResponse),
            ),
            http.get(`${base}/users/me/providers`, () =>
                HttpResponse.json(linkedResponse),
            ),
        );

        renderProfile();

        expect(
            await screen.findByRole("heading", { name: "alice" }),
        ).toBeInTheDocument();
        expect(screen.getByText("Profile")).toBeInTheDocument();
        expect(screen.getByText("#42")).toBeInTheDocument();
        expect(screen.getByText(/2020/)).toBeInTheDocument();
        expect(
            screen.getByRole("button", { name: "Link GitHub" }),
        ).toBeInTheDocument();
        expect(
            screen.getByRole("button", { name: "Unlink Bitbucket" }),
        ).toBeInTheDocument();
        expect(screen.getByText("Linked as bb-9")).toBeInTheDocument();
        expect(screen.getByText("Other host")).toBeInTheDocument();
        expect(screen.getByText("Not configured")).toBeInTheDocument();
        expect(screen.queryByText("Basic auth")).not.toBeInTheDocument();
    });

    it("shows GitHub username and Google email instead of account ids", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/users/me`, () => HttpResponse.json(userResponse)),
            http.get(`${base}/providers`, () =>
                HttpResponse.json({
                    providers: [
                        {
                            id: "github",
                            name: "GitHub",
                            description: "Code host",
                            auth: "oauth2",
                            configured: true,
                            installable: false,
                        },
                        {
                            id: "google",
                            name: "Google",
                            description: "Google account",
                            auth: "oauth2",
                            configured: true,
                            installable: false,
                        },
                    ],
                }),
            ),
            http.get(`${base}/users/me/providers`, () =>
                HttpResponse.json({
                    providers: [
                        {
                            id: "github",
                            name: "GitHub",
                            provider_user_id: "123456",
                            username: "octocat",
                        },
                        {
                            id: "google",
                            name: "Google",
                            provider_user_id: "sub-987654",
                            email: "ada@example.com",
                        },
                    ],
                }),
            ),
        );

        renderProfile();

        expect(
            await screen.findByText("Linked as octocat"),
        ).toBeInTheDocument();
        expect(
            screen.getByText("Linked as ada@example.com"),
        ).toBeInTheDocument();
        expect(screen.queryByText(/123456/)).not.toBeInTheDocument();
        expect(screen.queryByText(/sub-987654/)).not.toBeInTheDocument();
    });

    it("shows a dash for an invalid creation date", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/users/me`, () =>
                HttpResponse.json({ ...userResponse, created_at: "invalid" }),
            ),
            http.get(`${base}/providers`, () =>
                HttpResponse.json({ providers: [] }),
            ),
            http.get(`${base}/users/me/providers`, () =>
                HttpResponse.json({ providers: [] }),
            ),
        );

        renderProfile();

        expect(
            await screen.findByRole("heading", { name: "alice" }),
        ).toBeInTheDocument();
        expect(screen.getByText("—")).toBeInTheDocument();
        expect(screen.getByText("No providers available.")).toBeInTheDocument();
    });

    it("starts linking a provider and redirects to the provider URL", async () => {
        localStorage.setItem("token", "token-1");
        const assign = stubLocation();
        let linkAuth: string | null = null;
        server.use(
            http.get(`${base}/users/me`, () => HttpResponse.json(userResponse)),
            http.get(`${base}/providers`, () =>
                HttpResponse.json(providersResponse),
            ),
            http.get(`${base}/users/me/providers`, () =>
                HttpResponse.json(linkedResponse),
            ),
            http.post(`${base}/providers/github/link`, ({ request }) => {
                linkAuth = request.headers.get("Authorization");
                return HttpResponse.json({
                    url: "https://github.com/oauth",
                });
            }),
        );
        const user = userEvent.setup();
        renderProfile();

        await user.click(
            await screen.findByRole("button", { name: "Link GitHub" }),
        );

        await waitFor(() => {
            expect(assign).toHaveBeenCalledWith("https://github.com/oauth");
        });
        expect(linkAuth).toBe("Bearer token-1");
    });

    it("adds an installable bot and redirects to the returned URL", async () => {
        localStorage.setItem("token", "token-1");
        const assign = stubLocation();
        let installAuth: string | null = null;
        server.use(
            http.get(`${base}/users/me`, () => HttpResponse.json(userResponse)),
            http.get(`${base}/providers`, () =>
                HttpResponse.json(providersResponse),
            ),
            http.get(`${base}/users/me/providers`, () =>
                HttpResponse.json(linkedResponse),
            ),
            http.post(`${base}/providers/discord/install`, ({ request }) => {
                installAuth = request.headers.get("Authorization");
                return HttpResponse.json({
                    url: "https://discord.com/oauth2/authorize?client_id=123&scope=bot",
                });
            }),
        );
        const user = userEvent.setup();
        renderProfile();

        const installButtons = await screen.findAllByRole("button", {
            name: /Add bot to server/,
        });
        expect(installButtons).toHaveLength(1);
        expect(
            screen.getByRole("button", { name: "Add bot to server Discord" }),
        ).toBeInTheDocument();
        await user.click(installButtons[0]);

        await waitFor(() => {
            expect(assign).toHaveBeenCalledWith(
                "https://discord.com/oauth2/authorize?client_id=123&scope=bot",
            );
        });
        expect(installAuth).toBe("Bearer token-1");
    });

    it("shows Add bot to server for an already-linked installable provider", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/users/me`, () => HttpResponse.json(userResponse)),
            http.get(`${base}/providers`, () =>
                HttpResponse.json(providersResponse),
            ),
            http.get(`${base}/users/me/providers`, () =>
                HttpResponse.json({
                    providers: [
                        ...linkedResponse.providers,
                        {
                            id: "discord",
                            name: "Discord",
                            provider_user_id: "dc-7",
                        },
                    ],
                }),
            ),
        );

        renderProfile();

        expect(
            await screen.findByRole("button", { name: "Unlink Discord" }),
        ).toBeInTheDocument();
        expect(
            screen.getByRole("button", {
                name: "Add bot to server Discord",
            }),
        ).toBeInTheDocument();
        expect(screen.getByText("Linked as dc-7")).toBeInTheDocument();
    });

    it("does not show Add bot to server for unconfigured or non-installable providers", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/users/me`, () => HttpResponse.json(userResponse)),
            http.get(`${base}/providers`, () =>
                HttpResponse.json({
                    providers: [
                        ...providersResponse.providers,
                        {
                            id: "unconfigured-bot",
                            name: "Unconfigured Bot",
                            description: "Needs credentials",
                            auth: "oauth2",
                            configured: false,
                            installable: true,
                        },
                    ],
                }),
            ),
            http.get(`${base}/users/me/providers`, () =>
                HttpResponse.json(linkedResponse),
            ),
        );

        renderProfile();

        expect(
            await screen.findByRole("button", {
                name: "Add bot to server Discord",
            }),
        ).toBeInTheDocument();
        expect(
            screen.queryByRole("button", {
                name: "Add bot to server GitHub",
            }),
        ).not.toBeInTheDocument();
        expect(
            screen.queryByRole("button", {
                name: "Add bot to server Unconfigured Bot",
            }),
        ).not.toBeInTheDocument();
        expect(screen.getByText("Needs credentials")).toBeInTheDocument();
    });

    it("shows an install error", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/users/me`, () => HttpResponse.json(userResponse)),
            http.get(`${base}/providers`, () =>
                HttpResponse.json(providersResponse),
            ),
            http.get(`${base}/users/me/providers`, () =>
                HttpResponse.json(linkedResponse),
            ),
            http.post(`${base}/providers/discord/install`, () =>
                HttpResponse.json({}, { status: 503 }),
            ),
        );
        const user = userEvent.setup();
        renderProfile();

        await user.click(
            await screen.findByRole("button", {
                name: "Add bot to server Discord",
            }),
        );

        expect(await screen.findByRole("alert")).toHaveTextContent(
            "Could not add the bot to this server, try again.",
        );
    });

    it("signs out on a 401 when installing a bot", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/users/me`, () => HttpResponse.json(userResponse)),
            http.get(`${base}/providers`, () =>
                HttpResponse.json(providersResponse),
            ),
            http.get(`${base}/users/me/providers`, () =>
                HttpResponse.json(linkedResponse),
            ),
            http.post(`${base}/providers/discord/install`, () =>
                HttpResponse.json({}, { status: 401 }),
            ),
        );
        const user = userEvent.setup();
        renderProfile();

        await user.click(
            await screen.findByRole("button", {
                name: "Add bot to server Discord",
            }),
        );

        expect(await screen.findByText("Login page")).toBeInTheDocument();
        expect(localStorage.getItem("token")).toBeNull();
    });

    it("unlinks a provider and updates the list", async () => {
        localStorage.setItem("token", "token-1");
        let deleteAuth: string | null = null;
        server.use(
            http.get(`${base}/users/me`, () => HttpResponse.json(userResponse)),
            http.get(`${base}/providers`, () =>
                HttpResponse.json(providersResponse),
            ),
            http.get(`${base}/users/me/providers`, () =>
                HttpResponse.json(linkedResponse),
            ),
            http.delete(
                `${base}/users/me/providers/bitbucket`,
                ({ request }) => {
                    deleteAuth = request.headers.get("Authorization");
                    return new HttpResponse(null, { status: 204 });
                },
            ),
        );
        const user = userEvent.setup();
        renderProfile();

        await user.click(
            await screen.findByRole("button", { name: "Unlink Bitbucket" }),
        );

        await waitFor(() => {
            expect(
                screen.queryByText("Linked as bb-9"),
            ).not.toBeInTheDocument();
        });
        expect(
            screen.queryByRole("button", { name: "Unlink Bitbucket" }),
        ).not.toBeInTheDocument();
        expect(deleteAuth).toBe("Bearer token-1");
    });

    it("shows provider action errors", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/users/me`, () => HttpResponse.json(userResponse)),
            http.get(`${base}/providers`, () =>
                HttpResponse.json(providersResponse),
            ),
            http.get(`${base}/users/me/providers`, () =>
                HttpResponse.json(linkedResponse),
            ),
            http.delete(`${base}/users/me/providers/bitbucket`, () =>
                HttpResponse.json({}, { status: 500 }),
            ),
        );
        const user = userEvent.setup();
        renderProfile();

        await user.click(
            await screen.findByRole("button", { name: "Unlink Bitbucket" }),
        );

        expect(await screen.findByRole("alert")).toHaveTextContent(
            "Could not unlink this provider, try again.",
        );
    });

    it("shows a link error", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/users/me`, () => HttpResponse.json(userResponse)),
            http.get(`${base}/providers`, () =>
                HttpResponse.json(providersResponse),
            ),
            http.get(`${base}/users/me/providers`, () =>
                HttpResponse.json(linkedResponse),
            ),
            http.post(`${base}/providers/github/link`, () =>
                HttpResponse.json({}, { status: 500 }),
            ),
        );
        const user = userEvent.setup();
        renderProfile();

        await user.click(
            await screen.findByRole("button", { name: "Link GitHub" }),
        );

        expect(await screen.findByRole("alert")).toHaveTextContent(
            "Could not link this provider, try again.",
        );
    });

    it("signs out on a 401 when linking a provider", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/users/me`, () => HttpResponse.json(userResponse)),
            http.get(`${base}/providers`, () =>
                HttpResponse.json(providersResponse),
            ),
            http.get(`${base}/users/me/providers`, () =>
                HttpResponse.json(linkedResponse),
            ),
            http.post(`${base}/providers/github/link`, () =>
                HttpResponse.json({}, { status: 401 }),
            ),
        );
        const user = userEvent.setup();
        renderProfile();

        await user.click(
            await screen.findByRole("button", { name: "Link GitHub" }),
        );

        expect(await screen.findByText("Login page")).toBeInTheDocument();
        expect(localStorage.getItem("token")).toBeNull();
    });

    it("signs out on a 401 when unlinking a provider", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/users/me`, () => HttpResponse.json(userResponse)),
            http.get(`${base}/providers`, () =>
                HttpResponse.json(providersResponse),
            ),
            http.get(`${base}/users/me/providers`, () =>
                HttpResponse.json(linkedResponse),
            ),
            http.delete(`${base}/users/me/providers/bitbucket`, () =>
                HttpResponse.json({}, { status: 401 }),
            ),
        );
        const user = userEvent.setup();
        renderProfile();

        await user.click(
            await screen.findByRole("button", { name: "Unlink Bitbucket" }),
        );

        expect(await screen.findByText("Login page")).toBeInTheDocument();
        expect(localStorage.getItem("token")).toBeNull();
    });

    it("shows a profile error", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/users/me`, () =>
                HttpResponse.json({}, { status: 500 }),
            ),
            http.get(`${base}/providers`, () =>
                HttpResponse.json(providersResponse),
            ),
            http.get(`${base}/users/me/providers`, () =>
                HttpResponse.json(linkedResponse),
            ),
        );

        renderProfile();

        expect(await screen.findByRole("alert")).toHaveTextContent(
            "Could not load your profile, try again.",
        );
    });

    it("signs out on a 401 from the user endpoint", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/users/me`, () =>
                HttpResponse.json({}, { status: 401 }),
            ),
            http.get(`${base}/providers`, () =>
                HttpResponse.json(providersResponse),
            ),
            http.get(`${base}/users/me/providers`, () =>
                HttpResponse.json(linkedResponse),
            ),
        );

        renderProfile();

        expect(await screen.findByText("Login page")).toBeInTheDocument();
        expect(localStorage.getItem("token")).toBeNull();
    });

    it("shows a providers error", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/users/me`, () => HttpResponse.json(userResponse)),
            http.get(`${base}/providers`, () =>
                HttpResponse.json({}, { status: 500 }),
            ),
            http.get(`${base}/users/me/providers`, () =>
                HttpResponse.json(linkedResponse),
            ),
        );

        renderProfile();

        expect(
            await screen.findByRole("heading", { name: "alice" }),
        ).toBeInTheDocument();
        expect(await screen.findByRole("alert")).toHaveTextContent(
            "Could not load your providers, try again.",
        );
    });

    it("signs out on a 401 from the providers endpoint", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/users/me`, () => HttpResponse.json(userResponse)),
            http.get(`${base}/providers`, () =>
                HttpResponse.json({}, { status: 401 }),
            ),
            http.get(`${base}/users/me/providers`, () =>
                HttpResponse.json(linkedResponse),
            ),
        );

        renderProfile();

        expect(await screen.findByText("Login page")).toBeInTheDocument();
        expect(localStorage.getItem("token")).toBeNull();
    });

    it("logs out", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/users/me`, () => HttpResponse.json(userResponse)),
            http.get(`${base}/providers`, () =>
                HttpResponse.json({ providers: [] }),
            ),
            http.get(`${base}/users/me/providers`, () =>
                HttpResponse.json({ providers: [] }),
            ),
        );
        const user = userEvent.setup();
        renderProfile();

        await user.click(
            await screen.findByRole("button", { name: "Log out" }),
        );

        expect(await screen.findByText("Login page")).toBeInTheDocument();
        expect(localStorage.getItem("token")).toBeNull();
    });

    it("redirects to login if the token disappears before an action", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/users/me`, () => HttpResponse.json(userResponse)),
            http.get(`${base}/providers`, () =>
                HttpResponse.json(providersResponse),
            ),
            http.get(`${base}/users/me/providers`, () =>
                HttpResponse.json(linkedResponse),
            ),
        );
        const user = userEvent.setup();
        renderProfile();
        const linkButton = await screen.findByRole("button", {
            name: "Link GitHub",
        });
        localStorage.removeItem("token");

        await user.click(linkButton);

        expect(await screen.findByText("Login page")).toBeInTheDocument();
        const unlinkButton = screen.queryByRole("button", {
            name: "Unlink Bitbucket",
        });
        expect(unlinkButton).not.toBeInTheDocument();
    });

    it("shows an administration link for administrators", async () => {
        localStorage.setItem("token", "token-1");
        server.use(
            http.get(`${base}/users/me`, () =>
                HttpResponse.json({ ...userResponse, role: "admin" }),
            ),
            http.get(`${base}/providers`, () =>
                HttpResponse.json({ providers: [] }),
            ),
            http.get(`${base}/users/me/providers`, () =>
                HttpResponse.json({ providers: [] }),
            ),
        );

        renderProfile();

        expect(
            await screen.findByRole("link", { name: "Administration" }),
        ).toHaveAttribute("href", "/admin");
    });
});
