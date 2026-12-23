import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate, useParams } from "react-router";
import { getAdminUserWorkflow, listAdminUserRuns } from "~/lib/api/admin";
import { ApiError } from "~/lib/api/request";
import type { WorkflowRun, WorkflowView } from "~/lib/workflow";
import RunHistory from "../RunHistory";

const cardClass =
    "w-full max-w-3xl flex flex-col gap-6 rounded-2xl border border-neutral-200 bg-white p-8 shadow-sm dark:border-neutral-800 dark:bg-neutral-950";

export default function AdminWorkflowDetail() {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const { id, workflowId: workflowIdParam } = useParams();
    const userId = Number(id);
    const workflowId = Number(workflowIdParam);
    const [workflow, setWorkflow] = useState<WorkflowView | null>(null);
    const [runs, setRuns] = useState<WorkflowRun[] | null>(null);
    const [error, setError] = useState("");
    const [logsError, setLogsError] = useState("");

    const handleUnauthorized = useCallback(() => {
        localStorage.removeItem("token");
        navigate("/login", { replace: true });
    }, [navigate]);

    useEffect(() => {
        const token = localStorage.getItem("token");
        if (!token) {
            navigate("/login", { replace: true });
            return;
        }
        if (
            !Number.isInteger(userId) ||
            userId <= 0 ||
            !Number.isInteger(workflowId) ||
            workflowId <= 0
        ) {
            setError("admin.workflowNotFound");
            return;
        }

        let cancelled = false;
        Promise.all([
            getAdminUserWorkflow(userId, workflowId),
            listAdminUserRuns(userId, workflowId),
        ])
            .then(([loadedWorkflow, loadedRuns]) => {
                if (cancelled) {
                    return;
                }
                setWorkflow(loadedWorkflow);
                setRuns(loadedRuns);
            })
            .catch((err) => {
                if (cancelled) {
                    return;
                }
                if (err instanceof ApiError && err.status === 401) {
                    handleUnauthorized();
                    return;
                }
                if (err instanceof ApiError && err.status === 403) {
                    setError("admin.forbidden");
                    return;
                }
                if (err instanceof ApiError && err.status === 404) {
                    setError("admin.workflowNotFound");
                    return;
                }
                setError("admin.error");
            });

        return () => {
            cancelled = true;
        };
    }, [handleUnauthorized, navigate, userId, workflowId]);

    async function refreshRuns() {
        setLogsError("");
        try {
            setRuns(await listAdminUserRuns(userId, workflowId));
        } catch (err) {
            if (err instanceof ApiError && err.status === 401) {
                handleUnauthorized();
                return;
            }
            if (err instanceof ApiError && err.status === 403) {
                setLogsError("admin.forbidden");
                return;
            }
            setLogsError("workflows.detail.logsError");
        }
    }

    if (error) {
        return (
            <div className={cardClass}>
                <p role="alert" className="text-sm text-red-600">
                    {t(error)}
                </p>
                <Link
                    to="/admin"
                    className="text-sm text-neutral-500 underline hover:text-neutral-900 dark:hover:text-white"
                >
                    {t("admin.back")}
                </Link>
            </div>
        );
    }

    if (!workflow) {
        return (
            <div className={cardClass}>
                <p className="text-sm text-neutral-500">{t("admin.loading")}</p>
            </div>
        );
    }

    return (
        <div className={cardClass}>
            <div className="flex flex-col gap-2">
                <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="flex min-w-0 flex-col gap-1">
                        <h2 className="truncate text-xl font-semibold">
                            {workflow.name.trim() || t("workflows.untitled")}
                        </h2>
                        <p className="text-sm text-neutral-500">
                            {t("admin.accountId", { id: userId })} ·{" "}
                            {t(
                                workflow.enabled
                                    ? "workflows.enabled"
                                    : "workflows.disabled",
                            )}
                        </p>
                    </div>
                    <Link
                        to={`/admin/users/${userId}`}
                        className="text-sm text-neutral-500 underline hover:text-neutral-900 dark:hover:text-white"
                    >
                        {t("admin.backUser")}
                    </Link>
                </div>
            </div>

            <section className="flex flex-col gap-2 border-t border-neutral-200 pt-5 dark:border-neutral-800">
                <h3 className="text-sm font-semibold">
                    {t("admin.workflow.nodes")}
                </h3>
                {workflow.nodes.length === 0 ? (
                    <p className="text-sm text-neutral-500">
                        {t("admin.workflow.noNodes")}
                    </p>
                ) : (
                    <ul className="flex flex-col gap-2 text-sm">
                        {workflow.nodes.map((node) => (
                            <li
                                key={node.id}
                                className="flex flex-col gap-1 rounded-xl border border-neutral-200 p-3 dark:border-neutral-800"
                            >
                                <span className="font-medium">
                                    {node.ref} · {node.kind} · {node.service}/
                                    {node.name}
                                </span>
                                <pre className="overflow-x-auto bg-neutral-100 p-2 text-xs dark:bg-neutral-900">
                                    {JSON.stringify(node.params, null, 2)}
                                </pre>
                            </li>
                        ))}
                    </ul>
                )}
            </section>

            <section className="flex flex-col gap-2 border-t border-neutral-200 pt-5 dark:border-neutral-800">
                <h3 className="text-sm font-semibold">
                    {t("admin.workflow.edges")}
                </h3>
                {workflow.edges.length === 0 ? (
                    <p className="text-sm text-neutral-500">
                        {t("admin.workflow.noEdges")}
                    </p>
                ) : (
                    <ul className="flex flex-col gap-2 text-sm">
                        {workflow.edges.map((edge) => (
                            <li
                                key={edge.id}
                                className="flex flex-wrap items-center gap-2 rounded-xl border border-neutral-200 px-3 py-2 dark:border-neutral-800"
                            >
                                <span className="font-mono">
                                    {edge.source} → {edge.target}
                                </span>
                                {edge.branch && (
                                    <span className="rounded-full bg-neutral-100 px-2 py-0.5 text-xs text-neutral-600 dark:bg-neutral-900 dark:text-neutral-400">
                                        {edge.branch}
                                    </span>
                                )}
                            </li>
                        ))}
                    </ul>
                )}
            </section>

            <RunHistory
                runs={runs}
                error={logsError}
                title={t("admin.executionRecords")}
                onRefresh={() => void refreshRuns()}
                runHref={(run) =>
                    `/admin/users/${userId}/workflows/${workflowId}/runs/${run.id}`
                }
            />
        </div>
    );
}
