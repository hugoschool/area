import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import DashboardShell from "~/components/DashboardShell";
import Workflows from "~/components/Workflows";

export function meta() {
    return [
        { title: "AREA | Workflows" },
        { name: "description", content: "Your AREA workflows" },
    ];
}

export default function WorkflowsPage() {
    const { t } = useTranslation();

    return (
        <DashboardShell activeTab="workflows">
            <Workflows />
            <Link
                className="self-center text-sm text-neutral-500 underline hover:text-neutral-900 dark:hover:text-white"
                to="/profile"
            >
                {t("workflows.backProfile")}
            </Link>
        </DashboardShell>
    );
}
