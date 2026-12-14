import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate, useParams } from "react-router";
import { ApiError } from "~/lib/api/request";
import {
    getRun,
    getWorkflow,
    listRuns,
    patchWorkflow,
} from "~/lib/api/workflows";
import type { RunDetail, WorkflowRun, WorkflowView } from "~/lib/workflow";

const cardClass =
    "w-full max-w-2xl flex flex-col gap-6 rounded-2xl border border-neutral-200 bg-white p-8 shadow-sm dark:border-neutral-800 dark:bg-neutral-950";

function statusClass(status: WorkflowRun["status"]): string {
    switch (status) {
        case "succeeded":
            return "text-emerald-600 dark:text-emerald-400";
        case "failed":
            return "text-red-600 dark:text-red-400";
        case "running":
            return "text-sky-600 dark:text-sky-400";
        default:
            return "text-amber-600 dark:text-amber-400";
    }
}

export default function WorkflowDetail() {
    const { t, i18n } = useTranslation();
    const navigate = useNavigate();
    const { id } = useParams();
    const workflowId = Number(id);

    const [workflow, setWorkflow] = useState<WorkflowView | null>(null);
    const [runs, setRuns] = useState<WorkflowRun[] | null>(null);
    const [detail, setDetail] = useState<RunDetail | null>(null);
    const [selectedRunId, setSelectedRunId] = useState<number | null>(null);
    const [error, setError] = useState("");
    const [logsError, setLogsError] = useState("");
    const [toggleError, setToggleError] = useState("");
    const [savingToggle, setSavingToggle] = useState(false);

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
        if (!Number.isInteger(workflowId) || workflowId <= 0) {
            setError("workflows.detail.notFound");
            return;
        }

        let cancelled = false;
        getWorkflow(workflowId)
            .then((view) => {
                if (!cancelled) {
                    setWorkflow(view);
                }
            })
            .catch((err) => {
                if (cancelled) {
                    return;
                }
                if (err instanceof ApiError && err.status === 401) {
                    handleUnauthorized();
                    return;
                }
                setError(
                    err instanceof ApiError && err.status === 404
                        ? "workflows.detail.notFound"
                        : "workflows.detail.error",
                );
            });

        return () => {
            cancelled = true;
        };
    }, [workflowId, handleUnauthorized, navigate]);

    const refreshRuns = useCallback(async () => {
        try {
            const items = await listRuns(workflowId);
            setRuns(items);
            setLogsError("");
        } catch (err) {
            if (err instanceof ApiError && err.status === 401) {
                handleUnauthorized();
                return;
            }
            setLogsError("workflows.detail.logsError");
        }
    }, [workflowId, handleUnauthorized]);

    useEffect(() => {
        if (!Number.isInteger(workflowId) || workflowId <= 0) {
            return;
        }
        void refreshRuns();
    }, [workflowId, refreshRuns]);

    const hasActive = (runs ?? []).some(
        (run) => run.status === "pending" || run.status === "running",
    );
    useEffect(() => {
        if (!hasActive) {
            return;
        }
        const timer = window.setInterval(() => {
            void refreshRuns();
        }, 2000);
        return () => window.clearInterval(timer);
    }, [hasActive, refreshRuns]);

    const detailActive =
        detail?.run.status === "pending" || detail?.run.status === "running";
    useEffect(() => {
        if (!detailActive || !selectedRunId) {
            return;
        }
        const timer = window.setInterval(() => {
            getRun(workflowId, selectedRunId)
                .then((result) => setDetail(result))
                .catch(() => undefined);
        }, 2000);
        return () => window.clearInterval(timer);
    }, [detailActive, workflowId, selectedRunId]);

    async function handleToggle() {
        if (!workflow || savingToggle) {
            return;
        }
        setToggleError("");
        setSavingToggle(true);
        try {
            const updated = await patchWorkflow(workflow.id, {
                enabled: !workflow.enabled,
            });
            setWorkflow(updated);
        } catch (err) {
            if (err instanceof ApiError && err.status === 401) {
                handleUnauthorized();
                return;
            }
            setToggleError("workflows.detail.toggleError");
        } finally {
            setSavingToggle(false);
        }
    }

    async function loadDetail(runId: number) {
        setSelectedRunId(runId);
        try {
            setDetail(await getRun(workflowId, runId));
        } catch (err) {
            if (err instanceof ApiError && err.status === 401) {
                handleUnauthorized();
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
                    to="/profile/workflow"
                    className="text-sm text-neutral-500 underline hover:text-neutral-900 dark:hover:text-white"
                >
                    {t("workflows.detail.back")}
                </Link>
            </div>
        );
    }

    if (!workflow) {
        return (
            <div className={cardClass}>
                <p className="text-sm text-neutral-500">
                    {t("workflows.detail.loading")}
                </p>
            </div>
        );
    }

    const dateFormat = new Intl.DateTimeFormat(i18n.language || "en", {
        dateStyle: "medium",
        timeStyle: "short",
    });

    return (
        <div className={cardClass}>
            <div className="flex flex-col gap-3">
                <div className="flex items-start justify-between gap-4">
                    <div className="flex min-w-0 flex-col gap-1">
                        <h2 className="truncate text-xl font-semibold">
                            {workflow.name.trim() || t("workflows.untitled")}
                        </h2>
                        <p className="text-sm text-neutral-500">
                            {t(
                                workflow.enabled
                                    ? "workflows.enabled"
                                    : "workflows.disabled",
                            )}
                        </p>
                    </div>
                    <button
                        type="button"
                        onClick={() => void handleToggle()}
                        disabled={savingToggle}
                        className={`shrink-0 rounded-lg px-3 py-1.5 text-sm font-medium disabled:opacity-50 ${
                            workflow.enabled
                                ? "border border-neutral-300 hover:border-red-500 hover:text-red-600 dark:border-neutral-700 dark:hover:border-red-400 dark:hover:text-red-400"
                                : "bg-neutral-900 text-white hover:bg-neutral-700 dark:bg-white dark:text-neutral-900 dark:hover:bg-neutral-200"
                        }`}
                    >
                        {savingToggle
                            ? t("workflows.detail.saving")
                            : t(
                                  workflow.enabled
                                      ? "workflows.detail.deactivate"
                                      : "workflows.detail.activate",
                              )}
                    </button>
                </div>
                {toggleError && (
                    <p role="alert" className="text-sm text-red-600">
                        {t(toggleError)}
                    </p>
                )}
                <div className="flex flex-wrap gap-4 text-sm">
                    <Link to={`/build?id=${workflow.id}`} className="underline">
                        {t("workflows.detail.edit")}
                    </Link>
                    <Link
                        to="/profile/workflow"
                        className="text-neutral-500 underline hover:text-neutral-900 dark:hover:text-white"
                    >
                        {t("workflows.detail.back")}
                    </Link>
                </div>
            </div>

            <section className="flex flex-col gap-3 border-t border-neutral-200 pt-6 dark:border-neutral-800">
                <div className="flex items-center justify-between">
                    <h3 className="text-sm font-semibold">
                        {t("workflows.detail.logs")}
                    </h3>
                    <button
                        type="button"
                        onClick={() => void refreshRuns()}
                        className="text-sm text-neutral-500 hover:text-neutral-900 dark:hover:text-white"
                    >
                        {t("workflows.detail.refresh")}
                    </button>
                </div>
                {logsError ? (
                    <p role="alert" className="text-sm text-red-600">
                        {t(logsError)}
                    </p>
                ) : runs === null ? (
                    <p className="text-sm text-neutral-500">
                        {t("workflows.detail.logsLoading")}
                    </p>
                ) : runs.length === 0 ? (
                    <p className="text-sm text-neutral-500">
                        {t("workflows.detail.logsEmpty")}
                    </p>
                ) : (
                    <ul className="flex flex-col divide-y divide-neutral-200 dark:divide-neutral-800">
                        {runs.map((run) => (
                            <li key={run.id}>
                                <button
                                    type="button"
                                    onClick={() => void loadDetail(run.id)}
                                    className={`flex w-full items-center justify-between gap-3 py-2 text-left text-sm ${
                                        selectedRunId === run.id
                                            ? "font-medium"
                                            : ""
                                    }`}
                                >
                                    <span>#{run.id}</span>
                                    <span className="truncate text-neutral-500">
                                        {run.triggerSource}
                                    </span>
                                    <span className={statusClass(run.status)}>
                                        {t(`build.runs.status.${run.status}`)}
                                    </span>
                                    <span className="shrink-0 text-neutral-500">
                                        {dateFormat.format(
                                            new Date(run.createdAt),
                                        )}
                                    </span>
                                </button>
                            </li>
                        ))}
                    </ul>
                )}

                {detail && (
                    <div className="flex flex-col gap-2 border-t border-neutral-200 pt-3 dark:border-neutral-800">
                        <div className="flex items-center justify-between">
                            <span className="text-sm font-medium">
                                {t("build.runs.steps")} · #{detail.run.id}
                            </span>
                            <span className={statusClass(detail.run.status)}>
                                {t(`build.runs.status.${detail.run.status}`)}
                            </span>
                        </div>
                        {detail.run.error && (
                            <p className="text-sm text-red-600 dark:text-red-400">
                                {detail.run.error}
                            </p>
                        )}
                        {detail.steps.length === 0 ? (
                            <p className="text-sm text-neutral-500">
                                {t("build.runs.noSteps")}
                            </p>
                        ) : (
                            detail.steps.map((step) => (
                                <div
                                    key={step.id}
                                    className="flex flex-col gap-1 rounded-xl border border-neutral-200 p-3 text-sm dark:border-neutral-800"
                                >
                                    <div className="flex items-center justify-between">
                                        <span className="font-medium">
                                            {step.nodeRef} · {step.service}/
                                            {step.name}
                                        </span>
                                        <span
                                            className={
                                                step.status === "failed"
                                                    ? "text-red-600 dark:text-red-400"
                                                    : "text-emerald-600 dark:text-emerald-400"
                                            }
                                        >
                                            {t(
                                                `build.runs.stepStatus.${step.status}`,
                                            )}
                                        </span>
                                    </div>
                                    {step.error && (
                                        <p className="text-red-600 dark:text-red-400">
                                            {step.error}
                                        </p>
                                    )}
                                    <pre className="overflow-x-auto bg-neutral-100 p-2 text-xs dark:bg-neutral-900">
                                        {JSON.stringify(step.output, null, 2)}
                                    </pre>
                                </div>
                            ))
                        )}
                    </div>
                )}
            </section>
        </div>
    );
}
