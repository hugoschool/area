import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { MemoryRouter, Route, Routes } from "react-router";
import { server } from "~/test/server";
import Register from "./Register";

function renderRegister() {
    return render(
        <MemoryRouter initialEntries={["/register"]}>
            <Routes>
                <Route path="/register" element={<Register />} />
                <Route path="/profile" element={<div>Profile page</div>} />
            </Routes>
        </MemoryRouter>,
    );
}

async function fillForm(password = "secret", confirm = "secret") {
    const user = userEvent.setup();
    await user.type(screen.getByLabelText("Username"), "alice");
    await user.type(screen.getByLabelText(/^Password/), password);
    await user.type(screen.getByLabelText("Confirm password"), confirm);
    return user;
}

describe("Register", () => {
    it("rejects mismatched passwords without sending a request", async () => {
        renderRegister();
        const user = await fillForm("secret", "different");

        await user.click(screen.getByRole("button", { name: "Sign up" }));

        expect(screen.getByRole("alert")).toHaveTextContent(
            "Passwords do not match.",
        );
        expect(localStorage.getItem("token")).toBeNull();
    });

    it("registers, stores the token and navigates to the profile", async () => {
        server.use(
            http.post("http://localhost:8080/register", async ({ request }) => {
                expect(await request.json()).toEqual({
                    username: "alice",
                    password: "secret",
                });
                return HttpResponse.json(
                    { token: "new-token" },
                    { status: 201 },
                );
            }),
        );
        renderRegister();
        const user = await fillForm();

        await user.click(screen.getByRole("button", { name: "Sign up" }));

        expect(await screen.findByText("Profile page")).toBeInTheDocument();
        expect(localStorage.getItem("token")).toBe("new-token");
    });

    it("shows a taken username error on 409", async () => {
        server.use(
            http.post("http://localhost:8080/register", () =>
                HttpResponse.json({ error: "conflict" }, { status: 409 }),
            ),
        );
        renderRegister();
        const user = await fillForm();

        await user.click(screen.getByRole("button", { name: "Sign up" }));

        expect(await screen.findByRole("alert")).toHaveTextContent(
            "This username is already taken.",
        );
    });

    it("shows a generic error for other failures", async () => {
        server.use(
            http.post("http://localhost:8080/register", () =>
                HttpResponse.json({ error: "down" }, { status: 500 }),
            ),
        );
        renderRegister();
        const user = await fillForm();

        await user.click(screen.getByRole("button", { name: "Sign up" }));

        expect(await screen.findByRole("alert")).toHaveTextContent(
            "Could not reach the server, try again.",
        );
        expect(screen.getByRole("button", { name: "Sign up" })).toBeEnabled();
    });
});
