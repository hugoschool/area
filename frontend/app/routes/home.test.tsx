import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router";
import Home, { meta } from "./home";

function renderHome() {
    return render(
        <MemoryRouter initialEntries={["/"]}>
            <Routes>
                <Route path="/" element={<Home />} />
                <Route path="/login" element={<div>Login page</div>} />
            </Routes>
        </MemoryRouter>,
    );
}

describe("Home route", () => {
    it("exposes page metadata", () => {
        expect(meta()).toEqual([
            { title: "AREA" },
            { name: "description", content: "Welcome to the AREA project" },
        ]);
    });

    it("shows login and register links when signed out", () => {
        renderHome();

        expect(
            screen.getByRole("heading", { level: 1, name: "AREA" }),
        ).toBeInTheDocument();
        expect(
            screen.getByText(
                "An action & reaction platform similar to IFTTT / Zapier / n8n.",
            ),
        ).toBeInTheDocument();
        expect(screen.getByRole("link", { name: "Sign up" })).toHaveAttribute(
            "href",
            "/register",
        );
        expect(screen.getByRole("link", { name: "Sign in" })).toHaveAttribute(
            "href",
            "/login",
        );
        expect(screen.getByRole("link", { name: "Settings" })).toHaveAttribute(
            "href",
            "/settings",
        );
        expect(
            screen.queryByRole("button", { name: "Log out" }),
        ).not.toBeInTheDocument();
    });

    it("shows app links when signed in and logs out", async () => {
        localStorage.setItem("token", "token-1");
        const user = userEvent.setup();
        renderHome();

        expect(
            await screen.findByRole("link", { name: "Build" }),
        ).toHaveAttribute("href", "/build");
        expect(screen.getByRole("link", { name: "Profile" })).toHaveAttribute(
            "href",
            "/profile",
        );
        expect(
            screen.queryByRole("link", { name: "Login" }),
        ).not.toBeInTheDocument();

        await user.click(screen.getByRole("button", { name: "Log out" }));

        expect(localStorage.getItem("token")).toBeNull();
        expect(await screen.findByText("Login page")).toBeInTheDocument();
    });
});
