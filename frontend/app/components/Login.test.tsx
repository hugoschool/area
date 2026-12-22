import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { MemoryRouter, Route, Routes } from "react-router";
import { server } from "~/test/server";
import Login from "./Login";

function renderLogin() {
    return render(
        <MemoryRouter initialEntries={["/login"]}>
            <Routes>
                <Route path="/login" element={<Login />} />
                <Route path="/profile" element={<div>Profile page</div>} />
            </Routes>
        </MemoryRouter>,
    );
}

async function fillCredentials() {
    const user = userEvent.setup();
    await user.type(screen.getByLabelText("Username"), "alice");
    await user.type(screen.getByLabelText("Password"), "secret");
    return user;
}

describe("Login", () => {
    it("authenticates, stores the token and navigates to the profile", async () => {
        server.use(
            http.post("http://localhost:8080/login", async ({ request }) => {
                expect(await request.json()).toEqual({
                    username: "alice",
                    password: "secret",
                });
                return HttpResponse.json({ token: "token-abc" });
            }),
        );
        renderLogin();
        const user = await fillCredentials();

        await user.click(screen.getByRole("button", { name: "Sign in" }));

        expect(await screen.findByText("Profile page")).toBeInTheDocument();
        expect(localStorage.getItem("token")).toBe("token-abc");
    });

    it("shows an invalid credentials error on 401", async () => {
        server.use(
            http.post("http://localhost:8080/login", () =>
                HttpResponse.json({ error: "unauthorized" }, { status: 401 }),
            ),
        );
        renderLogin();
        const user = await fillCredentials();

        await user.click(screen.getByRole("button", { name: "Sign in" }));

        expect(await screen.findByRole("alert")).toHaveTextContent(
            "Wrong username or password.",
        );
        expect(localStorage.getItem("token")).toBeNull();
    });

    it("shows a generic error for other failures and re-enables submit", async () => {
        server.use(
            http.post("http://localhost:8080/login", () =>
                HttpResponse.json({ error: "down" }, { status: 500 }),
            ),
        );
        renderLogin();
        const user = await fillCredentials();

        await user.click(screen.getByRole("button", { name: "Sign in" }));

        expect(await screen.findByRole("alert")).toHaveTextContent(
            "Could not reach the server, try again.",
        );
        expect(screen.getByRole("button", { name: "Sign in" })).toBeEnabled();
    });
});
