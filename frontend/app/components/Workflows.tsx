import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router";
import { ApiError } from "~/lib/api/request";
import { listWorkflows } from "~/lib/api/workflows";
import type { WorkflowSummary } from "~/lib/workflow";

const cardClass =
    "flex w-full flex-col gap-6 rounded-2xl border border-neutral-200 bg-white p-5 shadow-sm dark:border-neutral-800 dark:bg-neutral-950 sm:p-6";

export default function Workflows() {
    const { t, i18n } = useTranslation();
    const navigate = useNavigate();
    const [workflows, setWorkflows] = useState<WorkflowSummary[] | null>(null);
    const [error, setError] = useState("");

    useEffect(() => {
        const token = localStorage.getItem("token");
        if (!token) {
            navigate("/login", { replace: true });
            return;
        }

        let cancelled = false;
        listWorkflows()
            .then((items) => {
                if (cancelled) {
                    return;
                }
                setWorkflows(
                    [...items].sort((left, right) =>
                        right.updatedAt.localeCompare(left.updatedAt),
                    ),
                );
            })
            .catch((err) => {
                if (cancelled) {
                    return;
                }
                if (err instanceof ApiError && err.status === 401) {
                    localStorage.removeItem("token");
                    navigate("/login", { replace: true });
                    return;
                }
                setError("workflows.error");
            });

        return () => {
            cancelled = true;
        };
    }, [navigate]);

    const dateFormat = new Intl.DateTimeFormat(i18n.language || "en", {
        dateStyle: "medium",
        timeStyle: "short",
    });

    return (
        <div className={cardClass}>
            <div className="flex flex-col gap-1">
                <h2 className="text-xl font-semibold">
                    {t("workflows.title")}
                </h2>
                <p className="text-sm text-neutral-500">
                    {t("workflows.subtitle")}
                </p>
            </div>
            {error ? (
                <p role="alert" className="text-sm text-red-600">
                    {t(error)}
                </p>
            ) : workflows === null ? (
                <p className="text-sm text-neutral-500">
                    {t("workflows.loading")}
                </p>
            ) : workflows.length === 0 ? (
                <p className="text-sm text-neutral-500">
                    {t("workflows.empty")}
                </p>
            ) : (
                <ul className="flex flex-col divide-y divide-neutral-200 dark:divide-neutral-800">
                    {workflows.map((workflow) => (
                        <li key={workflow.id}>
                            <Link
                                to={`/profile/workflows/${workflow.id}`}
                                className="flex items-center gap-4 py-3 hover:opacity-80"
                            >
                                <div className="flex min-w-0 flex-1 flex-col">
                                    <span className="truncate text-sm font-medium">
                                        {workflow.name.trim() ||
                                            t("workflows.untitled")}
                                    </span>
                                    <span className="text-xs text-neutral-500">
                                        {t("workflows.updated", {
                                            date: dateFormat.format(
                                                new Date(workflow.updatedAt),
                                            ),
                                        })}
                                    </span>
                                </div>
                                <span
                                    className={`shrink-0 rounded-full px-2 py-0.5 text-xs font-medium ${
                                        workflow.enabled
                                            ? "bg-green-100 text-green-700 dark:bg-green-900/40 dark:text-green-300"
                                            : "bg-neutral-100 text-neutral-600 dark:bg-neutral-800 dark:text-neutral-400"
                                    }`}
                                >
                                    {t(
                                        workflow.enabled
                                            ? "workflows.enabled"
                                            : "workflows.disabled",
                                    )}
                                </span>
                            </Link>
                        </li>
                    ))}
                </ul>
            )}
            <Link
                to="/build"
                className="inline-flex min-h-11 items-center justify-center rounded-lg bg-neutral-900 px-3 py-2 text-center font-medium text-white hover:bg-neutral-700 dark:bg-white dark:text-neutral-900 dark:hover:bg-neutral-200"
            >
                {t("workflows.create")}
            </Link>
        </div>
    );
}
