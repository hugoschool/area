import { HttpResponse, http } from "msw";
import { server } from "~/test/server";
import { request } from "./request";

describe("request", () => {
    it("returns the mocked API response", async () => {
        server.use(
            http.get("http://localhost:8080/ping", () =>
                HttpResponse.json({ ok: true }),
            ),
        );

        await expect(
            request<{ ok: boolean }>("/ping", {}, { auth: false }),
        ).resolves.toEqual({ ok: true });
    });
});
