import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router";

export function meta() {
    return [
        { title: "AREA" },
        { name: "description", content: "Welcome to the AREA project" },
    ];
}

const primaryLinkClass =
    "inline-flex min-h-11 items-center justify-center rounded-lg bg-neutral-900 px-5 py-2.5 text-sm font-medium text-white hover:bg-neutral-700 dark:bg-white dark:text-neutral-900 dark:hover:bg-neutral-200";

const secondaryLinkClass =
    "inline-flex min-h-11 items-center justify-center rounded-lg border border-neutral-300 px-5 py-2.5 text-sm font-medium hover:bg-neutral-100 dark:border-neutral-700 dark:hover:bg-neutral-800";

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
        <main className="flex min-h-dvh flex-col">
            <div className="mx-auto flex w-full max-w-4xl flex-1 flex-col px-4 py-5 sm:px-6">
                <header className="flex items-center justify-between gap-4">
                    <span className="text-lg font-semibold tracking-tight">
                        AREA
                    </span>
                    <Link
                        to="/settings"
                        className="text-sm text-neutral-500 underline underline-offset-4 hover:text-neutral-900 dark:hover:text-white"
                    >
                        {t("settings.link")}
                    </Link>
                </header>
                <section className="flex flex-1 flex-col items-center justify-center gap-7 py-12 text-center">
                    <div className="flex flex-col gap-3">
                        <h1 className="text-4xl font-semibold tracking-tight sm:text-5xl">
                            AREA
                        </h1>
                        <p className="mx-auto max-w-md text-sm text-neutral-500 sm:text-base">
                            {t("description")}
                        </p>
                    </div>
                    {loggedIn ? (
                        <div className="flex w-full max-w-xs flex-col gap-3 sm:w-auto sm:flex-row sm:items-center">
                            <Link to="/profile" className={primaryLinkClass}>
                                {t("profile.title")}
                            </Link>
                            <Link to="/build" className={secondaryLinkClass}>
                                {t("build.title")}
                            </Link>
                            <button
                                type="button"
                                onClick={handleLogout}
                                className="inline-flex min-h-11 items-center justify-center rounded-lg px-4 py-2.5 text-sm font-medium text-neutral-500 underline underline-offset-4 hover:text-neutral-900 dark:hover:text-white"
                            >
                                {t("home.logout")}
                            </button>
                        </div>
                    ) : (
                        <div className="flex w-full max-w-xs flex-col gap-3 sm:w-auto sm:flex-row">
                            <Link to="/login" className={primaryLinkClass}>
                                {t("login.title")}
                            </Link>
                            <Link to="/register" className={secondaryLinkClass}>
                                {t("register.title")}
                            </Link>
                        </div>
                    )}
                </section>
            </div>
        </main>
    );
}
