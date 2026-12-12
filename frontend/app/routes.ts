import { index, type RouteConfig, route } from "@react-router/dev/routes";

export default [
    index("routes/home.tsx"),
    route("/register", "routes/register.tsx"),
    route("/login", "routes/login.tsx"),
    route("/profile", "routes/profile.tsx"),
    route("/settings", "routes/settings.tsx"),
] satisfies RouteConfig;
