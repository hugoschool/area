import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import Register from "~/components/Register";

export default function Home() {
    const { t } = useTranslation();

    return (
        <main className="flex min-h-dvh flex-col items-center justify-center gap-6 p-4 sm:gap-8">
            <div className="text-center">
                <h1 className="text-4xl font-bold tracking-tight sm:text-5xl">
                    AREA
                </h1>
                <h2 className="mt-1 text-sm text-neutral-500 sm:text-base">
                    {t("description")}
                </h2>
            </div>
            <Register />
            <div className="flex flex-col items-center gap-3">
                <Link
                    className="text-sm text-neutral-500 underline underline-offset-4 hover:text-neutral-900 dark:hover:text-white"
                    to="/login"
                >
                    {t("register.switch")}
                </Link>
                <Link
                    className="text-sm text-neutral-500 underline underline-offset-4 hover:text-neutral-900 dark:hover:text-white"
                    to="/settings"
                >
                    {t("settings.link")}
                </Link>
            </div>
        </main>
    );
}
