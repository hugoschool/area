import { render, screen } from "@testing-library/react";
import type { ReactNode } from "react";
import { MemoryRouter } from "react-router";
import AdminPage, { meta as adminMeta } from "./admin";
import AdminRunPage, { meta as adminRunMeta } from "./admin-run";
import AdminUserPage, { meta as adminUserMeta } from "./admin-user";
import AdminWorkflowPage, { meta as adminWorkflowMeta } from "./admin-workflow";
import LoginPage from "./login";
import ProfilePage, { meta as profileMeta } from "./profile";
import WorkflowsPage, { meta as workflowsMeta } from "./profile-workflow";
import WorkflowDetailPage, {
    meta as workflowDetailMeta,
} from "./profile-workflow-detail";
import RegisterPage from "./register";
import SettingsPage, { meta as settingsMeta } from "./settings";

vi.mock("~/components/Login", () => ({
    default: () => <div>Login widget</div>,
}));
vi.mock("~/components/Register", () => ({
    default: () => <div>Register widget</div>,
}));
vi.mock("~/components/Profile", () => ({
    default: () => <div>Profile widget</div>,
}));
vi.mock("~/components/Workflows", () => ({
    default: () => <div>Workflows widget</div>,
}));
vi.mock("~/components/WorkflowDetail", () => ({
    default: () => <div>Workflow detail widget</div>,
}));
vi.mock("~/components/BackendSettings", () => ({
    default: () => <div>Backend settings widget</div>,
}));
vi.mock("~/components/LanguageSwitcher", () => ({
    default: () => <div>Language switcher widget</div>,
}));
vi.mock("~/components/admin/AdminGuard", () => ({
    default: ({ children }: { children: ReactNode }) => <>{children}</>,
}));
vi.mock("~/components/admin/AdminDashboard", () => ({
    default: () => <div>Admin dashboard widget</div>,
}));
vi.mock("~/components/admin/AdminUserDetail", () => ({
    default: () => <div>Admin user widget</div>,
}));
vi.mock("~/components/admin/AdminWorkflowDetail", () => ({
    default: () => <div>Admin workflow widget</div>,
}));
vi.mock("~/components/admin/AdminRunDetail", () => ({
    default: () => <div>Admin run widget</div>,
}));

function renderPage(page: ReactNode) {
    return render(<MemoryRouter>{page}</MemoryRouter>);
}

describe("route wrappers", () => {
    it("renders the login page", () => {
        renderPage(<LoginPage />);

        expect(
            screen.getByRole("heading", { name: "AREA" }),
        ).toBeInTheDocument();
        expect(screen.getByText("Login widget")).toBeInTheDocument();
        expect(
            screen.getByRole("link", { name: "No account yet? Sign up" }),
        ).toHaveAttribute("href", "/register");
        expect(screen.getByRole("link", { name: "Settings" })).toHaveAttribute(
            "href",
            "/settings",
        );
    });

    it("renders the register page", () => {
        renderPage(<RegisterPage />);

        expect(screen.getByText("Register widget")).toBeInTheDocument();
        expect(
            screen.getByRole("link", {
                name: "Already have an account? Sign in",
            }),
        ).toHaveAttribute("href", "/login");
        expect(screen.getByRole("link", { name: "Settings" })).toHaveAttribute(
            "href",
            "/settings",
        );
    });

    it("renders the profile page and metadata", () => {
        renderPage(<ProfilePage />);

        expect(screen.getByText("Profile widget")).toBeInTheDocument();
        expect(
            screen.getByRole("link", { name: "Back to home" }),
        ).toHaveAttribute("href", "/");
        expect(profileMeta()).toEqual([
            { title: "AREA | Profile" },
            { name: "description", content: "Your AREA profile" },
        ]);
    });

    it("renders the workflows page and metadata", () => {
        renderPage(<WorkflowsPage />);

        expect(screen.getByText("Workflows widget")).toBeInTheDocument();
        expect(
            screen.getByRole("link", { name: "Back to profile" }),
        ).toHaveAttribute("href", "/profile");
        expect(workflowsMeta()).toEqual([
            { title: "AREA | Workflows" },
            { name: "description", content: "Your AREA workflows" },
        ]);
    });

    it("renders the workflow detail page and metadata", () => {
        renderPage(<WorkflowDetailPage />);

        expect(screen.getByText("Workflow detail widget")).toBeInTheDocument();
        expect(
            screen.getByRole("link", { name: "Back to workflows" }),
        ).toHaveAttribute("href", "/profile/workflow");
        expect(workflowDetailMeta()).toEqual([
            { title: "AREA | Workflow" },
            { name: "description", content: "Workflow details and logs" },
        ]);
    });

    it("renders the settings page and metadata", () => {
        renderPage(<SettingsPage />);

        expect(screen.getByText("Backend settings widget")).toBeInTheDocument();
        expect(
            screen.getByText("Language switcher widget"),
        ).toBeInTheDocument();
        expect(
            screen.getByRole("link", { name: "Back to home" }),
        ).toHaveAttribute("href", "/");
        expect(settingsMeta()).toEqual([
            { title: "AREA | Settings" },
            { name: "description", content: "Configure the AREA backend" },
        ]);
    });

    it("renders the administration pages and metadata", () => {
        renderPage(<AdminPage />);
        expect(screen.getByText("Admin dashboard widget")).toBeInTheDocument();
        expect(
            screen.getByRole("link", { name: "Back to profile" }),
        ).toHaveAttribute("href", "/profile");
        expect(adminMeta()).toEqual([
            { title: "AREA | Administration" },
            { name: "description", content: "Administration area" },
        ]);
    });

    it("renders the admin user page and metadata", () => {
        renderPage(<AdminUserPage />);
        expect(screen.getByText("Admin user widget")).toBeInTheDocument();
        expect(adminUserMeta()[0]).toEqual({
            title: "AREA | Administration",
        });
    });

    it("renders the admin workflow and run pages", () => {
        renderPage(<AdminWorkflowPage />);
        expect(screen.getByText("Admin workflow widget")).toBeInTheDocument();
        expect(adminWorkflowMeta()[0]).toEqual({
            title: "AREA | Administration",
        });
        renderPage(<AdminRunPage />);
        expect(screen.getByText("Admin run widget")).toBeInTheDocument();
        expect(adminRunMeta()[0]).toEqual({
            title: "AREA | Administration",
        });
    });
});
