import { useTranslation } from "react-i18next";
import AdminGuard from "~/components/admin/AdminGuard";
import AdminUserDetail from "~/components/admin/AdminUserDetail";

export function meta() {
    return [
        { title: "AREA | Administration" },
        {
            name: "description",
            content: "Inspect an administrator-managed user",
        },
    ];
}

export default function AdminUserPage() {
    const { t } = useTranslation();

    return (
        <main className="min-h-screen flex flex-col items-center justify-center gap-8 p-4">
            <div className="text-center">
                <h1 className="font-bold text-6xl">AREA</h1>
                <h2 className="text-neutral-500">{t("admin.title")}</h2>
            </div>
            <AdminGuard>
                <AdminUserDetail />
            </AdminGuard>
        </main>
    );
}
