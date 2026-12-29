import { HttpResponse, http } from "msw";
import { server } from "~/test/server";
import {
    getLinkedProviders,
    getProviders,
    installProvider,
    linkProvider,
    ProviderError,
    unlinkProvider,
} from "./providers";

const base = "http://localhost:8080";

describe("providers API", () => {
    it("lists providers with default scopes", async () => {
        server.use(
            http.get(`${base}/providers`, () =>
                HttpResponse.json({
                    providers: [
                        {
                            id: "github",
                            name: "GitHub",
                            description: "Code host",
                            auth: "oauth2",
                            configured: true,
                            installable: true,
                            scopes: ["repo"],
                        },
                        {
                            id: "gitlab",
                            name: "GitLab",
                            description: "Code host",
                            auth: "oauth2",
                            configured: false,
                        },
                    ],
                }),
            ),
        );

        await expect(getProviders()).resolves.toEqual([
            {
                id: "github",
                name: "GitHub",
                description: "Code host",
                auth: "oauth2",
                configured: true,
                installable: true,
                scopes: ["repo"],
            },
            {
                id: "gitlab",
                name: "GitLab",
                description: "Code host",
                auth: "oauth2",
                configured: false,
                installable: false,
                scopes: [],
            },
        ]);
    });

    it("returns an empty list when providers are missing", async () => {
        server.use(http.get(`${base}/providers`, () => HttpResponse.json({})));
        await expect(getProviders()).resolves.toEqual([]);
    });

    it("throws ProviderError when listing fails", async () => {
        server.use(
            http.get(`${base}/providers`, () =>
                HttpResponse.json({}, { status: 503 }),
            ),
        );

        await expect(getProviders()).rejects.toMatchObject({
            name: "Error",
            status: 503,
            message: "provider request failed with status 503",
        });
        await expect(getProviders()).rejects.toBeInstanceOf(ProviderError);
    });

    it("lists linked providers", async () => {
        server.use(
            http.get(`${base}/users/me/providers`, ({ request }) => {
                expect(request.headers.get("Authorization")).toBe(
                    "Bearer token-2",
                );
                return HttpResponse.json({
                    providers: [
                        {
                            id: "github",
                            name: "GitHub",
                            provider_user_id: "gh-123",
                        },
                    ],
                });
            }),
        );

        await expect(getLinkedProviders("token-2")).resolves.toEqual([
            { id: "github", name: "GitHub", providerUserId: "gh-123" },
        ]);

        server.use(
            http.get(`${base}/users/me/providers`, () => HttpResponse.json({})),
        );
        await expect(getLinkedProviders("token-2")).resolves.toEqual([]);
    });

    it("maps linked provider profile metadata", async () => {
        server.use(
            http.get(`${base}/users/me/providers`, () =>
                HttpResponse.json({
                    providers: [
                        {
                            id: "github",
                            name: "GitHub",
                            provider_user_id: "123",
                            username: "octocat",
                        },
                        {
                            id: "google",
                            name: "Google",
                            provider_user_id: "sub-1",
                            email: "ada@example.com",
                        },
                    ],
                }),
            ),
        );

        await expect(getLinkedProviders("token")).resolves.toEqual([
            {
                id: "github",
                name: "GitHub",
                providerUserId: "123",
                username: "octocat",
            },
            {
                id: "google",
                name: "Google",
                providerUserId: "sub-1",
                email: "ada@example.com",
            },
        ]);
    });

    it("throws ProviderError when linked providers fail", async () => {
        server.use(
            http.get(`${base}/users/me/providers`, () =>
                HttpResponse.json({}, { status: 401 }),
            ),
        );

        await expect(getLinkedProviders("bad")).rejects.toMatchObject({
            status: 401,
        });
    });

    it("links a provider with credentials and an encoded id", async () => {
        server.use(
            http.post(
                `${base}/providers/github%20enterprise/link`,
                ({ request }) => {
                    expect(request.method).toBe("POST");
                    expect(request.headers.get("Authorization")).toBe(
                        "Bearer token-3",
                    );
                    return HttpResponse.json({
                        url: "https://example.test/oauth",
                    });
                },
            ),
        );

        await expect(
            linkProvider("token-3", "github enterprise"),
        ).resolves.toBe("https://example.test/oauth");
    });

    it("throws ProviderError when linking fails", async () => {
        server.use(
            http.post(`${base}/providers/github/link`, () =>
                HttpResponse.json({}, { status: 500 }),
            ),
        );

        await expect(linkProvider("token", "github")).rejects.toMatchObject({
            status: 500,
        });
    });

    it("installs a provider with credentials and an encoded id", async () => {
        server.use(
            http.post(
                `${base}/providers/discord%20bot/install`,
                ({ request }) => {
                    expect(request.method).toBe("POST");
                    expect(request.headers.get("Authorization")).toBe(
                        "Bearer token-5",
                    );
                    return HttpResponse.json({
                        url: "https://discord.example/install",
                    });
                },
            ),
        );

        await expect(installProvider("token-5", "discord bot")).resolves.toBe(
            "https://discord.example/install",
        );
    });

    it("throws ProviderError when installing fails", async () => {
        server.use(
            http.post(`${base}/providers/discord/install`, () =>
                HttpResponse.json({}, { status: 503 }),
            ),
        );

        await expect(installProvider("token", "discord")).rejects.toMatchObject(
            {
                status: 503,
            },
        );
    });

    it("unlinks a provider", async () => {
        server.use(
            http.delete(
                `${base}/users/me/providers/github%20enterprise`,
                ({ request }) => {
                    expect(request.method).toBe("DELETE");
                    expect(request.headers.get("Authorization")).toBe(
                        "Bearer token-4",
                    );
                    return new HttpResponse(null, { status: 204 });
                },
            ),
        );

        await expect(
            unlinkProvider("token-4", "github enterprise"),
        ).resolves.toBeUndefined();
    });

    it("throws ProviderError when unlinking fails", async () => {
        server.use(
            http.delete(`${base}/users/me/providers/github`, () =>
                HttpResponse.json({}, { status: 404 }),
            ),
        );

        await expect(unlinkProvider("token", "github")).rejects.toMatchObject({
            status: 404,
        });
    });
});
