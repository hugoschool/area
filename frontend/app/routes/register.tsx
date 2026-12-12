import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import Register from "../components/Register";

export default function Home() {
    const { t } = useTranslation();

    return (
        <main className="min-h-screen flex flex-col items-center justify-center gap-8 p-4">
            <div className="text-center">
                <h1 className="font-bold text-6xl">AREA</h1>
                <h2 className="text-neutral-500">{t("description")}</h2>
            </div>
            <Register />
            <div className="flex flex-col items-center gap-2">
                <Link
                    className="text-sm text-neutral-500 underline hover:text-neutral-900 dark:hover:text-white"
                    to="/login"
                >
                    {t("register.switch")}
                </Link>
                <Link
                    className="text-sm text-neutral-500 underline hover:text-neutral-900 dark:hover:text-white"
                    to="/settings"
                >
                    {t("settings.link")}
                </Link>
            </div>
        </main>
    );
}
