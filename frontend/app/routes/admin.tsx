import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import AdminDashboard from "~/components/admin/AdminDashboard";
import AdminGuard from "~/components/admin/AdminGuard";

export function meta() {
    return [
        { title: "AREA | Administration" },
        { name: "description", content: "Administration area" },
    ];
}

export default function AdminPage() {
    const { t } = useTranslation();

    return (
        <main className="min-h-screen flex flex-col items-center justify-center gap-8 p-4">
            <div className="text-center">
                <h1 className="font-bold text-6xl">AREA</h1>
                <h2 className="text-neutral-500">{t("admin.title")}</h2>
            </div>
            <AdminGuard>
                <AdminDashboard />
            </AdminGuard>
            <Link
                className="text-sm text-neutral-500 underline hover:text-neutral-900 dark:hover:text-white"
                to="/profile"
            >
                {t("admin.backProfile")}
            </Link>
        </main>
    );
}
