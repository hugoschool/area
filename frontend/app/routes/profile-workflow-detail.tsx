import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import WorkflowDetail from "../components/WorkflowDetail";

export function meta() {
    return [
        { title: "AREA | Workflow" },
        { name: "description", content: "Workflow details and logs" },
    ];
}

export default function WorkflowDetailPage() {
    const { t } = useTranslation();

    return (
        <main className="min-h-screen flex flex-col items-center justify-center gap-8 p-4">
            <div className="text-center">
                <h1 className="font-bold text-6xl">AREA</h1>
                <h2 className="text-neutral-500">
                    {t("workflows.detail.subtitle")}
                </h2>
            </div>
            <WorkflowDetail />
            <Link
                className="text-sm text-neutral-500 underline hover:text-neutral-900 dark:hover:text-white"
                to="/profile/workflow"
            >
                {t("workflows.detail.back")}
            </Link>
        </main>
    );
}
