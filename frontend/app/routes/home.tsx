import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router";

export function meta() {
    return [
        { title: "AREA" },
        { name: "description", content: "Welcome to the AREA project" },
    ];
}

export default function Home() {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const [loggedIn, setLoggedIn] = useState(false);

    useEffect(() => {
        setLoggedIn(localStorage.getItem("token") !== null);
    }, []);

    function handleLogout() {
        localStorage.removeItem("token");
        setLoggedIn(false);
        navigate("/login", { replace: true });
    }

    return (
        <main className="min-h-screen flex flex-col items-center justify-center gap-8 p-4">
            <div className="text-center">
                <h1 className="font-bold text-6xl">AREA</h1>
                <h2 className="text-neutral-500">{t("description")}</h2>
            </div>
            {loggedIn ? (
                <div className="flex flex-row items-center gap-7">
                    <Link to="/build">{t("build.title")}</Link>
                    <Link to="/profile">{t("profile.title")}</Link>
                    <button
                        type="button"
                        onClick={handleLogout}
                        className="text-sm text-neutral-500 underline hover:text-neutral-900 dark:hover:text-white"
                    >
                        {t("home.logout")}
                    </button>
                </div>
            ) : (
                <div className="flex flex-row gap-7">
                    <Link to="/register">{t("register.title")}</Link>
                    <Link to="/login">{t("login.title")}</Link>
                </div>
            )}
            <Link
                className="text-sm text-neutral-500 underline hover:text-neutral-900 dark:hover:text-white"
                to="/settings"
            >
                {t("settings.link")}
            </Link>
        </main>
    );
}
