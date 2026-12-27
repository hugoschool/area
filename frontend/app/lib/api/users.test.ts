import { HttpResponse, http } from "msw";
import { server } from "~/test/server";
import { getCurrentUser, UserError } from "./users";

const meUrl = "http://localhost:8080/users/me";

describe("users API", () => {
    it("fetches and maps the current user", async () => {
        server.use(
            http.get(meUrl, ({ request }) => {
                expect(request.headers.get("Authorization")).toBe(
                    "Bearer token-1",
                );
                return HttpResponse.json({
                    id: 7,
                    username: "alice",
                    created_at: "2024-05-06T12:30:00Z",
                });
            }),
        );

        const user = await getCurrentUser("token-1");
        expect(user).toEqual({
            id: 7,
            username: "alice",
            createdAt: new Date("2024-05-06T12:30:00Z"),
        });
        expect(user.createdAt).toBeInstanceOf(Date);
    });

    it("throws UserError when the request fails", async () => {
        server.use(
            http.get(meUrl, () => HttpResponse.json({}, { status: 401 })),
        );

        const error = await getCurrentUser("bad").catch((err: unknown) => err);
        expect(error).toBeInstanceOf(UserError);
        expect(error).toMatchObject({ status: 401 });
    });

    it("maps the administrator role when present", async () => {
        server.use(
            http.get(meUrl, () =>
                HttpResponse.json({
                    id: 1,
                    username: "root",
                    role: "admin",
                    created_at: "2024-05-06T12:30:00Z",
                }),
            ),
        );

        const user = await getCurrentUser("token-1");
        expect(user).toEqual({
            id: 1,
            username: "root",
            role: "admin",
            createdAt: new Date("2024-05-06T12:30:00Z"),
        });
    });
});
