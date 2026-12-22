import { HttpResponse, http } from "msw";
import { server } from "~/test/server";
import { ApiError, request } from "./request";

const url = "http://localhost:8080/ping";

describe("request", () => {
    it("returns the mocked API response", async () => {
        server.use(http.get(url, () => HttpResponse.json({ ok: true })));

        await expect(
            request<{ ok: boolean }>("/ping", {}, { auth: false }),
        ).resolves.toEqual({ ok: true });
    });

    it("joins the base URL and path without duplicate slashes", async () => {
        localStorage.setItem("api-url", "http://localhost:9000/api/");
        server.use(
            http.get("http://localhost:9000/api/ping", () =>
                HttpResponse.json({ ok: true }),
            ),
        );

        await expect(
            request<{ ok: boolean }>("///ping", {}, { auth: false }),
        ).resolves.toEqual({ ok: true });
    });

    it("adds authorization and JSON headers", async () => {
        localStorage.setItem("token", "secret-token");
        let receivedAuth: string | null = null;
        let receivedContentType: string | null = null;
        server.use(
            http.post(url, async ({ request: req }) => {
                receivedAuth = req.headers.get("Authorization");
                receivedContentType = req.headers.get("Content-Type");
                expect(await req.json()).toEqual({ name: "test" });
                return HttpResponse.json({ id: 1 }, { status: 201 });
            }),
        );

        await expect(
            request("/ping", {
                method: "POST",
                body: JSON.stringify({ name: "test" }),
            }),
        ).resolves.toEqual({ id: 1 });
        expect(receivedAuth).toBe("Bearer secret-token");
        expect(receivedContentType).toBe("application/json");
    });

    it("omits auth when disabled and keeps explicit content types", async () => {
        localStorage.setItem("token", "secret-token");
        let receivedAuth: string | null = "set";
        let receivedContentType: string | null = null;
        server.use(
            http.post(url, async ({ request: req }) => {
                receivedAuth = req.headers.get("Authorization");
                receivedContentType = req.headers.get("Content-Type");
                return new HttpResponse(null, { status: 204 });
            }),
        );

        await expect(
            request(
                "/ping",
                {
                    method: "POST",
                    headers: { "Content-Type": "text/plain" },
                    body: "hello",
                },
                { auth: false },
            ),
        ).resolves.toBeUndefined();
        expect(receivedAuth).toBeNull();
        expect(receivedContentType).toBe("text/plain");
    });

    it("sends no auth header when no token is stored", async () => {
        let receivedAuth: string | null = "set";
        server.use(
            http.get(url, ({ request: req }) => {
                receivedAuth = req.headers.get("Authorization");
                return HttpResponse.json({ ok: true });
            }),
        );

        await request("/ping");
        expect(receivedAuth).toBeNull();
    });

    it("returns undefined for empty or non-JSON success bodies", async () => {
        server.use(
            http.get(url, () => new HttpResponse(null, { status: 204 })),
        );
        await expect(request("/ping")).resolves.toBeUndefined();

        server.use(http.get(url, () => new HttpResponse("", { status: 200 })));
        await expect(request("/ping")).resolves.toBeUndefined();

        server.use(
            http.get(url, () => new HttpResponse("not json", { status: 200 })),
        );
        await expect(request("/ping")).resolves.toBeUndefined();
    });

    it("throws ApiError with server message and details", async () => {
        server.use(
            http.get(url, () =>
                HttpResponse.json(
                    {
                        error: "Validation failed",
                        details: ["first", 42, "second", null],
                    },
                    { status: 400 },
                ),
            ),
        );

        const error = await request("/ping").catch((err: unknown) => err);
        expect(error).toBeInstanceOf(ApiError);
        expect(error).toMatchObject({
            status: 400,
            message: "Validation failed",
            details: ["first", "second"],
            name: "ApiError",
        });
    });

    it("falls back to status text when the error body is not usable", async () => {
        server.use(
            http.get(
                url,
                () => new HttpResponse("plain failure", { status: 502 }),
            ),
        );

        const error = await request("/ping").catch((err: unknown) => err);
        expect(error).toBeInstanceOf(ApiError);
        expect(error).toMatchObject({
            status: 502,
            message: "Bad Gateway",
            details: [],
        });
        expect(new ApiError(503)).toMatchObject({
            status: 503,
            message: "request failed with status 503",
            details: [],
        });
    });

    it("uses custom status text when the error body is empty", async () => {
        server.use(
            http.get(
                url,
                () =>
                    new HttpResponse(null, {
                        status: 599,
                        statusText: "Custom failure",
                    }),
            ),
        );

        const error = await request("/ping").catch((err: unknown) => err);
        expect(error).toBeInstanceOf(ApiError);
        expect((error as ApiError).message).toBe("Custom failure");
        expect((error as ApiError).status).toBe(599);
    });
});
