import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import BackendSettings from "../components/BackendSettings";
import LanguageSwitcher from "../components/LanguageSwitcher";

export function meta() {
    return [
        { title: "AREA | Settings" },
        { name: "description", content: "Configure the AREA backend" },
    ];
}

export default function SettingsPage() {
    const { t } = useTranslation();

    return (
        <main className="min-h-screen flex flex-col items-center justify-center gap-8 p-4">
            <div className="text-center">
                <h1 className="font-bold text-6xl">AREA</h1>
                <h2 className="text-neutral-500">{t("description")}</h2>
            </div>
            <BackendSettings />
            <LanguageSwitcher />
            <Link
                className="text-sm text-neutral-500 underline hover:text-neutral-900 dark:hover:text-white"
                to="/"
            >
                {t("settings.backHome")}
            </Link>
        </main>
    );
}
