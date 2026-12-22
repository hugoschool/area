import { HttpResponse, http } from "msw";
import { server } from "~/test/server";
import { AuthError, loginRequest, registerRequest } from "./auth";

const loginUrl = "http://localhost:8080/login";
const registerUrl = "http://localhost:8080/register";

describe("auth API", () => {
    it("logs in with username and password", async () => {
        server.use(
            http.post(loginUrl, async ({ request }) => {
                expect(await request.json()).toEqual({
                    username: "alice",
                    password: "secret",
                });
                return HttpResponse.json({ token: "login-token" });
            }),
        );

        await expect(loginRequest("alice", "secret")).resolves.toEqual({
            token: "login-token",
        });
    });

    it("registers a new user", async () => {
        server.use(
            http.post(registerUrl, async ({ request }) => {
                expect(await request.json()).toEqual({
                    username: "bob",
                    password: "hunter2",
                });
                return HttpResponse.json(
                    { token: "register-token" },
                    { status: 201 },
                );
            }),
        );

        await expect(registerRequest("bob", "hunter2")).resolves.toEqual({
            token: "register-token",
        });
    });

    it("throws AuthError with the response status", async () => {
        server.use(
            http.post(loginUrl, () => HttpResponse.json({}, { status: 401 })),
            http.post(registerUrl, () =>
                HttpResponse.json({}, { status: 409 }),
            ),
        );

        const loginError = await loginRequest("alice", "wrong").catch(
            (error: unknown) => error,
        );
        expect(loginError).toBeInstanceOf(AuthError);
        expect(loginError).toMatchObject({ status: 401 });

        const registerError = await registerRequest("alice", "secret").catch(
            (error: unknown) => error,
        );
        expect(registerError).toBeInstanceOf(AuthError);
        expect(registerError).toMatchObject({ status: 409 });
    });
});
