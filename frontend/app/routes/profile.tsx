import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import Profile from "../components/Profile";

export function meta() {
    return [
        { title: "AREA | Profile" },
        { name: "description", content: "Your AREA profile" },
    ];
}

export default function ProfilePage() {
    const { t } = useTranslation();

    return (
        <main className="min-h-screen flex flex-col items-center justify-center gap-8 p-4">
            <div className="text-center">
                <h1 className="font-bold text-6xl">AREA</h1>
                <h2 className="text-neutral-500">{t("description")}</h2>
            </div>
            <Profile />
            <Link
                className="text-sm text-neutral-500 underline hover:text-neutral-900 dark:hover:text-white"
                to="/"
            >
                {t("profile.backHome")}
            </Link>
        </main>
    );
}
