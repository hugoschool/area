import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router";
import BackendSettings from "./BackendSettings";

function renderSettings() {
    return render(
        <MemoryRouter initialEntries={["/settings"]}>
            <Routes>
                <Route path="/settings" element={<BackendSettings />} />
                <Route path="/login" element={<div>Login page</div>} />
            </Routes>
        </MemoryRouter>,
    );
}

describe("BackendSettings", () => {
    it("saves a normalized backend URL", async () => {
        const user = userEvent.setup();
        renderSettings();
        const input = screen.getByLabelText("Backend URL");
        expect(input).toHaveValue("http://localhost:8080");

        await user.clear(input);
        await user.type(input, "api.example.test/base/");
        await user.click(screen.getByRole("button", { name: "Save" }));

        expect(input).toHaveValue("http://api.example.test/base");
        expect(localStorage.getItem("api-url")).toBe(
            "http://api.example.test/base",
        );
        expect(screen.getByRole("status")).toHaveTextContent(
            "Backend URL saved.",
        );
        expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    });

    it("shows an error for an invalid URL", async () => {
        const user = userEvent.setup();
        renderSettings();
        const input = screen.getByLabelText("Backend URL");

        await user.clear(input);
        await user.type(input, "ftp://example.test");
        await user.click(screen.getByRole("button", { name: "Save" }));

        expect(screen.getByRole("alert")).toHaveTextContent(
            "Enter a valid http(s) URL.",
        );
        expect(screen.queryByRole("status")).not.toBeInTheDocument();
        expect(localStorage.getItem("api-url")).toBeNull();
    });

    it("signs out when the backend URL changes", async () => {
        localStorage.setItem("token", "token-1");
        const user = userEvent.setup();
        renderSettings();
        const input = screen.getByLabelText("Backend URL");

        await user.clear(input);
        await user.type(input, "http://new.example.test");
        await user.click(screen.getByRole("button", { name: "Save" }));

        expect(localStorage.getItem("token")).toBeNull();
        expect(await screen.findByText("Login page")).toBeInTheDocument();
    });

    it("keeps the token when saving the same URL", async () => {
        localStorage.setItem("token", "token-1");
        const user = userEvent.setup();
        renderSettings();

        await user.click(screen.getByRole("button", { name: "Save" }));

        expect(localStorage.getItem("token")).toBe("token-1");
        expect(screen.queryByText("Login page")).not.toBeInTheDocument();
    });

    it("resets to the default URL and signs out if it changed", async () => {
        localStorage.setItem("token", "token-1");
        localStorage.setItem("api-url", "https://custom.example.test");
        const user = userEvent.setup();
        renderSettings();

        expect(screen.getByLabelText("Backend URL")).toHaveValue(
            "https://custom.example.test",
        );
        await user.click(
            screen.getByRole("button", { name: "Reset to default" }),
        );

        expect(localStorage.getItem("api-url")).toBeNull();
        expect(localStorage.getItem("token")).toBeNull();
        expect(await screen.findByText("Login page")).toBeInTheDocument();
    });

    it("resets to the default URL without signing out when already signed out", async () => {
        localStorage.setItem("api-url", "https://custom.example.test");
        const user = userEvent.setup();
        renderSettings();

        await user.click(
            screen.getByRole("button", { name: "Reset to default" }),
        );

        expect(localStorage.getItem("api-url")).toBeNull();
        expect(screen.getByLabelText("Backend URL")).toHaveValue(
            "http://localhost:8080",
        );
        expect(screen.getByRole("status")).toHaveTextContent(
            "Backend URL saved.",
        );
        expect(screen.queryByText("Login page")).not.toBeInTheDocument();
    });
});
