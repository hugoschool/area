import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router";
import DashboardShell from "./DashboardShell";

function renderDashboard(path = "/profile") {
    return render(
        <MemoryRouter initialEntries={[path]}>
            <Routes>
                <Route
                    path="/profile"
                    element={
                        <DashboardShell activeTab="account">
                            <div>Account content</div>
                        </DashboardShell>
                    }
                />
                <Route
                    path="/profile/workflow"
                    element={
                        <DashboardShell activeTab="workflows">
                            <div>Workflows content</div>
                        </DashboardShell>
                    }
                />
            </Routes>
        </MemoryRouter>,
    );
}

describe("DashboardShell", () => {
    it("renders accessible tabs and switches between them", async () => {
        const user = userEvent.setup();
        renderDashboard();

        const accountTab = screen.getByRole("tab", { name: "Account" });
        const workflowsTab = screen.getByRole("tab", { name: "Workflows" });
        expect(accountTab).toHaveAttribute("aria-selected", "true");
        expect(workflowsTab).toHaveAttribute("aria-selected", "false");
        expect(screen.getByRole("tabpanel")).toHaveTextContent(
            "Account content",
        );
        expect(
            screen.getByRole("link", { name: "Skip to content" }),
        ).toHaveAttribute("href", "#main-content");

        await user.click(workflowsTab);

        expect(
            await screen.findByText("Workflows content"),
        ).toBeInTheDocument();
        expect(screen.getByRole("tab", { name: "Workflows" })).toHaveAttribute(
            "aria-selected",
            "true",
        );
    });

    it("supports arrow key navigation between tabs", async () => {
        const user = userEvent.setup();
        renderDashboard();

        const accountTab = screen.getByRole("tab", { name: "Account" });
        accountTab.focus();
        await user.keyboard("{ArrowRight}");

        expect(
            await screen.findByText("Workflows content"),
        ).toBeInTheDocument();
        expect(screen.getByRole("tab", { name: "Workflows" })).toHaveFocus();
    });
});
