import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import Workflows from "../components/Workflows";

export function meta() {
    return [
        { title: "AREA | Workflows" },
        { name: "description", content: "Your AREA workflows" },
    ];
}

export default function WorkflowsPage() {
    const { t } = useTranslation();

    return (
        <main className="min-h-screen flex flex-col items-center justify-center gap-8 p-4">
            <div className="text-center">
                <h1 className="font-bold text-6xl">AREA</h1>
                <h2 className="text-neutral-500">{t("workflows.subtitle")}</h2>
            </div>
            <Workflows />
            <Link
                className="text-sm text-neutral-500 underline hover:text-neutral-900 dark:hover:text-white"
                to="/profile"
            >
                {t("workflows.backProfile")}
            </Link>
        </main>
    );
}
