import { render, screen } from "@testing-library/react";
import { HttpResponse, http } from "msw";
import { StrictMode } from "react";
import { MemoryRouter, Route, Routes } from "react-router";
import { server } from "~/test/server";
import AuthCallbackPage from "./auth-callback";

function renderCallback(path = "/auth/callback?code=one-time") {
    return render(
        <StrictMode>
            <MemoryRouter initialEntries={[path]}>
                <Routes>
                    <Route
                        path="/auth/callback"
                        element={<AuthCallbackPage />}
                    />
                    <Route path="/profile" element={<div>Profile page</div>} />
                </Routes>
            </MemoryRouter>
        </StrictMode>,
    );
}

describe("AuthCallbackPage", () => {
    it("exchanges the code once, stores the token and goes to the profile", async () => {
        let exchangeCalls = 0;
        server.use(
            http.post(
                "http://localhost:8080/auth/exchange",
                async ({ request }) => {
                    exchangeCalls += 1;
                    expect(await request.json()).toEqual({ code: "one-time" });
                    return HttpResponse.json({ token: "external-token" });
                },
            ),
        );
        renderCallback();

        expect(await screen.findByText("Profile page")).toBeInTheDocument();
        expect(exchangeCalls).toBe(1);
        expect(localStorage.getItem("token")).toBe("external-token");
    });

    it("shows an error when the code is missing", async () => {
        renderCallback("/auth/callback");

        expect(await screen.findByRole("alert")).toHaveTextContent(
            "Could not complete sign-in, try again.",
        );
        expect(
            screen.getByRole("link", { name: "Back to sign in" }),
        ).toHaveAttribute("href", "/login");
    });

    it("shows an error when the exchange fails", async () => {
        server.use(
            http.post("http://localhost:8080/auth/exchange", () =>
                HttpResponse.json({ error: "invalid" }, { status: 400 }),
            ),
        );
        renderCallback();

        expect(await screen.findByRole("alert")).toHaveTextContent(
            "Could not complete sign-in, try again.",
        );
        expect(localStorage.getItem("token")).toBeNull();
    });
});
