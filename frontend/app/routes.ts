import { index, type RouteConfig, route } from "@react-router/dev/routes";

export default [
    index("routes/home.tsx"),
    route("/register", "routes/register.tsx"),
    route("/login", "routes/login.tsx"),
    route("/auth/callback", "routes/auth-callback.tsx"),
    route("/profile", "routes/profile.tsx"),
    route("/profile/workflow", "routes/profile-workflow.tsx"),
    route("/profile/workflows/:id", "routes/profile-workflow-detail.tsx"),
    route("/settings", "routes/settings.tsx"),
    route("/build", "routes/build.tsx"),
    route("/admin", "routes/admin.tsx"),
    route("/admin/users/:id", "routes/admin-user.tsx"),
    route(
        "/admin/users/:id/workflows/:workflowId",
        "routes/admin-workflow.tsx",
    ),
    route(
        "/admin/users/:id/workflows/:workflowId/runs/:runId",
        "routes/admin-run.tsx",
    ),
] satisfies RouteConfig;
