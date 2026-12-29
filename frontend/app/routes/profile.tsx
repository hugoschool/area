import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import DashboardShell from "~/components/DashboardShell";
import Profile from "~/components/Profile";

export function meta() {
    return [
        { title: "AREA | Profile" },
        { name: "description", content: "Your AREA profile" },
    ];
}

export default function ProfilePage() {
    const { t } = useTranslation();

    return (
        <DashboardShell activeTab="account">
            <Profile />
            <Link
                className="self-center text-sm text-neutral-500 underline hover:text-neutral-900 dark:hover:text-white"
                to="/"
            >
                {t("profile.backHome")}
            </Link>
        </DashboardShell>
    );
}
