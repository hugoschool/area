import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import DashboardShell from "~/components/DashboardShell";
import WorkflowDetail from "~/components/WorkflowDetail";

export function meta() {
    return [
        { title: "AREA | Workflow" },
        { name: "description", content: "Workflow details and logs" },
    ];
}

export default function WorkflowDetailPage() {
    const { t } = useTranslation();

    return (
        <DashboardShell activeTab="workflows">
            <WorkflowDetail />
            <Link
                className="self-center text-sm text-neutral-500 underline hover:text-neutral-900 dark:hover:text-white"
                to="/profile/workflow"
            >
                {t("workflows.detail.back")}
            </Link>
        </DashboardShell>
    );
}
