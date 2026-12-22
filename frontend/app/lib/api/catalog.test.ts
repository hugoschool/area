import { HttpResponse, http } from "msw";
import { server } from "~/test/server";

const catalogUrl = "http://localhost:8080/catalog";

const rawCatalog = {
    version: 3,
    services: [
        {
            id: "github",
            name: "GitHub",
            description: "Code host",
            auth: "oauth2",
            configured: true,
            actions: [
                {
                    service: "github",
                    name: "star",
                    display_name: "Star repo",
                    description: "Stars a repository",
                    params: [
                        {
                            key: "repo",
                            label: "Repository",
                            type: "string",
                            required: true,
                            default: "a/b",
                            min: 1,
                            max: 5,
                            options: [{ value: "a/b", label: "A/B" }],
                            description: "Repository name",
                            secret: false,
                        },
                    ],
                    publishes: [
                        {
                            key: "result",
                            label: "Result",
                            type: "object",
                            description: "Result payload",
                        },
                    ],
                    requires_account: true,
                    trigger: "webhook",
                },
            ],
            reactions: [
                {
                    service: "github",
                    name: "comment",
                    display_name: "Comment",
                },
            ],
        },
        {
            id: "timer",
            name: "Timer",
            description: "Timed",
            auth: "none",
            configured: false,
        },
    ],
    conditions: [
        {
            service: "core",
            name: "equals",
            display_name: "Equals",
        },
    ],
};

describe("catalog API", () => {
    beforeEach(() => {
        vi.resetModules();
        localStorage.clear();
    });

    it("maps raw catalog data and caches it in memory and storage", async () => {
        let calls = 0;
        server.use(
            http.get(catalogUrl, () => {
                calls += 1;
                return HttpResponse.json(rawCatalog);
            }),
        );

        const { getCatalog } = await import("./catalog");
        const catalog = await getCatalog();

        expect(catalog).toEqual({
            version: 3,
            services: [
                {
                    id: "github",
                    name: "GitHub",
                    description: "Code host",
                    auth: "oauth2",
                    configured: true,
                    actions: [
                        {
                            kind: "action",
                            service: "github",
                            name: "star",
                            displayName: "Star repo",
                            description: "Stars a repository",
                            params: [
                                {
                                    key: "repo",
                                    label: "Repository",
                                    type: "string",
                                    required: true,
                                    default: "a/b",
                                    min: 1,
                                    max: 5,
                                    options: [{ value: "a/b", label: "A/B" }],
                                    description: "Repository name",
                                    secret: false,
                                },
                            ],
                            publishes: [
                                {
                                    key: "result",
                                    label: "Result",
                                    type: "object",
                                    description: "Result payload",
                                },
                            ],
                            requiresAccount: true,
                            trigger: "webhook",
                        },
                    ],
                    reactions: [
                        {
                            kind: "reaction",
                            service: "github",
                            name: "comment",
                            displayName: "Comment",
                            description: undefined,
                            params: [],
                            publishes: [],
                            requiresAccount: undefined,
                            trigger: undefined,
                        },
                    ],
                },
                {
                    id: "timer",
                    name: "Timer",
                    description: "Timed",
                    auth: "none",
                    configured: false,
                    actions: [],
                    reactions: [],
                },
            ],
            conditions: [
                {
                    kind: "condition",
                    service: "core",
                    name: "equals",
                    displayName: "Equals",
                    description: undefined,
                    params: [],
                    publishes: [],
                    requiresAccount: undefined,
                    trigger: undefined,
                },
            ],
        });
        expect(calls).toBe(1);
        expect(
            JSON.parse(localStorage.getItem("area.catalog") ?? "null"),
        ).toEqual({
            schema: 1,
            catalog,
        });

        const cached = await getCatalog();
        expect(cached).toBe(catalog);
        expect(calls).toBe(1);

        const forced = await getCatalog(true);
        expect(forced).toEqual(catalog);
        expect(calls).toBe(2);
    });

    it("applies empty defaults when collections are missing", async () => {
        server.use(
            http.get(catalogUrl, () => HttpResponse.json({ version: 1 })),
        );
        const { getCatalog } = await import("./catalog");

        await expect(getCatalog()).resolves.toEqual({
            version: 1,
            services: [],
            conditions: [],
        });
    });

    it("falls back to the local storage cache when refresh fails", async () => {
        server.use(http.get(catalogUrl, () => HttpResponse.json(rawCatalog)));
        const firstModule = await import("./catalog");
        const cachedCatalog = await firstModule.getCatalog();

        vi.resetModules();
        server.use(
            http.get(catalogUrl, () =>
                HttpResponse.json({ error: "down" }, { status: 503 }),
            ),
        );
        const { getCatalog } = await import("./catalog");

        await expect(getCatalog()).resolves.toEqual(cachedCatalog);
    });

    it("removes invalid cached data and rethrows fetch errors", async () => {
        localStorage.setItem("area.catalog", "not valid json");
        server.use(
            http.get(catalogUrl, () =>
                HttpResponse.json({ error: "down" }, { status: 503 }),
            ),
        );
        const { getCatalog } = await import("./catalog");

        await expect(getCatalog()).rejects.toMatchObject({ status: 503 });
        expect(localStorage.getItem("area.catalog")).toBeNull();

        localStorage.setItem(
            "area.catalog",
            JSON.stringify({
                schema: 99,
                catalog: { version: 1, services: [], conditions: [] },
            }),
        );
        await expect(getCatalog()).rejects.toMatchObject({ status: 503 });
        expect(localStorage.getItem("area.catalog")).toBeNull();
    });

    it("deduplicates concurrent catalog requests", async () => {
        let calls = 0;
        let resolveResponse!: () => void;
        const responsePromise = new Promise<void>((resolve) => {
            resolveResponse = resolve;
        });
        server.use(
            http.get(catalogUrl, async () => {
                calls += 1;
                await responsePromise;
                return HttpResponse.json(rawCatalog);
            }),
        );
        const { getCatalog } = await import("./catalog");

        const first = getCatalog();
        const second = getCatalog();
        await vi.waitFor(() => expect(calls).toBe(1));
        resolveResponse();

        const [left, right] = await Promise.all([first, second]);
        expect(left).toBe(right);
        expect(left.version).toBe(3);
    });

    it("works when localStorage is unavailable", async () => {
        server.use(http.get(catalogUrl, () => HttpResponse.json(rawCatalog)));
        const { getCatalog } = await import("./catalog");
        vi.stubGlobal("window", undefined);
        vi.stubGlobal("localStorage", undefined);
        try {
            await expect(getCatalog()).resolves.toMatchObject({ version: 3 });
        } finally {
            vi.unstubAllGlobals();
        }
    });

    it("ignores corrupted local storage when storage is unavailable", async () => {
        server.use(
            http.get(catalogUrl, () =>
                HttpResponse.json({ error: "down" }, { status: 500 }),
            ),
        );
        const { getCatalog } = await import("./catalog");
        vi.stubGlobal("window", undefined);
        vi.stubGlobal("localStorage", undefined);
        try {
            await expect(getCatalog()).rejects.toMatchObject({ status: 500 });
        } finally {
            vi.unstubAllGlobals();
        }
    });

    it("falls back to memory when a forced refresh fails", async () => {
        server.use(http.get(catalogUrl, () => HttpResponse.json(rawCatalog)));
        const { getCatalog } = await import("./catalog");
        const catalog = await getCatalog();

        server.use(
            http.get(catalogUrl, () =>
                HttpResponse.json({ error: "down" }, { status: 500 }),
            ),
        );
        const cached = await getCatalog(true);
        expect(cached).toBe(catalog);
    });
});
